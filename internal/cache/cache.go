package cache

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	sdbus "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
)

// coldStartTimeout is how long spinner waits for a started service's port to answer before
// reporting the start as failed. Tunable: see "Tuning" in the to-do list.
var coldStartTimeout = 60 * time.Second

// Cacher makes sure the service on port is up before the request goes through. reqID and unit
// are only for the log lines.
func Cacher(port string, req *http.Request, mutex *sync.Mutex, inUse *InUse, reqID string, unit string) (bool, string) {
	// check if the service is already up or not
	if checkService(port) == true {
		log.Printf("[cacher] %s HIT %s", reqID, unit)
		return true, ""
	}

	// spin it up if not
	// Lock the mutex
	waitStart := time.Now()
	mutex.Lock()
	waited := time.Since(waitStart).Round(time.Millisecond) // time spent queued behind other misses

	// Now that we've locked it, check if another thread has already spuun our service up
	if checkService(port) {
		mutex.Unlock()
		log.Printf("[cacher] %s HIT %s after waiting %s for the miss lock (another request started it)", reqID, unit, waited)
		return true, "Another thread already started it."
	}

	// We've confirmed a true miss
	log.Printf("[cacher] %s MISS %s (waited %s for the miss lock)", reqID, unit, waited)

	up := make(chan bool, 1)

	// calculate memory required by the service on average
	serv, res, ferr := findServiceDetails(port)
	if ferr != nil {
		mutex.Unlock()
		return false, fmt.Sprintf("Could not read service details for port %s: %v", port, ferr)
	}
	if res == false {
		mutex.Unlock()
		return false, "No registered service on port " + port + "."
	}
	memR := serv.MemR // estimated memory this service would take

	out, err, memA := availableMemory()
	if out == false {
		mutex.Unlock()
		return out, err
	}

	// evict only if there isn't already enough free
	toFree := memR - memA
	unknown := ""
	if memR == 0 {
		unknown = " (mem_r is 0: not known yet)"
	}
	if toFree > 0 {
		log.Printf("[cacher] %s memory: %s needs %s%s, %s available → must free %s", reqID, unit, mib(memR), unknown, mib(memA), mib(toFree))
	} else {
		log.Printf("[cacher] %s memory: %s needs %s%s, %s available → enough, no eviction", reqID, unit, mib(memR), unknown, mib(memA))
	}
	if toFree > 0 {
		if err := evict(toFree, inUse, reqID); err != nil {
			mutex.Unlock()
			return false, fmt.Sprintf("Could not free %d KiB: %v", toFree, err)
		}
	}

	go spinner(port, req, up, reqID)

	if !<-up {
		mutex.Unlock()
		return false, "Failed to spin up service on port " + port + "."
	}

	mutex.Unlock()
	return true, ""
}

func evict(memDiff int, inUse *InUse, reqID string /*, policy Policy*/) (err error) {
	ctr := 0

	var priorities []float64
	var stopped []string

	clkBefore := CLK
	log.Printf("[evict] %s need to free %s (CLK %.4g)", reqID, mib(memDiff), clkBefore)

	// summary line, on every way out. Runs after the GDSF_L_UPDATE before each return, so it
	// sees the new clock.
	defer func() {
		summary := fmt.Sprintf("stopped %d (%s), freed %s of %s needed; CLK %.4g → %.4g",
			len(stopped), orNone(stopped), mib(ctr), mib(memDiff), clkBefore, CLK)
		if err != nil {
			log.Printf("[evict] %s gave up (%v); so far %s", reqID, err, summary)
		} else {
			log.Printf("[evict] %s done: %s", reqID, summary)
		}
	}()

	ctx := context.Background()
	conn, err := sdbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return fmt.Errorf("connecting to the systemd system bus: %w", err)
	}
	defer conn.Close()

	pass := 0
	for ctr < memDiff {
		pass++
		// call eviction policy

		onServices, err := SFHandler()
		if err != nil {
			GDSF_L_UPDATE(priorities)
			return fmt.Errorf("finding online services: %w", err)
		}

		// never evict a service that's in the middle of a request. Asked fresh on every pass.
		busy := inUse.Busy()

		// log what the policy will choose from, and what's left out and why. The priorities
		// are worked out the same way FAASCACHE does.
		var candidates, skipped []string
		for _, s := range onServices {
			switch {
			case slices.Contains(busy, s.Port):
				skipped = append(skipped, s.SDName+" (busy)")
			case s.MemU == 0:
				skipped = append(skipped, s.SDName+" (no memory figure)")
			default:
				p := GDSF(CLK, s.Freq, costAVE(s.CS), int(s.MemU))
				candidates = append(candidates, fmt.Sprintf("%s (priority %.4g: %s, fu %d, cold start %d ms)",
					s.SDName, p, mib(int(s.MemU)), s.Freq, costAVE(s.CS)))
			}
		}
		log.Printf("[evict] %s pass %d: candidates: %s; skipped: %s", reqID, pass, orNone(candidates), orNone(skipped))

		onServices = slices.DeleteFunc(onServices, func(s OnlineService) bool {
			return slices.Contains(busy, s.Port)
		})

		// evict is of type OnlineService
		evict, priority := FAASCACHE(onServices)

		// check if it actually returned a candidate -- if there was no service online
		// FAASCACHE returns an empty OnlineService object with priority 0.
		if evict.SDName == "" {
			GDSF_L_UPDATE(priorities)
			return errors.New("Available RAM is insufficient and no running service can be evicted (every one is busy with a request or has no memory figure). Could not start service.")
		}

		log.Printf("[evict] %s stopping %s (lowest priority, %.4g)", reqID, evict.SDName, priority)

		done := make(chan string)
		_, err = conn.StopUnitContext(ctx, evict.SDName, "replace", done)
		if err != nil {
			GDSF_L_UPDATE(priorities)
			return fmt.Errorf("stopping %s: %w", evict.SDName, explainDeniedPerms(err))
		}

		if result := <-done; result != "done" {
			GDSF_L_UPDATE(priorities)
			return fmt.Errorf("stopping %s: %s", evict.SDName, result)
		}

		// Keep track of how much memory we've freed
		mem := int(evict.MemU)
		ctr = ctr + mem

		// Store this for updating the FAASCACHE clock
		priorities = append(priorities, priority)
		stopped = append(stopped, evict.SDName)
		log.Printf("[evict] %s stopped %s: freed %s, %s of %s so far", reqID, evict.SDName, mib(mem), mib(ctr), mib(memDiff))
	}

	// Then update the clock:
	GDSF_L_UPDATE(priorities)

	return nil
}

///// SERVICES STUFFFFFFFF

func checkService(port string) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 100*time.Millisecond)

	if err != nil {
		return false // miss
	}
	conn.Close() // only needed to see that something answered
	return true  // hit
}

func spinner(port string, req *http.Request, up chan bool, reqID string) bool {
	// find which registered unit serves this port
	services, err := FindServices(ServicesPath())
	if err != nil {
		log.Printf("[cacher] %s can't start the service on :%s: %v", reqID, port, err)
		up <- false
		return false
	}

	unit := ""
	for _, s := range services {
		if s.Port == port {
			unit = s.SystemdName
			break
		}
	}
	if unit == "" {
		log.Printf("[cacher] %s can't start anything: no registered service on :%s", reqID, port)
		up <- false
		return false
	}

	// start it through systemd, same as `systemctl start <unit>`
	ctx := req.Context()
	conn, err := sdbus.NewSystemConnectionContext(ctx)
	if err != nil {
		log.Printf("[cacher] %s can't start %s: connecting to the systemd system bus: %v", reqID, unit, err)
		up <- false
		return false
	}
	defer conn.Close()

	// time the cold start: from asking systemd to start it until its port answers
	coldStart := time.Now()
	log.Printf("[cacher] %s starting %s", reqID, unit)

	done := make(chan string, 1)
	if _, err := conn.StartUnitContext(ctx, unit, "replace", done); err != nil {
		log.Printf("[cacher] %s can't start %s: %v", reqID, unit, explainDeniedPerms(err))
		up <- false
		return false
	}

	// timeout for systemd to start it
	var result string
	select {
	case result = <-done: // systemd started it. continue.
	case <-time.After(30 * time.Second):
		// gave up after 30 s.
		log.Printf("[cacher] %s can't start %s: systemd didn't finish the start job within 30s; giving up", reqID, unit)
		up <- false
		return false
	}

	if result != "done" {
		log.Printf("[cacher] %s can't start %s: systemd says %q", reqID, unit, result)
		up <- false
		return false
	}

	// now keep calling checkService until we get confirmation
	timestart := time.Now()

	for time.Since(timestart) < coldStartTimeout {
		if checkService(port) == true {
			ms := int(time.Since(coldStart).Milliseconds())
			log.Printf("[cacher] %s %s up after %d ms (cold start)", reqID, unit, ms)
			up <- true // release the held request first, then record the time

			if err := recordColdStart(unit, ms); err != nil {
				log.Printf("[cacher] %s could not record the cold start for %s: %v", reqID, unit, err)
			}
			return true
		}

		time.Sleep(100 * time.Millisecond)
	}

	log.Printf("[cacher] %s %s started but didn't answer on :%s within %s; giving up", reqID, unit, port, coldStartTimeout)
	up <- false
	return false
}

// mib formats a KiB figure as MiB, for log lines.
func mib(kib int) string {
	return fmt.Sprintf("%.1f MiB", float64(kib)/1024)
}

// orNone joins items with ", ", or says "none".
func orNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

// explainDeniedPerms adds what to do when systemd refused to start or stop a unit for lack of
// permission. Reading unit state needs no root, but starting and stopping system units does.
func explainDeniedPerms(err error) error {
	var name string
	var e dbus.Error
	var ep *dbus.Error
	switch {
	case errors.As(err, &e):
		name = e.Name
	case errors.As(err, &ep):
		name = ep.Name
	}
	if name == "org.freedesktop.DBus.Error.AccessDenied" || name == "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired" {
		return fmt.Errorf("%w (starting and stopping system units needs root, or a polkit rule allowing this user to manage units)", err)
	}
	return err
}

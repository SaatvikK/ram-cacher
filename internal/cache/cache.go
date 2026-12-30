package cache

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"
)

// coldStartTimeout is how long spinner waits for a started service's port to answer before
// reporting the start as failed. Tunable: see "Tuning" in the to-do list.
var coldStartTimeout = 60 * time.Second

func Cacher(port string, req *http.Request, mutex *sync.Mutex, inUse *InUse) (bool, string) {
	// check if the service is already up or not
	if checkService(port) == true {
		log.Println("HIT: Service already up, releasing request.")
		return true, ""
	}

	// spin it up if not
	// Lock the mutex
	mutex.Lock()

	// Now that we've locked it, check if another thread has already spuun our service up
	if checkService(port) {
		mutex.Unlock()
		return true, "Another thread already started it."
	}

	// We've confirmed a true miss
	log.Println("MISS: Spinning up service now.")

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
	if toFree > 0 {
		if err := evict(toFree, inUse); err != nil {
			mutex.Unlock()
			return false, fmt.Sprintf("Could not free %d KiB: %v", toFree, err)
		}
	}

	go spinner(port, req, up)

	if !<-up {
		mutex.Unlock()
		return false, "Failed to spin up service on port " + port + "."
	}

	mutex.Unlock()
	return true, ""
}

func evict(memDiff int, inUse *InUse /*, policy Policy*/) error {
	ctx := context.Background()
	conn, err := dbus.NewUserConnectionContext(ctx)
	if err != nil {
		return fmt.Errorf("connecting to the systemd user bus: %w", err)
	}
	defer conn.Close()

	ctr := 0

	var priorities []float64

	for ctr < memDiff {
		// call eviction policy

		onServices, err := SFHandler()
		if err != nil {
			GDSF_L_UPDATE(priorities)
			return fmt.Errorf("finding online services: %w", err)
		}

		// never evict a service that's in the middle of a request. Asked fresh on every pass.
		busy := inUse.Busy()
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

		done := make(chan string)
		_, err = conn.StopUnitContext(ctx, evict.SDName, "replace", done)
		if err != nil {
			GDSF_L_UPDATE(priorities)
			return fmt.Errorf("stopping %s: %w", evict.SDName, err)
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

func spinner(port string, req *http.Request, up chan bool) bool {
	// find which registered unit serves this port
	services, err := FindServices(ServicesPath())
	if err != nil {
		log.Printf("Issue with spinning up service on port %s: %v", port, err)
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
		log.Printf("No registered service on port %s.", port)
		up <- false
		return false
	}

	// start it through systemd, same as `systemctl --user start <unit>`
	ctx := req.Context()
	conn, err := dbus.NewUserConnectionContext(ctx)
	if err != nil {
		log.Printf("Issue with spinning up %s: connecting to the systemd user bus: %v", unit, err)
		up <- false
		return false
	}
	defer conn.Close()

	// time the cold start: from asking systemd to start it until its port answers
	coldStart := time.Now()

	done := make(chan string)
	if _, err := conn.StartUnitContext(ctx, unit, "replace", done); err != nil {
		log.Printf("Issue with spinning up %s: %v", unit, err)
		up <- false
		return false
	}
	if result := <-done; result != "done" {
		log.Printf("Issue with spinning up %s: %s", unit, result)
		up <- false
		return false
	}

	// now keep calling checkService until we get confirmation
	timestart := time.Now()

	for time.Since(timestart) < coldStartTimeout {
		if checkService(port) == true {
			ms := int(time.Since(coldStart).Milliseconds())
			log.Println("Service up.")
			up <- true // release the held request first, then record the time

			if err := recordColdStart(unit, ms); err != nil {
				log.Printf("Could not record cold start for %s: %v", unit, err)
			}
			return true
		}

		time.Sleep(100 * time.Millisecond)
	}

	log.Println("Failed to spin  up service.")
	up <- false
	return false
}

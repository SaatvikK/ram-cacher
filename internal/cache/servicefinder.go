package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/coreos/go-systemd/v22/dbus"
)

type Service struct {
	SystemdName string `json:"systemd_name"`
	Name        string `json:"name"`
	Port        string `json:"port"`
	ProxyP      string `json:"proxyp"` // port the proxy listens on for this service
	Description string `json:"description"`
	FU          int    `json:"fu"`          // frequency of use, request count
	CS          []int  `json:"cs"`          // cold-start times, milliseconds, one per cold start
	MemSamples  []int  `json:"mem_samples"` // RAM usage samples from the watcher, KiB
	MemR        int    `json:"mem_r"`       // average RAM usage, KiB, calculated by the watcher; 0 = not yet known
}

type OnlineService struct {
	SDName string
	Port   string
	MemU   uint64
	PID    uint32
	Freq   int
	CS     []int // cold-start times, milliseconds
	MemR   int   // average RAM usage, KiB (mem_r)
}

func SFHandler() ([]OnlineService, error) {

	// get all registered services
	services, err := FindServices(ServicesPath())
	if err != nil {
		return nil, err
	}

	var names []string
	for _, service := range services {
		names = append(names, service.SystemdName)
	}

	// ... and then find the process ids of the online ones...

	online, pids, mems, err := findProcesses(names)
	if err != nil {
		return nil, err
	}

	inf := getOnlineInfo(online, services)

	var onlineServices []OnlineService

	for i, _ := range inf {
		// mems and pids are using `online`'s order but everything else is from `inf`
		// they should all be in the correct order, but assert this here:
		// (the length check also stops online[i] going out of range if services.json lists a unit twice)
		if i >= len(online) || inf[i].SystemdName != online[i] {
			return nil, fmt.Errorf("online services out of step with services.json at %s: PIDs and memory figures would be mismatched", inf[i].SystemdName)
		}

		OS := OnlineService{
			SDName: inf[i].SystemdName,
			Port:   inf[i].Port,
			PID:    pids[i],
			MemU:   mems[i],
			Freq:   inf[i].FU,
			CS:     inf[i].CS,
			MemR:   inf[i].MemR,
		}

		onlineServices = append(onlineServices, OS)
	}

	return onlineServices, nil

}

// ServicesPath finds services.json: next to the binary first, so it works from any directory,
// then the working directory, which is where `go run .` from the project root finds it.
func ServicesPath() string {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "services.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "services.json"
}

func findServiceDetails(port string) (Service, bool, error) {
	services, err := FindServices(ServicesPath())
	if err != nil {
		return Service{}, false, fmt.Errorf("looking up service on port %s: %w", port, err)
	}

	for _, service := range services {
		if service.Port == port {
			return service, true, nil
		}
	}

	return Service{}, false, nil
}

// servicesMu stops two writes to services.json (cold starts, request counts) from overwriting
// each other.
var servicesMu sync.Mutex

// recordColdStart appends a cold-start time (ms) to unit's entry in services.json.
func recordColdStart(unit string, ms int) error {
	servicesMu.Lock()
	defer servicesMu.Unlock()

	path := ServicesPath()
	services, err := FindServices(path)
	if err != nil {
		return err
	}

	found := false
	for i := range services {
		if services[i].SystemdName == unit {
			services[i].CS = append(services[i].CS, ms)
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("recording cold start: %s is not in %s", unit, path)
	}

	return WriteServices(path, services)
}

// RecordRequest adds one to the frequency (fu) of the service on port in services.json.
// The proxy calls it once per request, hit or miss.
func RecordRequest(port string) error {
	servicesMu.Lock()
	defer servicesMu.Unlock()

	path := ServicesPath()
	services, err := FindServices(path)
	if err != nil {
		return err
	}

	found := false
	for i := range services {
		if services[i].Port == port {
			services[i].FU++
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("recording request: no service on port %s in %s", port, path)
	}

	return WriteServices(path, services)
}

// WriteServices writes services to path atomically. Inside this process, callers must hold
// servicesMu; the CLI (a separate process) only writes while the proxy is stopped.
func WriteServices(path string, services []Service) error {
	data, err := json.MarshalIndent(services, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding services file: %w", err)
	}
	data = append(data, '\n')

	// write to a temporary file and rename it over the real one, so anything reading
	// services.json at the same moment sees either the old file or the new one, never half of one
	tmp, err := os.CreateTemp(filepath.Dir(path), ".services-*.json")
	if err != nil {
		return fmt.Errorf("writing services file: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op once the rename has happened

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing services file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing services file: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("writing services file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing services file %s: %w", path, err)
	}
	return nil
}

// FindServices reads the registered services JSON file at path and returns every entry.
func FindServices(path string) ([]Service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading services file %s: %w", path, err)
	}

	var services []Service
	if err := json.Unmarshal(data, &services); err != nil {
		return nil, fmt.Errorf("parsing services file %s: %w", path, err)
	}

	return services, nil
}

func findProcesses(sysdnames []string) ([]string, []uint32, []uint64, error) {
	ctx := context.Background()                     // a real context, never nil
	conn, err := dbus.NewUserConnectionContext(ctx) // NewSystemConnectionContext for system units
	if err != nil {
		return nil, nil, nil, fmt.Errorf("connecting to the systemd user bus: %w", err)
	}
	defer conn.Close()

	// get all service objects for each provided name
	statuses, err := conn.ListUnitsByNamesContext(ctx, sysdnames)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("listing units: %w", err)
	}

	// find the active services
	var active []string
	for _, st := range statuses {
		if st.ActiveState == "active" {
			active = append(active, st.Name)
		}
	}

	// then get the PID and memory for each active service. A unit can stop between the two
	// calls, so one we can't read is skipped, not fatal. The three slices only ever grow
	// together, so index i refers to the same service in all of them.
	var online []string
	var pids []uint32
	var mems []uint64
	for _, serv := range active {
		props, err := conn.GetUnitTypePropertiesContext(ctx, serv, "Service")
		if err != nil {
			log.Printf("[servicefinder] skipping %s: reading its properties failed: %v", serv, err)
			continue
		}

		pid, ok := props["MainPID"].(uint32)
		if !ok {
			log.Printf("[servicefinder] skipping %s: MainPID missing or not a uint32", serv)
			continue
		}

		mem, ok := props["MemoryCurrent"].(uint64)
		if !ok {
			log.Printf("[servicefinder] skipping %s: MemoryCurrent missing or not a uint64", serv)
			continue
		}

		// systemd reports MaxUint64 ("[not set]") when memory accounting is off for the unit
		if mem == math.MaxUint64 {
			log.Printf("[servicefinder] no memory figure for %s (memory accounting off?), recording 0", serv)
			mem = 0
		}

		online = append(online, serv)
		pids = append(pids, pid)
		mems = append(mems, mem/1024)
	}

	return online, pids, mems, nil
}

func getOnlineInfo(online []string, allservices []Service) []Service {
	var onlineAllInfo []Service

	for _, service := range allservices {
		name := service.SystemdName

		// if it's online
		if slices.Contains(online, name) {
			onlineAllInfo = append(onlineAllInfo, service)
		}
	}

	return onlineAllInfo
}

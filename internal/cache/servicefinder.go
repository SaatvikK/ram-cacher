package cache

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"os"
	"slices"

	"github.com/coreos/go-systemd/v22/dbus"
)

type Service struct {
	SystemdName string `json:"systemd_name"`
	Name        string `json:"name"`
	Port        string `json:"port"`
	Description string `json:"description"`
	LU          int64  `json:"lu"` // last used, Unix seconds; 0 = never
	FU          int    `json:"fu"` // frequency of use, request count
}

type OnlineService struct {
	SDName string
	Port   string
	MemU   uint64
	PID    uint32
	LU     int64
	Freq   int
}

func SFHandler() []OnlineService {

	// get all registered services
	services, err := findServices("./services.json")
	if err != nil {
		// do some logging
	}

	var names []string
	for _, service := range services {
		names = append(names, service.SystemdName)
	}

	// ... and then find the process ids of the online ones...

	online, pids, mems := findProcesses(names)

	inf := getOnlineInfo(online, services)

	var onlineServices []OnlineService

	for i, service := range online {
		OS := OnlineService{
			SDName: service,
			Port:   inf[i].Port,
			PID:    pids[i],
			MemU:   mems[i],
			LU:     inf[i].LU,
			Freq:   inf[i].FU,
		}

		onlineServices = append(onlineServices, OS)
	}

	return onlineServices

}

// FindServices reads the registered services JSON file at path and returns every entry.
func findServices(path string) ([]Service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var services []Service
	if err := json.Unmarshal(data, &services); err != nil {
		return nil, err
	}

	return services, nil
}

func findProcesses(sysdnames []string) ([]string, []uint32, []uint64) {
	ctx := context.Background()                     // a real context, never nil
	conn, err := dbus.NewUserConnectionContext(ctx) // NewSystemConnectionContext for system units
	if err != nil {
	}
	defer conn.Close()

	// get all service objects for each provided name
	statuses, err := conn.ListUnitsByNamesContext(ctx, sysdnames)
	if err != nil {
		log.Fatal(err)
	}

	// find the online services
	var online []string
	for _, st := range statuses {
		if st.ActiveState == "active" {
			online = append(online, st.Name)
		}
	}

	// then get the PID for each online systemd service
	var pids []uint32
	var mems []uint64
	for _, serv := range online {
		props, err := conn.GetUnitTypePropertiesContext(ctx, serv, "Service")
		pids = append(pids, props["MainPID"].(uint32))

		// systemd reports MaxUint64 ("[not set]") when memory accounting is off for the unit
		mem := props["MemoryCurrent"].(uint64)
		if mem == math.MaxUint64 {
			log.Printf("No memory figure for %s (memory accounting off?), recording 0", serv)
			mem = 0
		}
		mems = append(mems, mem/1024)

	}

	return online, pids, mems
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

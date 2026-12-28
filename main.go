package main

import (
	"fmt"
	"log"
	"sync"

	"github.com/SaatvikK/ram-cacher/internal/proxy"
)

func main() {
	allProxyPs, allRealPs, err := proxy.GetPorts()
	if err != nil {
		log.Fatalf("Could not read proxy ports: %v", err)
	}

	if len(allRealPs) != len(allProxyPs) {
		log.Fatalf("Got %d proxy ports but %d real ports from services.json.", len(allProxyPs), len(allRealPs))
	}

	proxyChan := make(chan error)

	// wait group
	var mutex sync.Mutex

	// In-Use Group
	var inUse []string // ports

	for i, _ := range allRealPs {
		realp := allRealPs[i]
		proxyp := allProxyPs[i]

		go proxy.SpinUpProxy(realp, proxyp, proxyChan, &mutex, inUse)
	}

	for range allRealPs {
		fmt.Println(<-proxyChan) // one receive per proxy
	}

}

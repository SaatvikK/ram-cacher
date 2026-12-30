package cache

import (
	"context"
	"fmt"
	"log"
	"time"
)

// MemoryLogInterval is how often MemoryLogger writes a [memory] line. Tunable: see "Tuning" in
// the to-do list.
var MemoryLogInterval = 30 * time.Second

// MemoryLogger logs available memory and what the registered services are using, once at the
// start and then every interval, until ctx is cancelled. This is the record of how much RAM
// RAM Cacher is actually saving over time.
func MemoryLogger(ctx context.Context, interval time.Duration) {
	logMemory()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			logMemory()
		}
	}
}

func logMemory() {
	ok, msg, avail := availableMemory()
	if !ok {
		log.Printf("[memory] %s", msg)
		return
	}

	registered, err := FindServices(ServicesPath())
	if err != nil {
		log.Printf("[memory] available %s; can't read services: %v", mib(avail), err)
		return
	}
	online, err := SFHandler()
	if err != nil {
		log.Printf("[memory] available %s; can't read running services: %v", mib(avail), err)
		return
	}

	total := 0
	var each []string
	for _, s := range online {
		total += int(s.MemU)
		each = append(each, fmt.Sprintf("%s %s", s.SDName, mib(int(s.MemU))))
	}
	log.Printf("[memory] available %s; %d of %d registered services running, using %s: %s",
		mib(avail), len(online), len(registered), mib(total), orNone(each))
}

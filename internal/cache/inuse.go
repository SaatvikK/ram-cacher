package cache

import "log"

// In-flight request tracking: a service that's in the middle of answering a request must not
// be evicted.
//
// One goroutine (inUseService) owns the counts. Nothing else touches the map: the proxies tell
// it when a request starts and finishes, and evict asks it which services are busy, all over
// channels. Because only one goroutine ever reads or writes the map, it needs no mutex.

// InUseMsg is what a proxy sends when a request starts (Started: true) or finishes (false).
type InUseMsg struct {
	Port    string // the service's real port
	Started bool
}

// InUse is the handle the proxies and evict use to reach inUseService.
type InUse struct {
	inUseChan chan InUseMsg      // proxies → inUseService: request started / finished
	busyChan  chan chan []string // evict → inUseService: "which ports are busy?", with a channel to answer on
}

// NewInUse starts inUseService and returns the handle for it. Call it once, in run.
func NewInUse() *InUse {
	u := &InUse{
		inUseChan: make(chan InUseMsg),      // unbuffered: once a send returns, inUseService has the message
		busyChan:  make(chan chan []string), // unbuffered too
	}
	go u.inUseService()
	return u
}

// ------------------------------------------------------------------------

func (u *InUse) changeUsage(msg InUseMsg, inUse map[string]int) map[string]int {
	if msg.Started {
		inUse[msg.Port]++
	} else {
		if inUse[msg.Port] <= 0 {
			// a Finished without a matching Started: a bug somewhere, so say so
			log.Printf("[inuse] request finished on :%s but none was in flight", msg.Port)
		}
		inUse[msg.Port]--
		if inUse[msg.Port] <= 0 {
			delete(inUse, msg.Port)
		}
	}

	return inUse
}

// inUseService owns the counts: port → number of requests in flight. It handles one message at
// a time, so a question from evict always sees every start/finish whose send has returned.
func (u *InUse) inUseService() {
	inUse := make(map[string]int)

	for {
		select {
		// If channel in use, change the recording (++ or --)
		case msg := <-u.inUseChan:

			// Returning the inUse is irrelevant as it's a map (thus always a ref),
			// but it's good for readability
			inUse = u.changeUsage(msg, inUse)

		case reply := <-u.busyChan:
			// cache.evict() uses u.Busy() (below) to send `u` a channel, which `u` can then use to
			// send evict() a busy-ness report.
			busy := make([]string, 0, len(inUse))
			for port := range inUse {
				busy = append(busy, port)
			}
			reply <- busy
		}
	}
}

// ------------------------------------------------------------------------

// Started records that a request for the service on port has started.
func (u *InUse) Started(port string) {
	u.inUseChan <- InUseMsg{Port: port, Started: true}
}

// Finished records that a request for the service on port has finished.
func (u *InUse) Finished(port string) {
	u.inUseChan <- InUseMsg{Port: port, Started: false}
}

// Busy returns the ports of every service with at least one request in flight.
func (u *InUse) Busy() []string {
	reply := make(chan []string)
	u.busyChan <- reply // ask...
	return <-reply      // ...and wait for the answer
}

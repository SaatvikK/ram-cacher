package cache

import (
	"slices"
	"sync"
	"testing"
)

func TestInUseCounts(t *testing.T) {
	u := NewInUse()

	if b := u.Busy(); len(b) != 0 {
		t.Fatalf("new tracker should have nothing busy, got %v", b)
	}

	// two requests on 8080, one on 8081
	u.Started("8080")
	u.Started("8080")
	u.Started("8081")
	b := u.Busy()
	slices.Sort(b)
	if !slices.Equal(b, []string{"8080", "8081"}) {
		t.Fatalf("want [8080 8081], got %v", b)
	}

	// one of the two 8080 requests finishing must not make 8080 idle
	u.Finished("8080")
	if b := u.Busy(); !slices.Contains(b, "8080") {
		t.Fatalf("8080 still has a request in flight, got %v", b)
	}

	u.Finished("8080")
	u.Finished("8081")
	if b := u.Busy(); len(b) != 0 {
		t.Fatalf("everything finished, got %v", b)
	}
}

// lots of goroutines starting and finishing at once, with Busy asked in the middle: no races
// (run with -race), and the counts come back to zero.
func TestInUseConcurrent(t *testing.T) {
	u := NewInUse()
	ports := []string{"1", "2", "3"}

	var wg sync.WaitGroup
	for i := range 300 {
		port := ports[i%len(ports)]
		wg.Go(func() {
			u.Started(port)
			_ = u.Busy()
			u.Finished(port)
		})
	}
	wg.Wait()

	if b := u.Busy(); len(b) != 0 {
		t.Fatalf("all requests finished, still busy: %v", b)
	}
}

// the slice Busy returns is the caller's own: changing it doesn't affect the tracker
func TestInUseBusyIsACopy(t *testing.T) {
	u := NewInUse()
	u.Started("8080")
	b := u.Busy()
	b[0] = "changed"
	if b2 := u.Busy(); !slices.Equal(b2, []string{"8080"}) {
		t.Fatalf("tracker changed through the returned slice: %v", b2)
	}
}

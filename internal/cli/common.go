package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/SaatvikK/ram-cacher/internal/cache"
	"github.com/coreos/go-systemd/v22/dbus"
)

// loadServices reads services.json. A file that doesn't exist yet is an empty list, so the
// first `add` on a fresh install can create it.
func loadServices(path string) ([]cache.Service, error) {
	services, err := cache.FindServices(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return services, err
}

// listening reports whether something accepts TCP connections on 127.0.0.1:port.
func listening(port string) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), 100*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// refuseIfRunning returns an error if ram-cacher looks like it's running, i.e. one of the
// registered proxy ports answers. The running proxy rewrites services.json on every request,
// so a change made now would be overwritten, and it only reads its ports at startup anyway.
func refuseIfRunning(services []cache.Service) error {
	for _, s := range services {
		if s.ProxyP != "" && listening(s.ProxyP) {
			return fmt.Errorf("ram-cacher seems to be running (proxy port %s answers): stop it before changing services.json, then start it again", s.ProxyP)
		}
	}
	return nil
}

// parsePort checks s is a TCP port number and returns it in canonical form ("08080" → "8080").
func parsePort(s string) (string, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q is not a port number (1-65535)", s)
	}
	return strconv.Itoa(n), nil
}

// samePort compares two ports as numbers, falling back to the raw strings if either isn't one.
func samePort(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	na, errA := strconv.Atoi(strings.TrimSpace(a))
	nb, errB := strconv.Atoi(strings.TrimSpace(b))
	if errA != nil || errB != nil {
		return a == b
	}
	return na == nb
}

// unitName adds ".service" if it's missing.
func unitName(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.HasSuffix(s, ".service") {
		s += ".service"
	}
	return s
}

// unitState is what the CLI needs to know about one systemd unit.
type unitState struct {
	LoadState string // "loaded", "not-found", "masked", "error", ...
	Active    bool
	HasMem    bool   // MemKiB is a real figure (running, with memory accounting on)
	MemKiB    uint64 // current memory use, KiB
}

// systemdStates looks units up on the systemd system bus, the same bus internal/cache uses.
// Reading needs no root.
func systemdStates(units []string) (map[string]unitState, error) {
	ctx := context.Background()
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("connecting to the systemd system bus: %w", err)
	}
	defer conn.Close()

	statuses, err := conn.ListUnitsByNamesContext(ctx, units)
	if err != nil {
		return nil, fmt.Errorf("listing units: %w", err)
	}

	states := make(map[string]unitState, len(statuses))
	for _, st := range statuses {
		us := unitState{LoadState: st.LoadState, Active: st.ActiveState == "active"}
		if us.Active {
			props, err := conn.GetUnitTypePropertiesContext(ctx, st.Name, "Service")
			if err == nil {
				if mem, ok := props["MemoryCurrent"].(uint64); ok && mem != math.MaxUint64 {
					us.HasMem = true
					us.MemKiB = mem / 1024
				}
			}
		}
		states[st.Name] = us
	}
	return states, nil
}

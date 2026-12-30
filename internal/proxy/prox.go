package proxy

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SaatvikK/ram-cacher/internal/cache"
)

// GetPorts returns every registered service's proxy port and real port, in services.json
// order: proxyPorts[i] forwards to ports[i].
func GetPorts() ([]string, []string, error) {
	services, err := cache.FindServices(cache.ServicesPath())
	if err != nil {
		return nil, nil, err
	}

	var proxyPorts, ports []string
	for _, s := range services {
		if s.ProxyP == "" || s.Port == "" {
			return nil, nil, fmt.Errorf("%s: proxyp and port must both be set in services.json", s.SystemdName)
		}
		proxyPorts = append(proxyPorts, s.ProxyP)
		ports = append(ports, s.Port)
	}

	return proxyPorts, ports, nil
}

// reqCounter numbers requests across every proxy (r1, r2, ...), so all the log lines about one
// request, from the proxy, cacher and evict, can be found by its ID.
var reqCounter atomic.Uint64

// reqIDKey carries the request ID into the reverse proxy's ErrorHandler.
type reqIDKey struct{}

func SpinUpProxy(realp string, proxyp string, proxyChan chan error, mutex *sync.Mutex, inUse *cache.InUse) {
	target, _ := url.Parse("http://localhost:" + realp)
	unit := unitForPort(realp) // for the logs

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.SetXForwarded() // Automatically sets X-Forwarded-For, Host, Proto
		},
		// the service accepted the connection but the request failed (e.g. it died mid-request)
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			id, _ := r.Context().Value(reqIDKey{}).(string)
			log.Printf("[proxy] %s %s failed to answer: %v", id, unit, err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}

	log.Printf("[proxy] starting :%s → %s on :%s", proxyp, unit, realp)

	// Wrap the proxy to detect and filter requests

	handler := http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := fmt.Sprintf("r%d", reqCounter.Add(1))
		w := &statusRecorder{ResponseWriter: writer} // remembers the status sent, for the log
		log.Printf("[proxy] %s → %s (:%s → :%s) %s %s from %s", id, unit, proxyp, realp, r.Method, r.URL.Path, r.RemoteAddr)

		// the response line. Registered first so it runs last, once everything else is done.
		defer func() {
			log.Printf("[proxy] %s ← %d %s in %s", id, w.Status(), http.StatusText(w.Status()), time.Since(start).Round(time.Millisecond))
		}()

		// this service is busy until the handler returns, i.e. until proxy.ServeHTTP has sent
		// the whole response (or the 503 below). defer runs on every way out, panics included.
		inUse.Started(realp)
		defer inUse.Finished(realp)

		// count every request towards the service's frequency (fu). In the background, so the
		// request isn't held up by the services.json write.
		go func() {
			if err := cache.RecordRequest(realp); err != nil {
				log.Printf("[proxy] %s could not record request for %s: %v", id, unit, err)
			}
		}()

		ok, msg := cache.Cacher(realp, r, mutex, inUse, id, unit)

		if !ok {
			log.Printf("[proxy] %s could not load %s: %s", id, unit, msg)
			http.Error(w, "Could not load service. Query it manually via port "+realp+", use systemd if service is down.", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), reqIDKey{}, id)))
	})

	server := &http.Server{
		Addr:    ":" + proxyp,
		Handler: handler,
		// the HTTP server's own errors (bad requests, panics), tagged like everything else
		ErrorLog: log.New(log.Writer(), "[proxy] ", log.LstdFlags|log.Lmsgprefix),
	}
	error := server.ListenAndServe()
	if error != nil {
		proxyChan <- error
	} else {
		proxyChan <- nil
	}
}

// unitForPort returns the systemd unit registered on port, for log lines. It's read once when
// the proxy starts.
func unitForPort(port string) string {
	services, err := cache.FindServices(cache.ServicesPath())
	if err == nil {
		for _, s := range services {
			if s.Port == port {
				return s.SystemdName
			}
		}
	}
	return "port " + port
}

// statusRecorder is a ResponseWriter that remembers the status code sent, so the proxy can log
// each request's outcome. Unwrap lets the reverse proxy still reach the real writer for
// flushing and connection upgrades (WebSockets).
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	// 1xx are interim responses, except 101 (switching to WebSocket), which is final
	if s.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK // a body without WriteHeader means 200
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

// Status is the status sent, or 200 if the handler finished without writing anything (which
// net/http sends as 200).
func (s *statusRecorder) Status() int {
	if s.status == 0 {
		return http.StatusOK
	}
	return s.status
}

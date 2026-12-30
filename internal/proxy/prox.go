package proxy

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"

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

func SpinUpProxy(realp string, proxyp string, proxyChan chan error, mutex *sync.Mutex, inUse *cache.InUse) {
	target, _ := url.Parse("http://localhost:" + realp)

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.SetXForwarded() // Automatically sets X-Forwarded-For, Host, Proto
		},
	}

	// Wrap the proxy to detect and filter requests

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("Incoming: %s proxied to %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

		// this service is busy until the handler returns, i.e. until proxy.ServeHTTP has sent
		// the whole response (or the 503 below). defer runs on every way out, panics included.
		inUse.Started(realp)
		defer inUse.Finished(realp)

		// count every request towards the service's frequency (fu). In the background, so the
		// request isn't held up by the services.json write.
		go func() {
			if err := cache.RecordRequest(realp); err != nil {
				log.Printf("Could not record request for port %s: %v", realp, err)
			}
		}()

		ok, msg := cache.Cacher(realp, r, mutex, inUse)

		if !ok {
			log.Printf("Could not start service because '%s'", msg)
			http.Error(w, "Could not load service. Query it manually via port "+realp+", use systemd if service is down.", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	})

	error := http.ListenAndServe(":"+proxyp, handler)
	if error != nil {
		proxyChan <- error
	} else {
		proxyChan <- nil
	}
}

package main

import (
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
)

func main() {
	TARPORT := "8080"
	target, _ := url.Parse("http://localhost:" + TARPORT)

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.SetXForwarded() // Automatically sets X-Forwarded-For, Host, Proto
		},
	}

	// Wrap the proxy to detect and filter requests
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("Incoming: %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

		proxy.ServeHTTP(w, r)
	})

	http.ListenAndServe(":3000", handler)
}

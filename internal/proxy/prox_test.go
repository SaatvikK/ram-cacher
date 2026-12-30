package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStatusRecorder(t *testing.T) {
	cases := []struct {
		name string
		do   func(w http.ResponseWriter)
		want int
	}{
		{"nothing written", func(w http.ResponseWriter) {}, 200},
		{"body only", func(w http.ResponseWriter) { w.Write([]byte("hi")) }, 200},
		{"404", func(w http.ResponseWriter) { w.WriteHeader(404) }, 404},
		{"503 via http.Error", func(w http.ResponseWriter) { http.Error(w, "no", 503) }, 503},
		{"interim 103 then 200", func(w http.ResponseWriter) { w.WriteHeader(103); w.WriteHeader(200) }, 200},
		{"101 websocket upgrade", func(w http.ResponseWriter) { w.WriteHeader(101) }, 101},
		{"first status wins", func(w http.ResponseWriter) { w.WriteHeader(502); w.Write([]byte("x")) }, 502},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			real := httptest.NewRecorder()
			s := &statusRecorder{ResponseWriter: real}
			c.do(s)
			if s.Status() != c.want {
				t.Errorf("Status() = %d, want %d", s.Status(), c.want)
			}
		})
	}
}

// the reverse proxy reaches the real writer through Unwrap (for flushing and upgrades)
func TestStatusRecorderUnwrap(t *testing.T) {
	real := httptest.NewRecorder()
	s := &statusRecorder{ResponseWriter: real}
	if err := http.NewResponseController(s).Flush(); err != nil {
		t.Fatalf("Flush through the recorder failed: %v", err)
	}
	if !real.Flushed {
		t.Error("the real writer wasn't flushed")
	}
}

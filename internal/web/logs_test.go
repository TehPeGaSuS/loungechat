package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Only a download that reached the file's end counts as sent.
func TestSentWriter(t *testing.T) {
	file := bytes.Repeat([]byte("x"), 1000)
	for _, c := range []struct {
		method, rng string
		want        bool
	}{
		{"GET", "", true},
		{"GET", "bytes=400-", true}, // resumed
		{"GET", "bytes=0-399", false},
		{"GET", "bytes=0-0", false},
		{"GET", "bytes=0-10,990-", false}, // several parts
		{"GET", "bytes=5000-", false},
		{"HEAD", "", false},
	} {
		r := httptest.NewRequest(c.method, "/api/logs", nil)
		if c.rng != "" {
			r.Header.Set("Range", c.rng)
		}
		sw := &sentWriter{ResponseWriter: httptest.NewRecorder()}
		http.ServeContent(sw, r, "", time.Now(), bytes.NewReader(file))
		if got := sw.all(1000); got != c.want {
			t.Errorf("%s %q: %v, want %v", c.method, c.rng, got, c.want)
		}
	}
}

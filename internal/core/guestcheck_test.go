package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestCheckGuestNetwork(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "https://chat.example.org" {
			http.Error(w, "not permitted", http.StatusForbidden)
			return
		}
		if c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}); err == nil {
			c.CloseNow()
		}
	})
	plain, tls := httptest.NewServer(h), httptest.NewTLSServer(h)
	defer plain.Close()
	defer tls.Close()
	ws := func(u string) string { return "ws" + strings.TrimPrefix(u, "http") }
	for _, c := range []struct{ url, origin, want string }{
		{ws(plain.URL), "https://chat.example.org", "ok"},
		{ws(plain.URL), "http://192.168.1.10:9000", "origin"},
		{ws(tls.URL), "https://chat.example.org", "cert-untrusted"},
		{"ws://127.0.0.1:1", "https://chat.example.org", "unreachable"},
	} {
		if got := CheckGuestNetwork(context.Background(), c.url, c.origin); got != c.want {
			t.Errorf("%s from %s: %s, want %s", c.url, c.origin, got, c.want)
		}
	}
}

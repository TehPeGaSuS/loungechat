package core

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
)

// tls_insecure covers wss:// hosts too, not only normal IRC over TLS.
func TestWebSocketSelfSigned(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"text.ircv3.net"}}); err == nil {
			c.CloseNow()
		}
	}))
	defer srv.Close()
	url := "wss" + strings.TrimPrefix(srv.URL, "https")
	var d net.Dialer
	var asked atomic.Bool
	if _, err := dialWebSocket(context.Background(), url, d.DialContext, nil, false, &asked); err == nil {
		t.Error("self-signed certificate accepted without tls_insecure")
	}
	c, err := dialWebSocket(context.Background(), url, d.DialContext, nil, true, &asked)
	if err != nil {
		t.Fatalf("self-signed certificate refused with tls_insecure: %v", err)
	}
	c.c.CloseNow()
}

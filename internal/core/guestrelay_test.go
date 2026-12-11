package core

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"loungechat/internal/config"

	"github.com/coder/websocket"
)

func TestGuestLine(t *testing.T) {
	for in, want := range map[string]string{
		"NICK bob":                       "NICK bob",
		"USER lc1 0 * :Bob B":            "USER guest 0 * :Bob B",
		"user  lc1 0 * :Bob":             "USER guest 0 * :Bob",
		"@a=b :x USER lc1 0 * :Bob":      "USER guest 0 * :Bob",
		"WEBIRC pw gw host 1.2.3.4":      "",
		" webirc pw gw host 1.2.3.4":     "",
		"@a=b WEBIRC pw gw host 1.2.3.4": "",
		":x WEBIRC pw gw host 1.2.3.4":   "",
		"W\x00EBIRC pw gw h 1.2.3.4":     "",
		"PASS pw_1.2.3.4_host":           "",
		"@+draft/reply=1 PRIVMSG #a :hi": "@+draft/reply=1 PRIVMSG #a :hi",
		"":                               "",
	} {
		if got, _ := guestLine(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestGuestRelay(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 20)
	go func() { // the ircd
		c, err := ln.Accept()
		if err != nil {
			return
		}
		c.Write([]byte("NOTICE * :caf\xe9\r\n")) // Latin-1
		for sc := bufio.NewScanner(c); sc.Scan(); {
			got <- sc.Text()
		}
		close(got)
	}()
	f := false
	n := &config.PublicNetwork{Name: "t", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, TLS: &f}
	m, err := NewManager(&config.Config{WebIRC: []config.WebIRC{{Host: "127.0.0.1", Password: "pw"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := websocket.Accept(w, r, nil); err == nil {
			m.GuestRelay(r.Context(), c, n, "::1")
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Write(ctx, websocket.MessageText, []byte("NICK bob\r\nWEBIRC a b c d\r\nUSER lc1 0 * :Bob"))
	if _, b, err := c.Read(ctx); err != nil || string(b) != "NOTICE * :caf�" {
		t.Errorf("from the network: %q, %v", b, err)
	}
	next := func() string {
		select {
		case s := <-got:
			return s
		case <-ctx.Done():
			return "(timeout)"
		}
	}
	if s := next(); !strings.HasPrefix(s, "WEBIRC pw loungechat ") || !strings.HasSuffix(s, " 0::1") {
		t.Errorf("first line: %q", s)
	}
	for _, want := range []string{"NICK bob", "USER guest 0 * :Bob"} {
		if s := next(); s != want {
			t.Errorf("got %q, want %q", s, want)
		}
	}
	c.Close(websocket.StatusNormalClosure, "")
	if s := next(); s != "QUIT :Page closed" {
		t.Errorf("after the browser left: %q", s)
	}
}

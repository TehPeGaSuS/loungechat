package core

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"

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
		if got, _ := guestLine(in, "guest"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func guestManager(t *testing.T, dsn string, cfg *config.Config) *Manager {
	st, err := store.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m, err := NewManager(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestGuestIdent(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "t.db")
	open := func() *Manager { return guestManager(t, dsn, &config.Config{}) }
	m := open()
	id := func(ip string) string { return m.GuestIdent(ip, "irc.example.net") }
	a := id("203.0.113.7")
	if !regexp.MustCompile(`^g[a-z2-7]{8}$`).MatchString(a) {
		t.Errorf("ident %q", a)
	}
	for i := range 1000 { // never mistaken for an account's lc<id> or IRCCloud's uid<n>
		if g := id(fmt.Sprintf("198.51.%d.%d", i/250, i%250)); loungeAvatar(g) != "" || irccloudAvatar(g) != "" || g[0] != 'g' {
			t.Fatalf("guest ident %q looks like an account's", g)
		}
	}
	if a == id("203.0.113.8") || id("2001:db8:0:1::1") == id("2001:db8:0:2::1") {
		t.Error("different addresses share an ident")
	}
	if a != id("::ffff:203.0.113.7") || id("2001:db8:0:1::1") != id("2001:db8:0:1:aaaa::9") {
		t.Error("the same client got different idents")
	}
	if m.GuestIdent("203.0.113.7", "irc.other.net") == a || m.GuestIdent("203.0.113.7", "IRC.example.net") != a {
		t.Error("the ident should differ per network (host, case-insensitive)")
	}
	if b := open().GuestIdent("203.0.113.7", "irc.example.net"); b != a {
		t.Errorf("changed after a restart: %q, %q", a, b)
	}
}

func TestGuestIdentWord(t *testing.T) {
	conf := &config.Config{Public: config.Public{Ident: "guest"}, WebIRC: []config.WebIRC{{Host: "irc.example.org"}}}
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), conf)
	for host, word := range map[string]bool{"irc.example.org": true, "wss://irc.example.net": true, "irc.shared.example": false} {
		a, b := m.GuestIdent("203.0.113.7", host), m.GuestIdent("203.0.113.8", host)
		if (a == "guest") != word || (a == b) != word {
			t.Errorf("%s: %q %q", host, a, b)
		}
	}
}

func TestGuestSTSLog(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	m := &Manager{}
	n := &config.PublicNetwork{Name: "Ex", Host: "irc.example.org", Port: 6667}
	for _, l := range []string{":s NOTICE * :sts=port=1", ":s CAP * LS :batch sts=duration=5", ":s CAP * LS :batch"} {
		m.guestSTS(n, l)
	}
	if out.Len() > 0 {
		t.Errorf("logged: %s", out.String())
	}
	for range 3 {
		m.guestSTS(n, ":s CAP * LS * :batch sts=port=6697,duration=5 sasl\r")
	}
	if s := out.String(); strings.Count(s, "\n") != 1 || !strings.Contains(s, "port = 6697") {
		t.Errorf("want one line: %q", s)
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
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{WebIRC: []config.WebIRC{{Host: "127.0.0.1", Password: "pw"}}})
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
	for _, want := range []string{"NICK bob", "USER " + m.GuestIdent("::1", n.Host) + " 0 * :Bob"} {
		if s := next(); s != want {
			t.Errorf("got %q, want %q", s, want)
		}
	}
	c.Close(websocket.StatusNormalClosure, "")
	if s := next(); s != "QUIT :Page closed" {
		t.Errorf("after the browser left: %q", s)
	}
}

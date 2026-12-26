package core

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"loungechat/internal/store"
)

func TestBouncerNetworksNotify(t *testing.T) {
	m, mk, add := suspendSetup(t)
	port, joined, _ := fakeIRC(t)
	alice := mk("alice", false)
	if err := add(alice, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	u := m.loaded(alice)
	first := u.netList()[0]
	for i := 0; ; i++ {
		if s := attrString(first.entry().attrs); strings.HasSuffix(s, "state=connected") {
			break
		} else if i > 200 {
			t.Fatal(s)
		}
		time.Sleep(20 * time.Millisecond)
	}

	app := func(caps string) (net.Conn, func(until string) string) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		srv, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		go m.serveDown(srv)
		c.SetDeadline(time.Now().Add(20 * time.Second))
		auth := base64.StdEncoding.EncodeToString([]byte("\x00alice\x00password1"))
		io.WriteString(c, "CAP LS 302\r\nCAP REQ :sasl batch "+caps+"\r\nNICK x\r\nUSER x 0 * :x\r\nAUTHENTICATE PLAIN\r\nAUTHENTICATE "+auth+"\r\nCAP END\r\n")
		r := bufio.NewReader(c)
		return c, func(until string) string { // the BOUNCER lines up to one with until
			t.Helper()
			got := ""
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					t.Fatalf("waiting for %q: %v, got %s", until, err, got)
				}
				if strings.Contains(l, "BOUNCER NETWORK") {
					got += l[strings.Index(l, "BOUNCER NETWORK"):]
				}
				if strings.Contains(l, until) {
					return got
				}
			}
		}
	}
	_, read := app("soju.im/bouncer-networks soju.im/bouncer-networks-notify")
	plain, readPlain := app("soju.im/bouncer-networks")
	readPlain(" 422 ")

	id := first.cfg.ID
	if got, want := read(" BATCH -"), fmt.Sprintf("BOUNCER NETWORK %d name=Net;host=127.0.0.1;port=%d;tls=0;nickname=nick;state=connected\r\n", id, port); got != want {
		t.Errorf("first list %q, want %q", got, want)
	}

	// added, and connecting
	if err := u.AddNetwork(&store.Network{Name: "My Net", Host: "127.0.0.1", Port: port, Nick: "nick"}, ""); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	second := u.findNet("My Net")
	got := read("state=connected")
	if !strings.HasPrefix(got, fmt.Sprintf(`BOUNCER NETWORK %d name=My\sNet;host=`, second.cfg.ID)) || strings.Count(got, " name=") != 1 {
		t.Errorf("added: %q", got)
	}

	// only what changed
	upd := *second.cfg
	upd.Name = "Other"
	if err := u.EditNetwork(&upd); err != nil {
		t.Fatal(err)
	}
	if got, want := read(" name="), fmt.Sprintf("BOUNCER NETWORK %d name=Other\r\n", upd.ID); got != want {
		t.Errorf("renamed: %q, want %q", got, want)
	}

	// disconnected by the user: not "connecting"
	first.setEnabled(false)
	first.stop("bye")
	if got := read("state=disconnected"); strings.Contains(got, " name=") {
		t.Errorf("disconnected: %q", got)
	}

	if err := u.RemoveNetwork(upd.ID); err != nil {
		t.Fatal(err)
	}
	read(fmt.Sprintf("BOUNCER NETWORK %d *", upd.ID))

	// the app that didn't ask was told nothing, until it asks
	io.WriteString(plain, "PING :a\r\n")
	if got := readPlain("PONG"); got != "" {
		t.Errorf("without the capability: %q", got)
	}
	io.WriteString(plain, "CAP REQ :soju.im/bouncer-networks-notify\r\n")
	if got := readPlain(" BATCH -"); strings.Count(got, "BOUNCER NETWORK") != 1 || !strings.Contains(got, "state=disconnected") {
		t.Errorf("asked later: %q", got)
	}
}

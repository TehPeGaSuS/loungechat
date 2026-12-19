package core

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/irc.v4"
)

func TestMonitor(t *testing.T) {
	n, _, _, feed, _ := multiRig(t)
	var out bytes.Buffer
	n.conn = irc.NewConn(&out)
	mk := func() *Down {
		return &Down{out: make(chan string, 50), closed: make(chan struct{}), caps: map[string]bool{}, n: n, u: n.u, nick: "me"}
	}
	d1, d2 := mk(), mk()
	n.downs = map[*Down]bool{d1: true, d2: true}
	check := func(what string, want ...string) {
		t.Helper()
		var got []string
		for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				got = append(got, l)
			}
		}
		out.Reset()
		if !reflect.DeepEqual(got, want) && len(got)+len(want) > 0 {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	read := func(d *Down) string {
		var s []string
		for len(d.out) > 0 {
			_, l, _ := strings.Cut(strings.TrimSpace(<-d.out), " ")
			s = append(s, l)
		}
		return strings.Join(s, "|")
	}
	app := func(d *Down, l, want string) {
		t.Helper()
		if !d.monitorCmd(irc.MustParseMessage(l)) {
			t.Error("not handled")
		}
		if got := read(d); got != want {
			t.Errorf("%s: %q, want %q", l, got, want)
		}
	}
	pres := func(nick string) string {
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.presence(n.buffers[nick])
	}
	if d1.monitorCmd(irc.MustParseMessage("MONITOR L")) {
		t.Error("the network has no MONITOR")
	}
	n.mu.Lock()
	n.getBuffer("Ana", "query")
	n.mu.Unlock()
	check("no MONITOR")
	n.nick, n.cfg.Nick = "me_", "me" // waiting for our nick
	feed(":s 005 me_ MONITOR=4 :are supported by this server")
	check("005", "MONITOR + me,Ana")
	read(d1)
	read(d2)
	feed(":s 731 me_ :ana")
	if pres("ana") != "offline" {
		t.Error(pres("ana"))
	}
	feed(":s 730 me_ :Ana!a@h")
	n.caps["extended-monitor"] = true
	if pres("ana") != "online" || n.hosts["ana"] != "a@h" {
		t.Error(pres("ana"), n.hosts)
	}
	feed(":Ana!a@h AWAY :lunch")
	if pres("ana") != "away" {
		t.Error(pres("ana"))
	}
	if read(d1)+read(d2) != "" {
		t.Error("told apps that didn't ask")
	}
	// our nick is free
	feed(":s 731 me_ :me")
	check("free", "NICK me")
	feed(":me_!m@h NICK me")
	check("got it", "MONITOR - me")
	read(d1)
	read(d2)

	// lists of the apps, in one list upstream
	app(d1, "MONITOR + ana,Bob", "730 me :ana!a@h") // known already
	check("d1", "MONITOR + Bob")
	app(d2, "MONITOR + bob", "")
	check("d2")
	feed(":s 730 me :Bob!b@h")
	if a, b := read(d1), read(d2); a != "730 me Bob!b@h" || b != a {
		t.Errorf("%q %q", a, b)
	}
	app(d1, "MONITOR L", "732 me :Bob,ana|733 me :End of MONITOR list")
	app(d2, "MONITOR S", "730 me :bob!b@h")
	app(d1, "MONITOR C", "")
	check("still wanted by d2")
	app(d2, "MONITOR + c1,c2,c3,c4", "734 me 4 c4 :Monitor list is full.")
	check("limit", "MONITOR - ana", "MONITOR + c1,c2,c3")
	app(d2, "MONITOR - c1,c2,c3", "")
	check("room again", "MONITOR - c1,c2,c3", "MONITOR + Ana")
	n.mu.Lock()
	delete(n.downs, d2)
	n.syncMonitor()
	n.mu.Unlock()
	check("app gone", "MONITOR - bob")
	feed(":Ana!a@h NICK Anna")
	check("renamed", "MONITOR - ana", "MONITOR + Anna")
	n.mu.Lock()
	id := n.buffers["anna"].ID
	n.mu.Unlock()
	if err := n.u.CloseBuffer(id); err != nil {
		t.Fatal(err)
	}
	check("closed", "MONITOR - anna")
}

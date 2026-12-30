package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"loungechat/internal/store"
)

func TestBouncerInfo(t *testing.T) {
	m, mk, add := suspendSetup(t)
	port, joined, _ := fakeIRC(t)
	alice := mk("alice", false)
	if err := add(alice, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	u := m.loaded(alice)
	n := u.findNet("Net")
	d := &Down{m: m, u: u, n: n, registered: true, nick: "nick", client: "wee", ip: "192.0.2.7", out: make(chan string, 2048), closed: make(chan struct{}),
		caps: map[string]bool{"server-time": true}, pending: map[string]int{}}
	other := &Down{m: m, u: u, ip: "192.0.2.8", caps: map[string]bool{}}
	ask := bouncerRig(d)
	want := func(cmd, answer string) {
		t.Helper()
		if got := ask(cmd); got != answer {
			t.Errorf("%s: %q, want %q", cmd, got, answer)
		}
	}
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		n.mu.Lock()
		ok := n.connected
		n.mu.Unlock()
		if ok {
			break
		} else if time.Now().After(end) {
			t.Fatal("not connected")
		}
	}

	want("channels", "No channels on Net")
	n.mu.Lock()
	in, out, left := n.getBuffer("#in", "channel"), n.getBuffer("#out", "channel"), n.getBuffer("#left", "channel")
	bob := n.getBuffer("bob", "query")
	in.Joined, in.In, out.Joined, out.In, left.Joined = true, true, true, false, false
	in.Users = map[string]*chanUser{"nick": {Nick: "nick"}, "bob": {Nick: "bob"}}
	n.mu.Unlock()
	list := "Channels on Net:\n#in: joined, people: 2\n#left: left, history kept\n#out: not joined; tried again each time the network connects"
	want("channels", list)
	want("channels net", list)
	want("channels nope", "No network called nope")

	web := u.Attach("192.0.2.9")
	u.mu.Lock()
	if u.downs == nil {
		u.downs = map[*Down]bool{}
	}
	u.downs[d], u.downs[other] = true, true
	u.mu.Unlock()
	want("clients", "Browser from 192.0.2.9\nIRC app for all networks from 192.0.2.8\nIRC app wee on Net from 192.0.2.7 (this one)")
	u.mu.Lock()
	delete(u.downs, d)
	delete(u.downs, other)
	u.mu.Unlock()
	u.Detach(web)

	// history
	say := func(b *bufState, i int, x store.Message) {
		x.BufferID, x.Time, x.Type = b.ID, 1700000000000+int64(i)*1000, "message"
		if err := m.store.AddMessage(t.Context(), &x); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 700 {
		say(in, i, store.Message{Nick: "bob", Text: fmt.Sprint("line ", i)})
	}
	say(in, 700, store.Message{Nick: "eve", Text: "hidden", Ignored: "eve!*@*"})
	say(bob, 1, store.Message{Nick: "bob", Text: "hi"})
	say(bob, 2, store.Message{Nick: "nick", Text: "one\ntwo", Self: true})
	raw := func(cmd string) []string {
		d.bouncerCmd(strings.Fields(cmd))
		var l []string
		for len(d.out) > 0 {
			l = append(l, <-d.out)
		}
		return l
	}
	l := raw("history #IN 3")
	if len(l) != 4 || !strings.HasSuffix(l[0], ":#in, last messages: 3") || !strings.HasPrefix(l[1], "@time=2023-") ||
		!strings.HasSuffix(l[1], ":bob PRIVMSG #in :line 697") || !strings.HasSuffix(l[3], ":line 699") {
		t.Errorf("%q", l)
	}
	if l := raw("history #in"); len(l) != 1+playDefault {
		t.Errorf("%d lines by default", len(l))
	}
	if l := raw("history #in 99999"); len(l) != 1+playMax || !strings.HasSuffix(l[1], ":line 200") {
		t.Errorf("%d lines at most", len(l))
	}
	if l := raw("history bob"); len(l) != 4 || !strings.HasSuffix(l[1], ":bob PRIVMSG nick hi") || !strings.HasSuffix(l[2], ":nick PRIVMSG bob one") || !strings.HasSuffix(l[3], ":nick PRIVMSG bob two") {
		t.Errorf("conversation: %q", l)
	}
	for i := range 300 { // long messages don't overflow the app's queue
		say(out, i, store.Message{Nick: "bob", Text: strings.Repeat("x\n", 9) + "x"})
	}
	if l := raw("history #out 300"); len(l) != 1+playLines {
		t.Errorf("%d lines of long messages", len(l))
	}
	for range cap(d.out) - playSpare - 5 { // still sending: only what fits
		d.out <- "x"
	}
	d.bouncerCmd(strings.Fields("history #in 100"))
	d.bouncerCmd(strings.Fields("history #in 100"))
	select {
	case <-d.closed:
		t.Error("closed")
	default:
	}
	last := ""
	for len(d.out) > 0 {
		last = <-d.out
	}
	if !strings.Contains(last, "still sending") && !strings.Contains(last, "Still sending") {
		t.Errorf("with a full queue: %q", last)
	}
	want("history #left", "#left has no messages")
	want("history #nope", "No channel or conversation called #nope")
	want("history", "Usage: "+infoHelp[0])
	want("history #in lots", "Usage: "+infoHelp[0])
	d.n = nil
	want("history #in", "Ask on the connection of the network it's on")
}

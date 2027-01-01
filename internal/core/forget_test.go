package core

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"loungechat/internal/store"
)

// People are forgotten when they're gone, and their host comes from the history.
func TestForget(t *testing.T) {
	r := newParityRig(t, "forget", []string{"extended-join", "away-notify"})
	n := r.n
	do := func(lines ...string) {
		for _, l := range lines {
			r.step(t, "< "+l)
		}
	}
	known := func(nick string) (host, name string) {
		n.mu.Lock()
		defer n.mu.Unlock()
		if p := n.people[nick]; p != nil {
			name = p.Realname
		}
		return n.hosts[nick], name
	}
	check := func(what, nick, host, name string) {
		t.Helper()
		if h, rn := known(nick); h != host || rn != name {
			t.Errorf("%s: %s = %q %q, want %q %q", what, nick, h, rn, host, name)
		}
	}
	do(":me!u@h JOIN #d * :me", ":Dave!d@dave.host JOIN #c acc :Dave D", ":Dave!d@dave.host JOIN #d acc :Dave D",
		":Dave!d@dave.host AWAY :out", ":Dave!d@dave.host PART #c")
	check("still in #d", "dave", "d@dave.host", "Dave D")
	do(":Dave!d@dave.host PART #d :bye")
	check("left both", "dave", "", "")
	if n.away["dave"] {
		t.Error("dave is still away")
	}
	for _, c := range []struct{ in, want string }{{"dave", "*!*@dave.host"}, {"DAVE", "*!*@dave.host"}, {"nobody", "nobody!*@*"}} {
		if got := n.suggestMask(c.in); got != c.want {
			t.Errorf("mask of %s = %s, want %s", c.in, got, c.want)
		}
	}
	if ev, err := n.u.UserInfo(n.cfg.ID, "Dave"); err != nil || ev.Host != "d@dave.host" {
		t.Errorf("nick card: %+v %v", ev, err)
	}

	do(":erin!e@erin.host JOIN #c * :Erin", ":bob!b@h KICK #c erin :out")
	check("kicked", "erin", "", "")
	do(":fay!f@fay.host JOIN #c * :Fay", ":fay!f@fay.host NICK fay2")
	check("old nick", "fay", "", "")
	check("new nick", "fay2", "f@fay.host", "Fay")
	do(":fay2!f@fay.host QUIT :gone@home now")
	check("quit", "fay2", "", "")
	if got := n.suggestMask("fay2"); got != "*!*@fay.host" {
		t.Errorf("after the quit: %s", got)
	}

	// an open conversation keeps them; closing it doesn't
	do(":gil!g@gil.host JOIN #c * :Gil", ":gil!g@gil.host PRIVMSG me :hi", ":gil!g@gil.host PART #c")
	check("conversation open", "gil", "g@gil.host", "Gil")
	n.mu.Lock()
	q := n.buffers["gil"].ID
	n.mu.Unlock()
	if err := n.u.CloseBuffer(q); err != nil {
		t.Fatal(err)
	}
	check("conversation closed", "gil", "", "")

	// leaving a channel: one event for everybody in it
	do(":me!u@h JOIN #big * :me")
	for i := range 20 {
		do(fmt.Sprintf(":p%d!u@h%d JOIN #big * :P %d", i, i, i))
	}
	cl := n.u.Attach("192.0.2.2") // step() reads r.c's events
	do(":me!u@h PART #big")
	var types []string
	for len(cl.C) > 0 {
		ev := <-cl.C
		if ev.Type == "realname" || ev.Type == "realnames" {
			types = append(types, fmt.Sprint(ev.Type, len(ev.Realnames)))
		}
	}
	check("we left", "p3", "", "")
	if !slices.Equal(types, []string{"realnames20"}) {
		t.Errorf("events: %v", types)
	}

	// someone outside our channels who wrote to us: with the next sweep
	do(":spam!s@spam.host INVITE me :#x")
	check("outsider", "spam", "s@spam.host", "")
	n.mu.Lock()
	n.swept = time.Now().Add(-2 * time.Hour)
	n.mu.Unlock()
	do(":bob!b@h PRIVMSG #c :hi")
	check("swept", "spam", "", "")
	check("still here", "bob", "b@h", "")
}

func TestLineHost(t *testing.T) {
	for _, c := range []struct{ typ, text, want string }{
		{"join", "u@h", "u@h"}, {"join", "u@h\x1facc\x1fReal @ Name", "u@h"}, {"join", "", ""},
		{"part", "u@h\x1fbye", "u@h"}, {"quit", "me@example.org", ""}, {"quit", "\x1fbye", ""},
		{"chghost", "a@old b@new", "b@new"}, {"message", "u@h\x1fx", ""},
	} {
		if got := lineHost(&store.Message{Type: c.typ, Text: c.text}); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.typ, c.text, got, c.want)
		}
	}
}

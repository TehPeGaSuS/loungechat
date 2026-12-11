package core

import (
	"testing"

	"loungechat/internal/store"
)

func TestRedactRaw(t *testing.T) {
	for in, want := range map[string]string{
		"PASS hunter2":                                 "PASS ***",
		"PASS :hunter2 with space":                     "PASS ***",
		"WEBIRC secret gateway host 1.2.3.4":           "WEBIRC *** gateway host 1.2.3.4",
		"OPER admin s3cret":                            "OPER admin ***",
		"AUTHENTICATE PLAIN":                           "AUTHENTICATE PLAIN",
		"AUTHENTICATE +":                               "AUTHENTICATE +",
		"AUTHENTICATE YWxpY2UAYWxpY2UAaHVudGVyMg==":    "AUTHENTICATE ***",
		"NS IDENTIFY hunter2":                          "NS IDENTIFY ***",
		"NICKSERV identify alice hunter2":              "NICKSERV identify ***",
		"NS SET PASSWORD newpass":                      "NS SET PASSWORD ***",
		"NS INFO alice":                                "NS INFO alice",
		"PRIVMSG NickServ :IDENTIFY hunter2":           "PRIVMSG NickServ :IDENTIFY ***",
		":alice!a@h PRIVMSG NickServ :REGISTER pw e@x": ":alice!a@h PRIVMSG NickServ :REGISTER ***",
		"@time=x :a!b@c PRIVMSG nickserv :id pw":       "@time=x :a!b@c PRIVMSG nickserv :id ***",
		"PRIVMSG #chan :IDENTIFY is a word":            "PRIVMSG #chan :IDENTIFY is a word",
		":server 001 alice :Welcome":                   ":server 001 alice :Welcome",
		"PING :x":                                      "PING :x",
	} {
		if got := redactRaw(in); got != want {
			t.Errorf("redactRaw(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRawReadLines(t *testing.T) {
	m := &Manager{users: map[int64]*UserState{}}
	u := &UserState{m: m, clients: map[*Client]struct{}{}, networks: map[int64]*NetConn{}}
	n := &NetConn{u: u, cfg: &store.Network{ID: 7}}
	u.networks[7] = n
	c := &Client{C: make(chan Event, 10), Closed: make(chan struct{})}
	u.clients[c] = struct{}{}

	n.rawRead([]byte("PING :before\r\nPAR")) // nobody watching yet
	u.SetRaw(c, 7, true)
	n.rawRead([]byte("TIAL\r\n:a PRIVMSG #x :hi\r\n"))
	u.SetRaw(c, 7, false)
	n.rawRead([]byte("PING :after\r\n"))
	var got []string
	for len(c.C) > 0 {
		got = append(got, (<-c.C).Line)
	}
	if len(got) != 2 || got[0] != "PARTIAL" || got[1] != ":a PRIVMSG #x :hi" {
		t.Fatalf("raw lines = %q", got)
	}
	u.SetRaw(c, 7, true)
	u.mu.Lock()
	u.dropRaw(c)
	u.mu.Unlock()
	if n.rawSubs.Load() != 0 {
		t.Fatalf("rawSubs = %d after the window went away", n.rawSubs.Load())
	}
}

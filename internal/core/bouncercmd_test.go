package core

import (
	"bufio"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/store"
)

func TestBouncerCommands(t *testing.T) {
	m, mk, add := suspendSetup(t)
	// a network that notes what it's sent
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	lines := make(chan string, 100)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				for r := bufio.NewScanner(c); r.Scan(); {
					switch l := r.Text(); {
					case strings.HasPrefix(l, "CAP LS"):
						io.WriteString(c, ":s CAP * LS :\r\n")
					case strings.HasPrefix(l, "USER"):
						io.WriteString(c, ":s 001 nick :hi\r\n:s 422 nick :no motd\r\n")
					case strings.HasPrefix(l, "PRIVMSG"), strings.HasPrefix(l, "NOTICE"), strings.HasPrefix(l, "TAGMSG"):
						lines <- l
					}
				}
			}()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	alice := mk("alice", false)
	if err := add(alice, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	u := m.loaded(alice)
	if err := u.AddNetwork(&store.Network{Name: "My Net", Host: "127.0.0.1", Port: port, Nick: "nick"}, ""); err != nil {
		t.Fatal(err)
	}
	one, two := u.findNet("Net"), u.findNet("My Net")
	for i := 0; ; i++ {
		one.mu.Lock()
		ok := one.connected
		one.mu.Unlock()
		if ok {
			break
		} else if i > 300 {
			t.Fatal("not connected")
		}
		time.Sleep(20 * time.Millisecond)
	}
	d := &Down{m: m, u: u, n: one, registered: true, nick: "nick", out: make(chan string, 100), closed: make(chan struct{}),
		caps: map[string]bool{}, pending: map[string]int{}}
	raw := func(l string) []string {
		t.Helper()
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		if !d.handle(msg) {
			t.Fatal("closed")
		}
		out := []string{}
		for len(d.out) > 0 {
			out = append(out, <-d.out)
		}
		return out
	}
	const from = ":*bouncer!loungechat@loungechat PRIVMSG nick :"
	check := func(cmd string, want ...string) {
		t.Helper()
		got := raw("PRIVMSG *Bouncer :" + cmd)
		if len(got) != len(want) {
			t.Fatalf("%s: got %q, want %q", cmd, got, want)
		}
		for i := range got {
			if s, ok := strings.CutPrefix(got[i], from); !ok || !strings.HasPrefix(s, want[i]) {
				t.Errorf("%s: got %q, want %q", cmd, got[i], want[i])
			}
		}
	}
	rules := func(n *NetConn) string {
		l, err := m.store.Ignores(t.Context(), n.cfg.ID)
		if err != nil {
			t.Fatal(err)
		}
		s := []string{}
		for _, i := range l {
			s = append(s, strings.TrimSpace(i.Mask+" "+i.Channels))
		}
		return strings.Join(s, "|")
	}

	check("help", slices.Concat(infoHelp, ignoreHelp, networkHelp, identityHelp, bouncerNotes, []string{secretNote})...)
	check("dance", `Unknown command "dance"`)
	check("ignore", ignoreHelp...)
	check("ignore list", "Nobody is ignored on Net")
	check("ignore add bob", "Ignoring on Net: bob!*@*")
	check("ignore add *!*@bad.host 7d #a #b", "Ignoring on Net: *!*@bad.host in #a #b until 20")
	check("ignore add my_net carl", "Ignoring on My Net: carl!*@*")
	check("ignore add nope carl", "No network called nope")
	if got := rules(one) + " / " + rules(two); got != "bob!*@*|*!*@bad.host #a #b / carl!*@*" {
		t.Error(got)
	}
	check("ignore add dave 7d soon", "Usage: ignore add")
	check("ignore add *", "That would ignore everyone")
	check("ignore add", "Usage: ignore add")
	check("ignore list", "Ignored on Net:", "1. bob!*@*", "2. *!*@bad.host in #a #b until 20")
	check("ignore del 9", "No matching ignore")
	check("ignore del nope 1", "No network called nope")
	check("ignore del 2", "No longer ignoring on Net: *!*@bad.host in #a #b")
	check("ignore del My_Net carl", "No longer ignoring on My Net: carl!*@*")
	if got := rules(one) + " / " + rules(two); got != "bob!*@* / " {
		t.Error(got)
	}

	// the connection for all networks
	d.n = nil
	check("ignore add bob", "Say which network")
	check("ignore list", "Ignored on Net:", "1. bob", "Nobody is ignored on My Net")
	check("ignore del net bob", "No longer ignoring on Net: bob")
	d.n = one

	// its own line comes back if the app wants that; no answer to the rest
	if got := raw("NOTICE *bouncer :help"); len(got) != 0 {
		t.Errorf("notice: %q", got)
	}
	if got := raw("PRIVMSG *bouncer :\x01VERSION\x01"); len(got) != 0 {
		t.Errorf("CTCP: %q", got)
	}
	if got := raw("@+typing=active TAGMSG *bouncer"); len(got) != 0 {
		t.Errorf("typing: %q", got)
	}
	d.caps["echo-message"] = true
	if got := raw("PRIVMSG *bouncer :ignore list"); len(got) != 2 || got[0] != ":nick!loungechat@loungechat PRIVMSG *bouncer :ignore list" {
		t.Errorf("echo: %q", got)
	}

	// the network sees none of it, only what's for someone else
	raw("PRIVMSG bouncer :hello")
	if got := recv(t, "message", lines); got != "PRIVMSG bouncer hello" {
		t.Errorf("the network got %q", got)
	}
}

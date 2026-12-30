package core

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/store"
)

func TestBouncerIdentity(t *testing.T) {
	m, mk, add := suspendSetup(t)
	port, joined, _ := fakeIRC(t)
	alice := mk("alice", false)
	if err := add(alice, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	u := m.loaded(alice)
	n := u.findNet("Net")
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
	d := &Down{m: m, u: u, n: n, registered: true, nick: "nick", ip: "127.0.0.1", out: make(chan string, 100), closed: make(chan struct{}),
		caps: map[string]bool{}, pending: map[string]int{}}
	ask := bouncerRig(d)
	want := func(cmd, re string) {
		t.Helper()
		if got := ask(cmd); !regexp.MustCompile(`^(?s:` + re + `)$`).MatchString(got) {
			t.Errorf("%s: %q, want %s", cmd, got, re)
		}
	}
	stored := func() *store.Network {
		t.Helper()
		l, err := m.store.Networks(t.Context(), alice)
		if err != nil || len(l) != 1 {
			t.Fatal(l, err)
		}
		return l[0]
	}

	want("identity", regexp.QuoteMeta(strings.Join(identityHelp, "\n")+"\n"+secretNote))
	want("identity show", "Net: nick nick, username nick, real name nick\nSASL: off\nNickServ password: not set\nCertificate: none")

	// names
	want("identity set", "Usage.*")
	want("identity set nick", "Usage.*")
	want("identity set nope nick bob", "No such network")
	want("identity set nick #bob", "That isn't a valid nick")
	want("identity set username a b", "A username can't have spaces")
	want("identity set net nick bob", "Nick saved for Net\\.")
	want("identity set realname Bob the Builder", "Realname saved for Net. Reconnecting to use it.")
	recv(t, "connection", joined)
	if c := stored(); c.Nick != "bob" || c.Realname != "Bob the Builder" {
		t.Errorf("stored %+v", c)
	}

	// SASL: a new account reconnects, a new password waits
	want("identity sasl bob", "Usage.*")
	want("identity sasl bob Hunter2", "SASL account and password saved for Net. Reconnecting to use it.")
	recv(t, "connection", joined)
	if c := stored(); c.SASLUser != "bob" || c.SASLPass != "Hunter2" {
		t.Errorf("stored %+v", c)
	}
	want("identity sasl net bob Other3", "SASL account and password saved for Net. Used from the next connection.")
	want("identity nickserv Third4", "NickServ password saved for Net. Used from the next connection.")
	want("identity sasl bob half secret", "No such network")
	want("identity nickserv half secret", "No such network")
	want("identity sasl nte off", "No such network") // not an account whose password is "off"
	want("identity sasl net alice", "Net is one of your networks.*|net is one of your networks.*")
	want("identity nickserv net", ".*is one of your networks.*")
	if c := stored(); c.SASLPass != "Other3" || c.ServicesPass != "Third4" {
		t.Errorf("stored %+v", c)
	}
	if got := ask("identity show"); strings.Contains(got, "Other3") || strings.Contains(got, "Third4") || !strings.Contains(got, "SASL: account bob, password set\nNickServ password: set") {
		t.Errorf("show: %q", got)
	}

	// passwords: only over a connection nobody can read, and never echoed
	d.ip = "192.0.2.7"
	want("identity sasl bob Fourth5", "This connection has no TLS.*")
	want("identity nickserv Fourth5", "This connection has no TLS.*")
	d.ip = "127.0.0.1"
	d.caps["echo-message"] = true
	d.handle(&irc.Message{Command: "PRIVMSG", Params: []string{"*bouncer", "Identity SASL bob Fourth5"}})
	for got := ""; len(d.out) > 0; {
		if got = <-d.out; strings.Contains(got, "Fourth5") {
			t.Errorf("shown: %q", got)
		}
	}
	d.handle(&irc.Message{Command: "NOTICE", Params: []string{"*bouncer", "identity nickserv Fourth5"}})
	if got := <-d.out; !strings.HasSuffix(got, " NOTICE *bouncer :identity nickserv ***") {
		t.Errorf("echo: %q", got)
	}
	for in, out := range map[string]string{
		"identity net sasl bob pw": "identity ***", "identity nickserve pw": "identity ***", "sasl bob pw": "sasl ***",
		"identity sasl off": "identity sasl ***", "identity set nick bob": "identity set nick bob", "identity show": "identity show",
		"ignore add bob": "ignore add bob", "help": "help",
	} {
		if got := hideSecrets(in); got != out {
			t.Errorf("%q echoed as %q, want %q", in, got, out)
		}
	}
	d.caps["echo-message"] = false
	want("identity nickserv net off", "NickServ password removed for Net\\..*")
	want("identity sasl off", "SASL is off for Net. Reconnecting to use it.")
	recv(t, "connection", joined)
	if c := stored(); c.SASLUser != "" || c.SASLPass != "" || c.ServicesPass != "" {
		t.Errorf("stored %+v", c)
	}

	// certificate
	want("identity cert off", "Net has no certificate")
	got := ask("identity cert new")
	fp, _ := certFingerprints(stored().ClientCert)
	if fp == "" || !strings.HasPrefix(got, "Certificate made for Net. Reconnecting to use it.\nSHA-256: "+fp+"\nSHA-512: ") {
		t.Errorf("cert new: %q (%s)", got, fp)
	}
	recv(t, "connection", joined)
	want("identity cert net new", "Net already has a certificate.*")
	if now, _ := certFingerprints(stored().ClientCert); now != fp {
		t.Error("replaced")
	}
	want("identity cert maybe", "Usage.*")
	want("identity cert net off", "Certificate removed for Net. Reconnecting without it.")
	if stored().ClientCert != "" {
		t.Error("still there")
	}
}

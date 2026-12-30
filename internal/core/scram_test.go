package core

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

const (
	scramNonce  = "rOprNGfwEbeRWgbNEkqO"
	scramServer = "r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096"
	scramProof  = "c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ="
	scramVerify = "v=6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4="
)

// The example of RFC 7677.
func TestScram(t *testing.T) {
	login := func() *scram { return &scram{user: "user", pass: "pencil", nonce: scramNonce} }
	s := login()
	for _, x := range [][2]string{{"", "n,,n=user,r=" + scramNonce}, {scramServer, scramProof}, {scramVerify, ""}} {
		if got, err := s.next(x[0]); err != nil || got != x[1] {
			t.Fatalf("%q: %q %v", x[0], got, err)
		}
	}
	if _, err := s.next(""); err == nil {
		t.Error("went on after the end")
	}
	for _, bad := range []string{"", "e=other-error", strings.Replace(scramServer, "rOpr", "xOpr", 1), "r=" + scramNonce + ",s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096",
		strings.Replace(scramServer, "4096", "0", 1), strings.Replace(scramServer, "4096", "99999999", 1), "m=ext," + scramServer} {
		s := login()
		s.next("")
		if got, err := s.next(bad); err == nil {
			t.Errorf("%q accepted: %q", bad, got)
		}
	}
	s = login()
	s.next("")
	s.next(scramServer)
	if _, err := s.next("v=AAAA"); err != errScramServer {
		t.Errorf("wrong signature: %v", err)
	}
	if got := newScram("a,b=c", "x").first(); !strings.HasPrefix(got, "n=a=2Cb=3Dc,r=") {
		t.Error(got)
	}
}

func TestSASLScram(t *testing.T) {
	n, _, _, feed, _ := multiRig(t)
	var out bytes.Buffer
	n.conn = irc.NewConn(&out)
	n.downs = map[*Down]bool{}
	n.cfg.SASLUser, n.cfg.SASLPass = "user", "pencil"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	want := func(what string, w ...string) {
		t.Helper()
		got := strings.Split(strings.TrimSpace(out.String()), "\r\n")
		out.Reset()
		if strings.Join(got, "|") != strings.Join(w, "|") {
			t.Errorf("%s: %q, want %q", what, got, w)
		}
	}
	begin := func() {
		t.Helper()
		n.saslOK = false
		feed(":s CAP me NEW :sasl=PLAIN,SCRAM-SHA-256", ":s CAP me ACK :sasl")
		want("begin", "CAP REQ :sasl", "AUTHENTICATE SCRAM-SHA-256")
		n.scram.nonce = scramNonce
		feed("AUTHENTICATE +")
		want("first", "AUTHENTICATE "+b64("n,,n=user,r="+scramNonce))
	}
	begin()
	feed("AUTHENTICATE " + b64(scramServer))
	want("proof", "AUTHENTICATE "+b64(scramProof))
	feed("AUTHENTICATE " + b64(scramVerify))
	want("end", "AUTHENTICATE +")
	feed(":s 900 me me!m@h user :You are now logged in as user", ":s 903 me :ok")
	want("done", "")
	// an account without a SCRAM password: PLAIN as before
	begin()
	feed(":s 904 me :failed")
	want("fallback", "AUTHENTICATE PLAIN")
	feed("AUTHENTICATE +")
	want("plain", "AUTHENTICATE "+b64("user\x00user\x00pencil"))
	feed(":s 904 me :failed")
	want("no more", "")
	// nonsense from the server: stopped by us, then PLAIN
	begin()
	feed("AUTHENTICATE " + b64("hello"))
	want("abort", "AUTHENTICATE *")
	feed(":s 906 me :aborted")
	want("after abort", "AUTHENTICATE PLAIN")
	// an impostor gets nothing more
	begin()
	feed("AUTHENTICATE " + b64(scramServer))
	out.Reset()
	feed("AUTHENTICATE "+b64("v=AAAA"), ":s 906 me :aborted")
	want("impostor", "AUTHENTICATE *")
	if n.nsAlias != "none" {
		t.Error("the services password would still be sent")
	}
}

func TestUTF8Only(t *testing.T) {
	n, _, _, feed, _ := multiRig(t)
	n.cfg.EncodeOut = true
	n.setEnc("", true)
	on := func() bool { return n.enc.Load().out }
	if !on() {
		t.Fatal("setting ignored")
	}
	feed(":s 005 me UTF8ONLY :are supported by this server")
	if on() {
		t.Error("still sends in another encoding")
	}
	n.setEnc("", true) // settings saved again
	if on() {
		t.Error("saving the settings turned it back on")
	}
	feed(":s 005 me -UTF8ONLY :are supported by this server")
	if !on() {
		t.Error("not given back")
	}
	if got := fixUTF8("PRIVMSG #c :ol\xe1", charmap.Windows1252); got != "PRIVMSG #c :olá" {
		t.Error(got)
	}
}

func TestPreAway(t *testing.T) {
	n, _, _, feed, _ := multiRig(t)
	var out bytes.Buffer
	n.conn = irc.NewConn(&out)
	n.connected, n.downs = false, map[*Down]bool{}
	u := n.u
	u.rules.away = "Gone"
	n.caps[preAway] = true
	end := func() string {
		out.Reset()
		n.mu.Lock()
		n.preAwaySent = false
		n.capEnd()
		n.mu.Unlock()
		return strings.ReplaceAll(strings.TrimSpace(out.String()), "\r\n", "|")
	}
	if got := end(); got != "CAP END" {
		t.Errorf("just started: %q", got)
	}
	u.alone = time.Now().Add(-2 * awayGrace)
	c := u.Attach("1.2.3.4")
	if got := end(); got != "CAP END" {
		t.Errorf("someone's here: %q", got)
	}
	u.Detach(c)
	if got := end(); got != "CAP END" {
		t.Errorf("just left: %q", got)
	}
	u.alone = time.Now().Add(-2 * awayGrace)
	if got := end(); got != "AWAY :Gone|CAP END" {
		t.Errorf("nobody here: %q", got)
	}
	feed(":s 001 me :Welcome")
	q := n.outq
	set := func() bool { u.awayMu.Lock(); defer u.awayMu.Unlock(); return u.awaySet[n] }
	for i := 0; i < 200 && !set(); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if !set() {
		t.Fatal("not noted as away")
	}
	for len(q) > 0 {
		<-q
	}
	// an app in the background doesn't bring us back, one in use does
	here := func() int { u.mu.Lock(); defer u.mu.Unlock(); return u.ircN }
	d := &Down{u: u, out: make(chan string, 100), closed: make(chan struct{}), caps: map[string]bool{preAway: true}, nick: "me"}
	msg := func(s string) *irc.Message { m, _ := irc.ParseMessage(s); return m }
	if !d.awayCmd(msg("AWAY *")) || !d.absent {
		t.Error("AWAY * before registration")
	}
	d.n, d.registered = n, true
	n.mu.Lock()
	d.count(!d.absent)
	n.mu.Unlock()
	if here() != 0 {
		t.Error("a background app counts")
	}
	if !d.awayCmd(msg("AWAY")) || here() != 1 {
		t.Error("now in use")
	}
	select {
	case l := <-q:
		if l != "AWAY" {
			t.Errorf("sent %q", l)
		}
	case <-time.After(2 * time.Second):
		t.Error("not marked as back")
	}
	if d.awayCmd(msg("AWAY")) || d.awayCmd(msg("AWAY :lunch")) || here() != 1 {
		t.Error("an ordinary AWAY belongs to the network")
	}
	if !d.awayCmd(msg("AWAY *")) || here() != 0 {
		t.Error("back to the background")
	}
	delete(d.caps, preAway)
	if d.awayCmd(msg("AWAY *")) {
		t.Error("without the capability")
	}
	// one with causal.agency/passive never counts, also when it asks later
	d.absent, d.offered = false, capSet(nil)
	d.recount()
	if here() != 1 {
		t.Error("an ordinary app")
	}
	d.capCmd(msg("CAP REQ :" + passive))
	if !d.caps[passive] || here() != 0 {
		t.Error("a passive app counts")
	}
	d.capCmd(msg("CAP REQ :-" + passive))
	if here() != 1 {
		t.Error("no longer passive")
	}
}

// Against a real Ergo: ERGO=127.0.0.1:16667 with an account sc / pencil.
func TestErgo(t *testing.T) {
	if os.Getenv("ERGO") == "" {
		t.Skip("ERGO not set")
	}
	conf := &config.Config{}
	conf.Upstream.AllowPrivate = true
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), conf)
	uid, _ := m.store.CreateUser(t.Context(), "tester", "x", false)
	usr, _ := m.store.UserByID(t.Context(), uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	u.rules.away, u.alone = "Gone", time.Now().Add(-time.Hour)
	if err := u.AddNetwork(&store.Network{Name: "E", Host: "127.0.0.1", Port: 16667, Nick: "scnick", SASLUser: "sc", SASLPass: "pencil", EncodeOut: true}, ""); err != nil {
		t.Fatal(err)
	}
	n := u.netList()[0]
	defer n.stop("x")
	for i := 0; i < 500; i++ {
		n.mu.Lock()
		ok := n.connected && n.utf8Only
		n.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.connected || !n.saslOK || n.saslMech != "SCRAM-SHA-256" || !n.preAwaySent || !n.utf8Only || n.enc.Load().out {
		t.Errorf("connected %v, login %v %s, away %v, utf8 %v", n.connected, n.saslOK, n.saslMech, n.preAwaySent, n.utf8Only)
	}
}

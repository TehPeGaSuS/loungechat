package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestRegister(t *testing.T) {
	n, _, q, feed, _ := multiRig(t)
	n.cfg.ID = n.u.netList()[0].cfg.ID
	n.downs = map[*Down]bool{}
	n.caps[regCap] = true
	n.serverCaps = []string{regCap + "=before-connect,email-required,min-password-length=8"}
	c := n.u.Attach("1.2.3.4")
	sent := func() string {
		t.Helper()
		select {
		case l := <-q:
			return l
		case <-time.After(2 * time.Second):
			return "nothing"
		}
	}
	reply := func() string {
		t.Helper()
		for {
			select {
			case e := <-c.C:
				if e.Type == "register" {
					return e.Register.Step + " " + e.Register.Account + " " + e.Register.Text
				}
			case <-time.After(2 * time.Second):
				return "nothing"
			}
		}
	}
	if r := n.info().Register; r == nil || !r.Email || r.Custom || r.Min != 8 || r.Pending != "" {
		t.Fatalf("%+v", r)
	}
	id := n.cfg.ID
	if err := n.u.Register(id, "", "a@b.c", "two words\r\n"); err != nil || sent() != "REGISTER * a@b.c :two words" {
		t.Errorf("register: %v", err)
	}
	feed(":s FAIL REGISTER ACCOUNT_EXISTS me :Already there")
	if got := reply(); got != "error me Already there" {
		t.Error(got)
	}
	if n.u.Verify(id, "x") == nil {
		t.Error("verified nothing")
	}
	n.u.Register(id, "", "a@b.c", "two words")
	sent()
	feed(":s REGISTER VERIFICATION_REQUIRED me :Check your mail")
	if got := reply(); got != "code me Check your mail" || n.info().Register.Pending != "me" {
		t.Error(got)
	}
	if err := n.u.Verify(id, " 123 "); err != nil || sent() != "VERIFY me :123" {
		t.Error("verify", err)
	}
	feed(":s FAIL VERIFY INVALID_CODE me :No")
	if got := reply(); got != "error me No" || n.info().Register.Pending != "me" {
		t.Error(got)
	}
	n.u.Verify(id, "124")
	sent()
	feed(":s VERIFY SUCCESS me :Welcome")
	if got := reply(); got != "done me Welcome" || n.info().Register != nil {
		t.Error(got)
	}
	nets, _ := n.u.m.store.Networks(t.Context(), n.cfg.UserID)
	if nets[0].SASLUser != "me" || nets[0].SASLPass != "two words" {
		t.Errorf("stored %q %q", nets[0].SASLUser, nets[0].SASLPass)
	}
	// an attached app
	feed(":s 901 me me!m@h :Logged out")
	d := &Down{u: n.u, n: n, registered: true, out: make(chan string, 100), closed: make(chan struct{}), caps: map[string]bool{regCap: true, "cap-notify": true}, offered: map[string]bool{regCap: true}, nick: "me"}
	n.mu.Lock()
	d.syncRegValue(n, "s")
	d.syncRegValue(n, "s")
	n.mu.Unlock()
	if len(d.out) != 1 || <-d.out != ":s CAP me NEW :"+regCap+"=email-required,min-password-length=8" {
		t.Error("value not told once")
	}
	d.handle(irc.MustParseMessage("REGISTER other a@b.c :pw"))
	if got := sent(); got != "REGISTER other a@b.c :pw" {
		t.Error(got)
	}
	feed(":s REGISTER SUCCESS other :Done")
	if got := <-d.out; strings.TrimSpace(got) != ":s REGISTER SUCCESS other Done" && strings.TrimSpace(got) != ":s REGISTER SUCCESS other :Done" {
		t.Error(got)
	}
	if n.cfg.SASLUser != "other" {
		t.Error("the app's account isn't kept")
	}
	// typed by hand: not ours
	n.mu.Lock()
	if n.regAnswer(irc.MustParseMessage(":s REGISTER SUCCESS x :Done")) {
		t.Error("took an answer nobody asked for")
	}
	n.mu.Unlock()
	for in, want := range map[string]string{"REGISTER me a@b.c :pw x": "REGISTER me ***", "VERIFY me :1": "VERIFY me ***", ":s REGISTER SUCCESS me :ok": ":s REGISTER SUCCESS me :ok"} {
		if got := redactRaw(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestErgoRegister(t *testing.T) {
	if os.Getenv("ERGO") == "" {
		t.Skip("ERGO not set")
	}
	conf := &config.Config{}
	conf.Upstream.AllowPrivate = true
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), conf)
	uid, _ := m.store.CreateUser(t.Context(), "tester", "x", false)
	usr, _ := m.store.UserByID(t.Context(), uid)
	u, _ := m.User(usr)
	nick := fmt.Sprintf("rg%d", time.Now().UnixNano()%1e8)
	if err := u.AddNetwork(&store.Network{Name: "E", Host: "127.0.0.1", Port: 16667, Nick: nick}, ""); err != nil {
		t.Fatal(err)
	}
	n := u.netList()[0]
	defer n.stop("x")
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 500; i++ {
			n.mu.Lock()
			done := ok()
			n.mu.Unlock()
			if done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	wait("can't register", func() bool { return n.regInfo() != nil })
	if err := u.Register(n.cfg.ID, "", "", "pencil"); err != nil {
		t.Fatal(err)
	}
	wait("not registered", func() bool { return n.cfg.SASLPass == "pencil" && n.saslOK })
	n.stop("x")
	n.start()
	wait("not logged in the next time", func() bool { return n.connected && n.saslOK && n.saslMech == "SCRAM-SHA-256" })
}

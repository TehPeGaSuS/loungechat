package core

import (
	"context"
	"path/filepath"
	"testing"

	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestHostAndAccountLines(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, err := m.store.CreateUser(ctx, "tester", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	n := u.net(cfg.ID)
	n.mu.Lock()
	n.nick = "me"
	// what a connection sets up (see connect)
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.getBuffer("*", "server")
	shared := n.getBuffer("#shared", "channel")
	other := n.getBuffer("#other", "channel")
	shared.Users[fold("alice")] = &chanUser{Nick: "alice"}
	n.mu.Unlock()

	for _, l := range []string{
		":alice!~a@old.host CHGHOST ~a new.cloak",
		":alice!~a@new.cloak ACCOUNT Alice",
		":alice!~a@new.cloak ACCOUNT *",
		":me!~m@h ACCOUNT Me", // ours, in no channel: server buffer
	} {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	texts := func(b *bufState) []string {
		msgs, err := m.store.History(ctx, b.ID, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range msgs {
			if x.Type == "chghost" || x.Type == "account" {
				out = append(out, x.Type+":"+x.Nick+":"+x.Text)
			}
		}
		return out
	}
	want := []string{"chghost:alice:~a@old.host ~a@new.cloak", "account:alice:Alice", "account:alice:"}
	if got := texts(shared); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("#shared = %q, want %q", got, want)
	}
	if got := texts(other); len(got) != 0 {
		t.Fatalf("#other = %q, want nothing", got)
	}
	if got := texts(n.buffers["*"]); len(got) != 1 || got[0] != "account:me:Me" {
		t.Fatalf("server buffer = %q", got)
	}
	if n.hosts[fold("alice")] != "~a@new.cloak" {
		t.Fatalf("alice's host = %q", n.hosts[fold("alice")])
	}
}

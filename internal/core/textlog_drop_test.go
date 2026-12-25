package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"loungechat/internal/store"
)

func TestDropTextLogs(t *testing.T) {
	m, mk, add := suspendSetup(t)
	dir := t.TempDir()
	cfg := *m.cfg.Now()
	cfg.Logs.Text, cfg.Logs.Dir = true, dir
	if _, _, err := m.Reload(&cfg); err != nil {
		t.Fatal(err)
	}
	put := func(parts ...string) string {
		p := filepath.Join(append([]string{dir}, parts...)...)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	has := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	want := func(p string, there bool) {
		t.Helper()
		if has(p) != there {
			t.Errorf("%s exists: %v, want %v", p, !there, there)
		}
	}
	port, joined, _ := fakeIRC(t)
	alice, bob, bob2, dan := mk("alice", false), mk("bobby", false), mk("bob", false), mk("dan", false)
	oldName(t, m.cfg.Now().Database.DSN, bob, "Bob")
	m.loaded(bob).User.Username = "Bob"
	for _, id := range []int64{alice, bob, dan} {
		if err := add(id, "127.0.0.1", port); err != nil { // "Net"
			t.Fatal(err)
		}
		recv(t, "connection", joined)
	}
	netID := func(id int64) int64 { return m.loaded(id).netList()[0].cfg.ID }

	// one network: its files, not the others', and the lines written while
	// it disconnects don't bring the directory back
	today := time.Now().Format("2006-01-02") + ".log"
	a1, a2 := put("alice", "net", "#x", today), put("alice", "net", "#x", "2020-01-01.log")
	other, longer := put("alice", "other", "#x", today), put("alice", "net2", "#x", today)
	dans := put("dan", "net", "#x", today)
	if err := m.loaded(alice).RemoveNetwork(netID(alice)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	want(a1, false)
	want(a2, false)
	want(filepath.Join(dir, "alice", "net"), false)
	want(other, true)
	want(longer, true)
	want(dans, true)

	// a second network with the same name keeps them
	add(dan, "127.0.0.1", port)
	recv(t, "connection", joined)
	if err := m.loaded(dan).RemoveNetwork(netID(dan)); err != nil {
		t.Fatal(err)
	}
	want(dans, true)
	// removed by an admin while suspended
	if err := m.Suspend(dan, ""); err != nil {
		t.Fatal(err)
	}
	want(dans, true)
	nets, _ := m.store.Networks(context.Background(), dan)
	if err := m.AdminRemoveNetwork(dan, nets[0].ID, false); err != nil {
		t.Fatal(err)
	}
	want(dans, false)

	// the account: everything of ours, nothing else, no following links
	outside := filepath.Join(t.TempDir(), "keep.log")
	os.WriteFile(outside, nil, 0o600)
	foreign := put("alice", "notes.txt")
	os.Symlink(filepath.Dir(outside), filepath.Join(dir, "alice", "link"))
	if err := m.DeleteUser(alice); err != nil {
		t.Fatal(err)
	}
	want(other, false)
	want(longer, false)
	want(foreign, true)
	want(outside, true)

	// "Bob" and "bob" share a directory: the last one takes it
	bobs := put("bob", "net", "#x", today)
	if err := m.loaded(bob).RemoveNetwork(netID(bob)); err != nil {
		t.Fatal(err)
	}
	want(bobs, true)
	if err := m.DeleteUser(bob); err != nil {
		t.Fatal(err)
	}
	want(bobs, true)
	if err := m.store.DeleteUser(context.Background(), bob2); err != nil { // deluser
		t.Fatal(err)
	}
	m.syncUsers(context.Background())
	want(filepath.Join(dir, "bob"), false)
	want(dir, true)

	// logging turned off since: old files go too
	erin := mk("erin", false)
	old := put("erin", "net", "#x", "2020-01-01.log")
	off := *m.cfg.Now()
	off.Logs.Text = false
	if _, _, err := m.Reload(&off); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteUser(erin); err != nil {
		t.Fatal(err)
	}
	want(old, false)

	// names can't lead out of the directory
	put("someone", "net", "#x", today)
	for _, n := range []string{"..", ".", "../someone", ""} {
		f, err := UserTextLogs(dir, 99, n, "", []store.User{})
		if err != nil || len(f) != 0 {
			t.Errorf("%q: %v %v", n, f, err)
		}
	}
}

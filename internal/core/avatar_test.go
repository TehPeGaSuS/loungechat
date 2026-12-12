package core

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestIRCCloudAvatar(t *testing.T) {
	for ident, want := range map[string]string{
		"uid12345": "https://static.irccloud-cdn.com/avatar-redirect/12345",
		"sid42":    "https://static.irccloud-cdn.com/avatar-redirect/42",
		"~uid7":    "https://static.irccloud-cdn.com/avatar-redirect/7",
		"uid":      "",
		"uid12a":   "",
		"xuid1":    "",
		"pegasus":  "",
	} {
		if got := irccloudAvatar(ident); got != want {
			t.Errorf("%q: got %q, want %q", ident, got, want)
		}
	}
}

func TestLoungeAvatar(t *testing.T) {
	for in, want := range map[string]string{"lc7": "/avatar-redirect/7", "~lc42": "/avatar-redirect/42", "lcx": "", "alc7": "", "uid5": ""} {
		if got := loungeAvatar(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestLoungeIdentOnlyForOwnLiveUser(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	mk := func(name, nick string) *NetConn {
		uid, _ := m.store.CreateUser(ctx, name, "x", false)
		cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: nick}
		m.store.CreateNetwork(ctx, cfg)
		usr, _ := m.store.UserByID(ctx, uid)
		u, _ := m.User(usr)
		return u.net(cfg.ID)
	}
	alice, bob := mk("alice", "Alice"), mk("bob", "Bob")
	aliceID := fmt.Sprint(alice.u.User.ID)
	alice.mu.Lock()
	alice.nick = "Alice"
	alice.setLive(true)
	alice.mu.Unlock()

	bob.mu.Lock()
	defer bob.mu.Unlock()
	if !bob.ownLoungeUser("alice", "lc"+aliceID) {
		t.Fatal("alice (live, same server) not recognised")
	}
	if bob.ownLoungeUser("mallory", "lc"+aliceID) {
		t.Fatal("someone else with alice's lc<id> ident was believed")
	}
	if bob.ownLoungeUser("alice", "lc999") {
		t.Fatal("wrong id believed")
	}
	if id, ok := m.LiveUser("wss://irc.example.org/ws", "ALICE"); !ok || fmt.Sprint(id) != aliceID {
		t.Fatal("LiveUser by ws URL / case")
	}
	alice.mu.Lock()
	alice.setLive(false)
	alice.mu.Unlock()
	if bob.ownLoungeUser("alice", "lc"+aliceID) {
		t.Fatal("still believed after alice disconnected")
	}
}

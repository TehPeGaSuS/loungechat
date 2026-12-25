package core

import (
	"context"
	"path/filepath"
	"testing"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestMaxNetworks(t *testing.T) {
	cfg := &config.Config{}
	cfg.Private.Enabled = true
	cfg.Upstream.AllowPrivate = true
	cfg.Networks.MaxPerUser = 1
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), cfg)
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "alice", "x", false)
	usr, _ := m.store.UserByID(ctx, uid)
	if usr.MaxNetworks != -1 {
		t.Fatalf("new user: max_networks %d, want -1", usr.MaxNetworks)
	}
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, n := range u.netList() {
			n.stop("")
		}
	})
	add := func(name string) error {
		return u.AddNetwork(&store.Network{Name: name, Host: "127.0.0.1", Port: 1, Nick: "alice", Enabled: false}, "")
	}
	if err := add("A"); err != nil {
		t.Fatal(err)
	}
	if add("B") == nil {
		t.Fatal("second network allowed with max_per_user = 1")
	}

	// the admin raises it for this user only
	if err := m.SetMaxNetworks(uid, 2); err != nil {
		t.Fatal(err)
	}
	if err := add("B"); err != nil {
		t.Fatalf("after raising to 2: %v", err)
	}
	if add("C") == nil {
		t.Fatal("third network allowed with 2")
	}

	// lowering it keeps what they have
	if err := m.SetMaxNetworks(uid, -1); err != nil {
		t.Fatal(err)
	}
	if len(u.netList()) != 2 {
		t.Fatal("lowering the limit removed networks")
	}
	if add("C") == nil {
		t.Fatal("over the server default and still allowed to add")
	}

	// 0 = no limit, and it's stored
	if err := m.SetMaxNetworks(uid, 0); err != nil {
		t.Fatal(err)
	}
	if err := add("C"); err != nil {
		t.Fatalf("no limit: %v", err)
	}
	if usr, _ := m.store.UserByID(ctx, uid); usr.MaxNetworks != 0 {
		t.Errorf("stored %d, want 0", usr.MaxNetworks)
	}
	if m.SetMaxNetworks(uid, -2) == nil || m.SetMaxNetworks(uid, 1001) == nil {
		t.Error("out-of-range limit accepted")
	}

	// server default 0 = no limit
	m.SetMaxNetworks(uid, -1)
	next := *cfg.Now()
	next.Networks.MaxPerUser = 0
	if _, _, err := m.Reload(&next); err != nil {
		t.Fatal(err)
	}
	if err := add("D"); err != nil {
		t.Fatalf("server default 0: %v", err)
	}
}

package core

import (
	"context"
	"path/filepath"
	"testing"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestMarkAllRead(t *testing.T) {
	ctx := context.Background()
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	uid, err := m.store.CreateUser(ctx, "alice", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	u := &UserState{m: m, networks: map[int64]*NetConn{}}
	var bufs []*store.Buffer // two networks with two channels each
	var nets []int64
	for _, name := range []string{"one", "two"} {
		cfg := &store.Network{UserID: uid, Name: name, Host: "h", Port: 1}
		if err := m.store.CreateNetwork(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		var own []*store.Buffer
		for _, ch := range []string{"#a", "#b"} {
			b := &store.Buffer{NetworkID: cfg.ID, Name: ch, Kind: "channel"}
			if err := m.store.CreateBuffer(ctx, b, ch); err != nil {
				t.Fatal(err)
			}
			for i := range 3 {
				m.store.AddMessage(ctx, &store.Message{BufferID: b.ID, Time: int64(1000 + i), Type: "message", Nick: "x", Text: "hi", Highlight: i == 1})
			}
			own = append(own, b)
		}
		bufs, nets = append(bufs, own...), append(nets, cfg.ID)
		u.networks[cfg.ID] = newNetConn(u, cfg, own)
	}
	check := func(when string, want ...int) {
		t.Helper()
		for i, b := range bufs {
			_, live := u.findBuffer(b.ID)
			if got, _, _ := m.store.Unread(ctx, b.ID, live.LastRead); got != want[i] {
				t.Errorf("%s: buffer %d has %d unread, want %d", when, i, got, want[i])
			}
		}
	}
	check("before", 3, 3, 3, 3)
	u.MarkAllRead(nets[0])
	check("one network", 0, 0, 3, 3)
	m.store.AddMessage(ctx, &store.Message{BufferID: bufs[0].ID, Time: 2000, Type: "message", Nick: "x", Text: "new"})
	check("a new line", 1, 0, 3, 3)
	u.MarkAllRead(0)
	check("all", 0, 0, 0, 0)
}

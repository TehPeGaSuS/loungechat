package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestPushSubOwnership(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateUser(ctx, "alice", "x", false)
	b, _ := s.CreateUser(ctx, "bob", "x", false)
	sub := PushSub{UserID: a, Endpoint: "https://push.example/1", P256dh: "k", Auth: "a"}
	if err := s.AddPushSub(ctx, sub); err != nil {
		t.Fatal(err)
	}
	sub.P256dh = "k2" // refresh by the owner is fine
	if err := s.AddPushSub(ctx, sub); err != nil {
		t.Fatal(err)
	}
	sub.UserID = b
	if err := s.AddPushSub(ctx, sub); err != ErrPushTaken {
		t.Fatalf("takeover: got %v", err)
	}
	if subs, _ := s.PushSubs(ctx, a); len(subs) != 1 || subs[0].P256dh != "k2" {
		t.Fatalf("alice's sub changed: %+v", subs)
	}
	for i := 0; i < 11; i++ {
		err = s.AddPushSub(ctx, PushSub{UserID: b, Endpoint: fmt.Sprintf("https://push.example/b%d", i), P256dh: "k", Auth: "a"})
	}
	if err != ErrPushLimit {
		t.Fatalf("11th device: got %v", err)
	}
}

// The number on the app's icon is the sum of what the channel list shows.
func TestUnreadHighlights(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	var bufs []*Buffer
	mk := func(user string, names ...string) int64 {
		id, _ := s.CreateUser(ctx, user, "x", false)
		n := &Network{UserID: id, Name: "net", Host: "h", Port: 6697, Nick: user}
		if err := s.CreateNetwork(ctx, n); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			b := &Buffer{NetworkID: n.ID, Name: name, Kind: "channel"}
			if err := s.CreateBuffer(ctx, b, name); err != nil {
				t.Fatal(err)
			}
			bufs = append(bufs, b)
		}
		return id
	}
	alice := mk("alice", "#read", "#new", "#muted")
	mk("bob", "#other")
	for _, b := range bufs {
		var ids []int64
		// the 4th was backfilled: a higher id, but older than the 2nd
		for _, m := range []Message{{Time: 10, Highlight: true}, {Time: 20, Highlight: true}, {Time: 30, Highlight: true}, {Time: 15, Highlight: true},
			{Time: 40}, {Time: 50, Highlight: true, Self: true}, {Time: 60, Highlight: true, Ignored: "x!*@*"}, {Time: 70, Highlight: true, Type: "join"}} {
			m.BufferID, m.Nick, m.Text = b.ID, "x", "hi"
			if m.Type == "" {
				m.Type = "message"
			}
			if err := s.AddMessage(ctx, &m); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, m.ID)
		}
		if b.Name == "#read" {
			if err := s.SetLastRead(ctx, b.ID, ids[1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.SetMuted(ctx, bufs[2].ID, true); err != nil {
		t.Fatal(err)
	}
	n, waiting, err := s.UnreadHighlights(ctx, alice)
	if err != nil || n != 1+4 {
		t.Fatalf("got %d, %v; want 5", n, err)
	}
	if want := []int64{bufs[0].ID, bufs[1].ID, bufs[2].ID}; !slices.Equal(waiting, want) {
		t.Fatalf("waiting in %v, want %v", waiting, want)
	}
	list, _ := s.Buffers(ctx, bufs[0].NetworkID)
	sum := 0
	for _, b := range list {
		if _, hl, _ := s.Unread(ctx, b.ID, b.LastRead); !b.Muted {
			sum += hl
		}
	}
	if sum != n {
		t.Fatalf("channel list says %d, icon %d", sum, n)
	}
	// all read: an empty list, not nil (which means "unknown" in a push)
	for _, b := range bufs[:3] {
		var last int64
		if err := s.queryRow(ctx, `SELECT id FROM messages WHERE buffer_id = ? ORDER BY time DESC LIMIT 1`, b.ID).Scan(&last); err != nil {
			t.Fatal(err)
		}
		if err := s.SetLastRead(ctx, b.ID, last); err != nil {
			t.Fatal(err)
		}
	}
	if n, waiting, err := s.UnreadHighlights(ctx, alice); err != nil || n != 0 || waiting == nil || len(waiting) != 0 {
		t.Fatalf("all read: %d, %v, %v", n, waiting, err)
	}
}

// Signing out, or ending a login from another device, stops its push.
func TestPushSubSession(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateUser(ctx, "alice", "x", false)
	b, _ := s.CreateUser(ctx, "bob", "x", false)
	for tok, u := range map[string]int64{"phone": a, "laptop": a, "tablet": a, "new": a, "bob": b} {
		if err := s.CreateSession(ctx, tok, u, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	left := func(want ...string) {
		t.Helper()
		subs, err := s.PushSubs(ctx, a)
		got := map[string]bool{}
		for _, p := range subs {
			got[p.Endpoint] = true
		}
		ok := err == nil && len(got) == len(want)
		for _, w := range want {
			ok = ok && got[w]
		}
		if !ok {
			t.Fatalf("got %v %v, want %v", got, err, want)
		}
	}
	for _, p := range []PushSub{{Endpoint: "phone", Session: "phone"}, {Endpoint: "laptop", Session: "laptop"}, {Endpoint: "tablet", Session: "tablet"}, {Endpoint: "old"}} {
		p.UserID, p.P256dh, p.Auth = a, "k", "a"
		if err := s.AddPushSub(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	s.DeleteSession(ctx, "phone")
	left("laptop", "tablet", "old")
	// one from before logins were noted: tied when the app is opened, only by its owner, and never added
	s.KeepPushSub(ctx, b, "old", "bob")
	s.KeepPushSub(ctx, a, "gone", "new")
	s.DeleteSession(ctx, "bob")
	left("laptop", "tablet", "old")
	s.KeepPushSub(ctx, a, "old", "new")
	// signed in again on the laptop: the subscription moves to the new login
	if err := s.AddPushSub(ctx, PushSub{UserID: a, Endpoint: "laptop", P256dh: "k", Auth: "a", Session: "new"}); err != nil {
		t.Fatal(err)
	}
	s.DeleteSession(ctx, "laptop")
	left("laptop", "tablet", "old")
	s.DeleteOtherSessions(ctx, a, "tablet")
	left("tablet")
}

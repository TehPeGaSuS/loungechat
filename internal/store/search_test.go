package store

import (
	"context"
	"testing"
	"time"
)

func TestSearchHighlightsAfter(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	alice, _ := s.CreateUser(ctx, "alice", "x", false)
	bob, _ := s.CreateUser(ctx, "bob", "x", false)
	mk := func(uid int64, name string) *Buffer {
		n := &Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697}
		if err := s.CreateNetwork(ctx, n); err != nil {
			t.Fatal(err)
		}
		b := &Buffer{NetworkID: n.ID, Name: name, Kind: "channel"}
		if err := s.CreateBuffer(ctx, b, name); err != nil {
			t.Fatal(err)
		}
		return b
	}
	ab, bb := mk(alice, "#a"), mk(bob, "#b")
	now := time.Now().UnixMilli()
	add := func(b *Buffer, i int, nick, text string, hl bool) int64 {
		m := &Message{BufferID: b.ID, Time: now + int64(i), Type: "message", Nick: nick, Text: text, Highlight: hl}
		if err := s.AddMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	add(ab, 1, "carol", "Hello World", false)
	mid := add(ab, 2, "dave", "100% sure, alice", true)
	add(ab, 3, "carol", "underXscore", false)
	add(bb, 4, "eve", "hello from bob's side", true)

	hits, err := s.Search(ctx, SearchQuery{UserID: alice, Text: "hello", Limit: 10})
	if err != nil || len(hits) != 1 || hits[0].Nick != "carol" {
		t.Fatalf("case-insensitive, own messages only: %v %+v", err, hits)
	}
	if hits, _ := s.Search(ctx, SearchQuery{UserID: alice, Text: "100%", Limit: 10}); len(hits) != 1 {
		t.Fatalf("%% is literal: %+v", hits)
	}
	if hits, _ := s.Search(ctx, SearchQuery{UserID: alice, Text: "r_s", Limit: 10}); len(hits) != 0 {
		t.Fatalf("_ is literal: %+v", hits)
	}
	if hits, _ := s.Search(ctx, SearchQuery{UserID: alice, From: "CAROL", Limit: 10}); len(hits) != 2 {
		t.Fatalf("from: %+v", hits)
	}
	hl, err := s.Highlights(ctx, alice, 0, 10)
	if err != nil || len(hl) != 1 || hl[0].ID != mid {
		t.Fatalf("highlights: %v %+v", err, hl)
	}
	after, err := s.After(ctx, ab.ID, mid, 10)
	if err != nil || len(after) != 2 || after[0].ID != mid {
		t.Fatalf("after: %v %+v", err, after)
	}
}

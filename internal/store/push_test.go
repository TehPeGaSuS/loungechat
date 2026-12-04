package store

import (
	"context"
	"fmt"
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

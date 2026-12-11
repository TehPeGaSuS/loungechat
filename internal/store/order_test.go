package store

import (
	"context"
	"testing"
)

func TestNetworkOrder(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	alice, _ := s.CreateUser(ctx, "alice", "x", false)
	bob, _ := s.CreateUser(ctx, "bob", "x", false)
	var ids []int64
	for _, name := range []string{"A", "B", "C"} {
		n := &Network{UserID: alice, Name: name, Host: "irc.example.org", Port: 6697}
		if err := s.CreateNetwork(ctx, n); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	other := &Network{UserID: bob, Name: "X", Host: "irc.example.org", Port: 6697}
	s.CreateNetwork(ctx, other)
	names := func() string {
		nets, err := s.Networks(ctx, alice)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, n := range nets {
			out += n.Name
		}
		return out
	}
	if got := names(); got != "ABC" {
		t.Fatalf("new networks: %q, want ABC", got)
	}
	if err := s.SetNetworkOrder(ctx, alice, []int64{ids[2], ids[0], ids[1]}); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "CAB" {
		t.Fatalf("after reorder: %q, want CAB", got)
	}
	d := &Network{UserID: alice, Name: "D", Host: "irc.example.org", Port: 6697}
	s.CreateNetwork(ctx, d)
	if got := names(); got != "CABD" {
		t.Fatalf("added after reorder: %q, want CABD", got)
	}
	// someone else's network id is not touched
	s.SetNetworkOrder(ctx, alice, []int64{other.ID})
	if nets, _ := s.Networks(ctx, bob); nets[0].Position != 1 {
		t.Fatalf("bob's network position = %d, want 1 (unchanged)", nets[0].Position)
	}
}

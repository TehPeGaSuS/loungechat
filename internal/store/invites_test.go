package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestInvites(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(token string, d time.Duration) int64 {
		id, err := s.CreateInvite(ctx, token, "PTirc / "+token, time.Now().Add(d))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mk("good", time.Hour)
	mk("old", -time.Hour)
	s.RevokeInvite(ctx, mk("revoked", time.Hour))
	for _, tok := range []string{"", "nope", "old", "revoked"} {
		if _, err := s.InviteByToken(ctx, tok); !errors.Is(err, ErrInvite) {
			t.Errorf("%q: %v", tok, err)
		}
		if _, err := s.RedeemInvite(ctx, tok, "x", "h"); !errors.Is(err, ErrInvite) {
			t.Errorf("redeem %q: %v", tok, err)
		}
	}
	if _, err := s.CreateUser(ctx, "taken", "h", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RedeemInvite(ctx, "good", "Taken", "h"); !errors.Is(err, ErrUserExists) {
		t.Errorf("taken name: %v", err)
	}
	// a taken name doesn't use the link up; many tries at once make one account
	var wg sync.WaitGroup
	var mu sync.Mutex
	var made []int64
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := s.RedeemInvite(ctx, "good", fmt.Sprintf("New%d", i), "h")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				made = append(made, id)
			} else if !errors.Is(err, ErrInvite) {
				t.Errorf("redeem: %v", err)
			}
		}()
	}
	wg.Wait()
	if us, _ := s.Users(ctx); len(made) != 1 || len(us) != 2 {
		t.Fatalf("%d accounts made, %d users", len(made), len(us))
	}
	u, err := s.UserByID(ctx, made[0])
	if err != nil || u.Note != "PTirc / good" || u.Admin || u.Username[:3] != "new" {
		t.Errorf("%+v %v", u, err)
	}
	// two links, the same name at once
	mk("a", time.Hour)
	mk("b", time.Hour)
	errs := make(chan error, 2)
	for _, tok := range []string{"a", "b"} {
		go func() { _, err := s.RedeemInvite(ctx, tok, "same", "h"); errs <- err }()
	}
	if a, b := <-errs, <-errs; (a == nil) == (b == nil) || !(errors.Is(a, ErrUserExists) || errors.Is(b, ErrUserExists)) {
		t.Errorf("same name twice: %v, %v", a, b)
	}
	if in, _ := s.OpenInvites(ctx); len(in) != 1 {
		t.Errorf("open: %+v", in)
	}
	if err := s.DeleteUser(ctx, made[0]); err != nil { // and the used invite with it
		t.Error(err)
	}
	if err := s.PruneInvites(ctx, time.Now()); err != nil {
		t.Error(err)
	}
}

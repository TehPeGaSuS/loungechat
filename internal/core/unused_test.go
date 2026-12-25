package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestRemoveUnused(t *testing.T) {
	const day = 24 * time.Hour
	m, mk, add := suspendSetup(t)
	port, joined, _ := fakeIRC(t)
	ctx := context.Background()
	admin, never, used, here, app, susp := mk("root", true), mk("never", false), mk("used", false), mk("here", false), mk("app", false), mk("susp", false)
	us := m.loaded(used)
	us.Detach(us.Attach(""))
	c := m.loaded(here).Attach("")
	if err := add(app, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	if _, got := ircApp(t, m, "app", "password1"); !m.loaded(app).attached() {
		t.Fatalf("the IRC app isn't attached: %s", got)
	}
	if err := m.Suspend(susp, ""); err != nil {
		t.Fatal(err)
	}
	if u, _ := m.store.UserByID(ctx, never); u.LastUsed != 0 {
		t.Errorf("never: last used %d", u.LastUsed)
	}
	for _, id := range []int64{used, here, app} {
		if u, _ := m.store.UserByID(ctx, id); time.Since(time.UnixMilli(u.LastUsed)) > time.Minute {
			t.Errorf("%s: last used %d", u.Username, u.LastUsed)
		}
	}
	// the server's clock, an hour at a time as in RunRetention, but in days
	now := time.Now()
	pass := func(days int, step time.Duration) {
		for range days {
			now = now.Add(step)
			m.removeUnused(ctx, now)
		}
	}
	left := func(what string, want ...int64) {
		t.Helper()
		us, err := m.store.Users(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64]bool{}
		for _, u := range us {
			got[u.ID] = true
		}
		for _, id := range want {
			if !got[id] {
				t.Errorf("%s: user %d is gone", what, id)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d users left, want %d", what, len(got), len(want))
		}
	}
	all := []int64{admin, never, used, here, app, susp}
	m.removeUnused(ctx, now)
	pass(200, day)
	left("both off", all...)

	m.cfg.Private.RemoveNeverUsed = config.Duration{Duration: 7 * day}
	m.cfg.Private.RemoveInactive = config.Duration{Duration: 90 * day}
	now = time.Now()
	if err := m.store.RunningAt(ctx, now, day); err != nil { // the clock back again
		t.Fatal(err)
	}
	now = now.Add(300 * day)
	m.removeUnused(ctx, now)
	left("server off for 300 days", all...)
	pass(6, day)
	left("6 days", all...)
	pass(2, day)
	left("8 days", admin, used, here, app, susp)
	if m.loaded(never) != nil {
		t.Error("removed user still loaded")
	}
	// attached ones only count as here at the real time, so check them by hand
	for _, id := range []int64{here, app} {
		if done, err := m.deleteUser(id, func(u *store.User) bool { return !m.loaded(id).attached() }); done || err != nil {
			t.Errorf("attached user %d: %v %v", id, done, err)
		}
	}
	m.cfg.Private.Enabled = false
	pass(100, day)
	m.cfg.Private.Enabled = true
	m.removeUnused(ctx, now)
	left("accounts were off", admin, used, here, app, susp)
	pass(91, day)
	left("99 days", admin, here, app, susp)

	// back from a suspension: the count starts again
	m.loaded(here).Detach(c)
	if err := m.Unsuspend(susp); err != nil {
		t.Fatal(err)
	}
	u, err := m.store.UserByID(ctx, susp)
	if err != nil || time.Since(time.UnixMilli(u.IdleSince())) > time.Minute {
		t.Errorf("unsuspended: %+v %v", u, err)
	}
	if _, err := m.store.UserByID(ctx, used); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("used: %v", err)
	}
}

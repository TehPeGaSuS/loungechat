package core

import (
	"context"
	"log"
	"strings"
	"time"

	"loungechat/internal/store"
)

// Removing accounts nobody uses: [private] remove_never_used and
// remove_inactive. Used means a browser or an IRC app was attached, not that
// LoungeChat kept the networks connected.

// markUsed notes that the user is here (or was, until now).
func (u *UserState) markUsed() {
	if u.gone.Load() {
		return
	}
	if err := u.m.store.MarkUsed(context.Background(), u.User.ID); err != nil {
		log.Printf("last use of user %d: %v", u.User.ID, err)
	}
}

// attached: a browser or a logged-in IRC app is here now.
func (u *UserState) attached() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.clients)+len(u.downs) > 0
}

// unusedFor says why an account is to be removed, "" when it isn't. Admins
// and suspended accounts never are (a deleted suspended one could be
// registered again), nor is the request bot, which nobody logs in to.
func (m *Manager) unusedFor(u *store.User, now time.Time) string {
	c := m.cfg.Now().Private
	if u.Admin || u.SuspendedAt > 0 || strings.EqualFold(u.Username, m.cfg.Now().Requests.Account) {
		return ""
	}
	idle := now.Sub(time.UnixMilli(u.IdleSince()))
	if d := c.RemoveNeverUsed.Duration; d > 0 && u.LastUsed == 0 && idle > d {
		return "never logged in within " + shortDuration(d)
	}
	if d := c.RemoveInactive.Duration; d > 0 && idle > d {
		return "not used for " + shortDuration(d)
	}
	return ""
}

// removeUnused runs at start and then every hour.
func (m *Manager) removeUnused(ctx context.Context, now time.Time) {
	if !m.cfg.Now().Private.Enabled { // nobody can log in: no time passes
		return
	}
	m.mu.Lock()
	var loaded []*UserState
	for _, us := range m.users {
		loaded = append(loaded, us)
	}
	m.mu.Unlock()
	for _, us := range loaded {
		// the bot is in use too; if it stops being the bot, time starts then
		if us.attached() || strings.EqualFold(us.user().Username, m.cfg.Now().Requests.Account) {
			us.markUsed()
			us.noteAddrs()
		}
	}
	if err := m.store.RunningAt(ctx, now, 24*time.Hour); err != nil {
		if ctx.Err() == nil {
			log.Printf("unused accounts: %v", err)
		}
		return
	}
	users, err := m.store.Users(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("unused accounts: %v", err)
		}
		return
	}
	for i := range users {
		if ctx.Err() != nil {
			return
		}
		why := m.unusedFor(&users[i], now)
		if why == "" {
			continue
		}
		// asked again right before: they may have come back meanwhile
		done, err := m.deleteUser(users[i].ID, func(u *store.User) bool {
			us := m.loaded(u.ID)
			return m.unusedFor(u, now) != "" && (us == nil || !us.attached())
		})
		if err != nil {
			log.Printf("unused accounts: %s: %v", users[i].Username, err)
		} else if done {
			log.Printf("unused accounts: removed %s (%s)", users[i].Username, why)
		}
	}
}

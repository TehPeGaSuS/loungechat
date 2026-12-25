package core

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// Suspending an account, removing one from the running server, and
// removing (and blocking) one of a user's networks: admin only, callers
// have checked that.

// ErrSuspended is returned when a suspended user's account is needed.
var ErrSuspended = errors.New(i18n.T("This account is suspended."))

// Suspend disconnects a user everywhere and keeps them out until
// Unsuspend. Nothing of theirs is deleted.
func (m *Manager) Suspend(userID int64, reason string) error {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	ctx := context.Background()
	usr, err := m.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if usr.SuspendedAt > 0 {
		return nil
	}
	if usr.Admin {
		if n, err := m.store.CountAdmins(ctx); err != nil || n <= 1 {
			return errors.New(i18n.T("can't suspend the last admin"))
		}
	}
	if r := []rune(strings.TrimSpace(ircSafe(reason))); len(r) > 300 {
		reason = string(r[:300])
	} else {
		reason = string(r)
	}
	// the database first: load refuses them from here on
	if err := m.store.SetSuspended(ctx, userID, time.Now().UnixMilli(), reason); err != nil {
		return err
	}
	m.unload(userID, "This account is suspended")
	return nil
}

// Unsuspend lets a user back in and reconnects the networks that were on.
func (m *Manager) Unsuspend(userID int64) error {
	ctx := context.Background()
	if err := m.store.SetSuspended(ctx, userID, 0, ""); err != nil {
		return err
	}
	usr, err := m.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if m.cfg.Now().Private.Enabled {
		_, err = m.load(*usr)
	}
	return err
}

// unload takes a user off the running server: networks, browsers and IRC
// apps. why is only shown to their own IRC apps, not on the networks.
func (m *Manager) unload(userID int64, why string) {
	m.mu.Lock()
	us := m.users[userID]
	delete(m.users, userID)
	m.mu.Unlock()
	if us == nil {
		return
	}
	us.gone.Store(true) // nothing starts or attaches any more
	us.mu.Lock()
	for c := range us.clients {
		c.close()
	}
	var downs []*Down
	for d := range us.downs {
		downs = append(downs, d)
	}
	us.mu.Unlock()
	for _, d := range downs {
		d.sendRaw("ERROR :" + why)
		d.close()
	}
	var wg sync.WaitGroup
	for _, n := range us.netList() {
		wg.Add(1)
		go func() { defer wg.Done(); n.stop(us.quitReason("Leaving")) }()
	}
	wg.Wait()
}

// addDown notes a logged-in IRC app, so unload can close it. False when
// the account went away meanwhile.
func (u *UserState) addDown(d *Down) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.gone.Load() {
		return false
	}
	if u.downs == nil {
		u.downs = map[*Down]bool{}
	}
	u.downs[d] = true
	return true
}

func (u *UserState) dropDown(d *Down) {
	u.mu.Lock()
	delete(u.downs, d)
	u.mu.Unlock()
	u.markUsed()
}

// WatchUsers takes users off the server that were deleted from outside,
// with `loungechat deluser`.
func (m *Manager) WatchUsers(ctx context.Context, every time.Duration) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		m.syncUsers(ctx)
	}
}

func (m *Manager) syncUsers(ctx context.Context) {
	m.mu.Lock()
	var loaded []int64 // before the query, or a user created meanwhile looks deleted
	for id := range m.users {
		loaded = append(loaded, id)
	}
	m.mu.Unlock()
	if len(loaded) == 0 {
		return
	}
	active, err := m.store.ActiveUserIDs(ctx)
	if err != nil {
		return
	}
	for _, id := range loaded {
		if !active[id] {
			us := m.loaded(id)
			log.Printf("user %d is no longer in the database: disconnecting them", id)
			m.unload(id, "This account was removed")
			m.dropExports(id, 0)
			// deluser deleted the logs, but not what we wrote since
			if _, err := m.store.UserByID(ctx, id); us != nil && errors.Is(err, store.ErrNotFound) {
				m.dropTextLogs(id, us.user().Username, "")
			}
		}
	}
}

// ---- one network of a user ----

// blockHost is what a block matches: the server's name.
func blockHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(serverHost(host))), ".")
}

// checkBlocked refuses a network an admin removed from this user for good.
func (u *UserState) checkBlocked(cfg *store.Network) error {
	blocks, err := u.m.store.NetworkBlocks(context.Background(), u.User.ID)
	if err != nil {
		return err
	}
	for _, b := range blocks {
		if b.Host == blockHost(cfg.Host) || u.m.cfg.Now().Networks.Lock && strings.EqualFold(b.Name, cfg.Name) {
			return errors.New(i18n.T("An admin doesn't allow this network on your account."))
		}
	}
	return nil
}

// AdminRemoveNetwork removes a user's network with its history; with block
// they can't add it again until UnblockNetwork.
func (m *Manager) AdminRemoveNetwork(userID, networkID int64, block bool) error {
	ctx := context.Background()
	nets, err := m.store.Networks(ctx, userID)
	if err != nil {
		return err
	}
	var cfg *store.Network
	for _, n := range nets {
		if n.ID == networkID {
			cfg = n
		}
	}
	if cfg == nil {
		return errors.New(i18n.T("no such network"))
	}
	us := m.loaded(userID)
	if us != nil { // not while they're adding one
		us.addMu.Lock()
		defer us.addMu.Unlock()
	}
	if block {
		if err := m.store.AddNetworkBlock(ctx, userID, cfg.Name, blockHost(cfg.Host)); err != nil {
			return err
		}
	}
	if us != nil {
		return us.RemoveNetwork(networkID)
	}
	usr, err := m.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if err := m.store.DeleteNetwork(ctx, userID, networkID); err != nil {
		return err
	}
	m.dropExports(userID, networkID)
	m.dropTextLogs(userID, usr.Username, cfg.Name)
	return nil
}

func (m *Manager) UnblockNetwork(userID, blockID int64) error {
	return m.store.DeleteNetworkBlock(context.Background(), userID, blockID)
}

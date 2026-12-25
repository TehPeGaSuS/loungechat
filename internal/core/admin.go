package core

import (
	"context"
	"errors"
	"fmt"
	"loungechat/internal/i18n"
	"net/netip"
	"regexp"
	"sort"
	"time"

	"loungechat/internal/store"
)

// Admin operations (web "Users" pane and CLI). Callers must have checked
// that the acting user is an admin; core re-checks nothing about that.

type AdminNetwork struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Connected bool   `json:"connected"`
	BindIP    string `json:"bindIp"`
	Effective string `json:"effective"` // what the next connection will use
}

type AdminUser struct {
	ID       int64                `json:"id"`
	Username string               `json:"username"`
	Admin    bool                 `json:"admin"`
	BindIP   string               `json:"bindIp"`
	PoolAddr string               `json:"poolAddr"` // slot(s) from [upstream] user_ip
	Online   int                  `json:"online"`   // attached browser tabs
	Avatar   string               `json:"avatar"`   // profile picture URL, "" if none
	Locked   bool                 `json:"avatarLocked"`
	MaxNets  int                  `json:"maxNetworks"` // -1 = server default, 0 = no limit
	SuspAt   int64                `json:"suspendedAt"` // unix ms, 0 = not suspended
	SuspWhy  string               `json:"suspendReason"`
	LastUsed int64                `json:"lastUsed"` // unix ms, 0 = never, -1 = not known
	Note     string               `json:"note"`
	Shared   []store.SharedAddr   `json:"shared"`  // accounts used from the same address
	Blocked  []store.NetworkBlock `json:"blocked"` // networks they can't add
	Networks []AdminNetwork       `json:"networks"`
}

type AdminInfo struct {
	Users     []AdminUser    `json:"users"`
	Pools     []string       `json:"pools"`
	Identd    string         `json:"identd"`              // listen address, "" when off
	MaxNets   int            `json:"maxNetworks"`         // [networks] max_per_user (0 = no limit)
	Invites   []store.Invite `json:"invites"`             // links not used yet
	NewInvite string         `json:"newInvite,omitempty"` // token of the link just created
}

func (u *UserState) user() store.User {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.User
}

func (m *Manager) AdminInfo() (AdminInfo, error) {
	users, err := m.store.Users(context.Background())
	if err != nil {
		return AdminInfo{}, err
	}
	info := AdminInfo{Users: []AdminUser{}, MaxNets: max(m.cfg.Now().Networks.MaxPerUser, 0)}
	if info.Invites, err = m.store.OpenInvites(context.Background()); err != nil {
		return AdminInfo{}, err
	}
	for _, p := range m.pools() {
		info.Pools = append(info.Pools, p.String())
	}
	if m.cfg.Now().Identd.Enabled {
		info.Identd = m.cfg.Now().Identd.Listen
	}
	pairs, err := m.store.SharedAddrs(context.Background())
	if err != nil {
		return AdminInfo{}, err
	}
	shared := map[int64][]store.SharedAddr{}
	for _, p := range pairs {
		shared[p.UserID] = append(shared[p.UserID], p)
	}
	for _, usr := range users {
		au := AdminUser{ID: usr.ID, Username: usr.Username, Admin: usr.Admin, BindIP: usr.BindIP, MaxNets: usr.MaxNetworks, SuspAt: usr.SuspendedAt, SuspWhy: usr.SuspendReason, LastUsed: usr.LastUsed, Note: usr.Note, Shared: shared[usr.ID], Networks: []AdminNetwork{}}
		au.Avatar = m.store.Avatar(context.Background(), usr.ID)
		au.Locked = m.store.AvatarLocked(context.Background(), usr.ID)
		if au.Blocked, err = m.store.NetworkBlocks(context.Background(), usr.ID); err != nil {
			return AdminInfo{}, err
		}
		if usr.SuspendedAt > 0 { // not running
			nets, err := m.store.Networks(context.Background(), usr.ID)
			if err != nil {
				return AdminInfo{}, err
			}
			for _, n := range nets {
				au.Networks = append(au.Networks, AdminNetwork{ID: n.ID, Name: n.Name, Host: n.Host, BindIP: n.BindIP})
			}
		}
		pool, _ := m.planFor(store.User{ID: usr.ID}, store.Network{})
		if pool != nil {
			au.PoolAddr = pool.desc
		}
		m.mu.Lock()
		us := m.users[usr.ID]
		m.mu.Unlock()
		if us != nil {
			us.mu.Lock()
			au.Online = len(us.clients)
			us.mu.Unlock()
			for _, n := range us.netList() {
				n.mu.Lock()
				cfg := *n.cfg
				conn, local := n.connected, n.localIP
				n.mu.Unlock()
				an := AdminNetwork{ID: cfg.ID, Name: cfg.Name, Host: cfg.Host, Connected: conn, BindIP: cfg.BindIP}
				if conn && local != "" { // the real one, not the plan
					an.Effective = local
				} else if pl, err := m.planFor(usr, cfg); err == nil {
					an.Effective = pl.desc
				} else {
					an.Effective = "error: " + err.Error()
				}
				au.Networks = append(au.Networks, an)
			}
			sort.Slice(au.Networks, func(i, j int) bool { return au.Networks[i].ID < au.Networks[j].ID })
		}
		info.Users = append(info.Users, au)
	}
	return info, nil
}

func checkIP(ip string) (string, error) {
	if ip == "" {
		return "", nil
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Zone() != "" {
		return "", fmt.Errorf("%q is not an IP address", ip)
	}
	return a.Unmap().String(), nil
}

// restartIf reconnects a user's running networks matching keep.
func (u *UserState) restartIf(keep func(*store.Network) bool) {
	for _, n := range u.netList() {
		n.mu.Lock()
		hit := keep(n.cfg)
		n.mu.Unlock()
		hit = hit && n.running()
		if hit {
			n.stop("Reconnecting (new address)")
			n.start()
		}
	}
}

// SetUserBindIP pins (or with "" clears) a user's outgoing address and
// reconnects the networks that don't have their own pin.
func (m *Manager) SetUserBindIP(userID int64, ip string) error {
	ip, err := checkIP(ip)
	if err != nil {
		return err
	}
	if err := m.store.SetUserBindIPByID(context.Background(), userID, ip); err != nil {
		return err
	}
	if us := m.loaded(userID); us != nil {
		us.mu.Lock()
		changed := us.User.BindIP != ip
		us.User.BindIP = ip
		us.mu.Unlock()
		if changed {
			us.restartIf(func(c *store.Network) bool { return c.BindIP == "" })
		}
	}
	return nil
}

// SetNetworkBindIP pins (or clears) one network's outgoing address.
func (m *Manager) SetNetworkBindIP(networkID int64, ip string) error {
	ip, err := checkIP(ip)
	if err != nil {
		return err
	}
	m.mu.Lock()
	var target *NetConn
	for _, us := range m.users {
		if n := us.net(networkID); n != nil {
			target = n
		}
	}
	m.mu.Unlock()
	if target == nil {
		return errors.New(i18n.T("no such network"))
	}
	if err := m.store.SetNetworkBindIPByID(context.Background(), networkID, ip); err != nil {
		return err
	}
	target.mu.Lock()
	changed := target.cfg.BindIP != ip
	target.cfg.BindIP = ip
	target.mu.Unlock()
	if changed && target.running() {
		target.stop("Reconnecting (new address)")
		target.start()
	}
	return nil
}

func (m *Manager) loaded(id int64) *UserState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.users[id]
}

var validUsername = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)

func ValidUsername(s string) bool { return validUsername.MatchString(s) }

var (
	errBadUsername = errors.New(i18n.T("usernames are 1-32 letters, digits, '.', '_' or '-'"))
	errNameTaken   = errors.New(i18n.T("that username is taken"))
)

func (m *Manager) CreateUser(name, hash string, admin bool) error {
	if !ValidUsername(name) {
		return errBadUsername
	}
	id, err := m.store.CreateUser(context.Background(), name, hash, admin)
	if errors.Is(err, store.ErrUserExists) {
		return errNameTaken
	}
	if err != nil {
		return err
	}
	usr, err := m.store.UserByID(context.Background(), id)
	if err != nil {
		return err
	}
	_, err = m.load(*usr)
	return err
}

// SetAdmin refuses to remove the last admin.
func (m *Manager) SetAdmin(userID int64, admin bool) error {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	ctx := context.Background()
	usr, err := m.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if usr.Admin && !admin && usr.SuspendedAt == 0 {
		if n, err := m.store.CountAdmins(ctx); err != nil || n <= 1 {
			return errors.New(i18n.T("can't remove the last admin"))
		}
	}
	if err := m.store.SetAdmin(ctx, userID, admin); err != nil {
		return err
	}
	if us := m.loaded(userID); us != nil {
		us.mu.Lock()
		us.User.Admin = admin
		us.mu.Unlock()
		us.broadcast(Event{Type: "admin_flag", IsAdmin: admin})
	}
	return nil
}

// SetMaxNetworks sets how many networks a user may have: -1 = the server's
// [networks] max_per_user, 0 = no limit. Networks they already have stay.
func (m *Manager) SetMaxNetworks(userID int64, n int) error {
	if n < -1 || n > 1000 {
		return errors.New(i18n.T("The number of networks must be between 0 and 1000."))
	}
	if err := m.store.SetMaxNetworks(context.Background(), userID, n); err != nil {
		return err
	}
	if us := m.loaded(userID); us != nil {
		us.mu.Lock()
		us.User.MaxNetworks = n
		us.mu.Unlock()
		us.broadcast(Event{Type: "network_limit", MaxNets: us.maxNetworks()})
	}
	return nil
}

// DeleteUser disconnects everything of a user and removes them.
func (m *Manager) DeleteUser(userID int64) error {
	_, err := m.deleteUser(userID, nil)
	return err
}

// deleteUser with a check only deletes when it still says yes.
func (m *Manager) deleteUser(userID int64, check func(*store.User) bool) (bool, error) {
	m.adminMu.Lock()
	defer m.adminMu.Unlock()
	ctx := context.Background()
	usr, err := m.store.UserByID(ctx, userID)
	if err != nil {
		return false, err
	}
	if check != nil && !check(usr) {
		return false, nil
	}
	if usr.Admin && usr.SuspendedAt == 0 {
		if n, err := m.store.CountAdmins(ctx); err != nil || n <= 1 {
			return false, errors.New(i18n.T("can't delete the last admin"))
		}
	}
	if usr.SuspendedAt == 0 { // so they can't be loaded again meanwhile
		if err := m.store.SetSuspended(ctx, userID, time.Now().UnixMilli(), ""); err != nil {
			return false, err
		}
	}
	m.unload(userID, "This account was removed")
	if userID > 0 {
		m.dropExports(userID, 0)
	}
	if err := m.store.DeleteUser(ctx, userID); err != nil {
		return false, err
	}
	m.dropTextLogs(userID, usr.Username, "")
	return true, nil
}

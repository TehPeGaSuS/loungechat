// Package core holds the per-user runtime: always-on IRC connections and the
// set of attached web clients that receive their events.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// Event is a server→client WebSocket message.
type Event struct {
	Type      string                `json:"type"`
	NetworkID int64                 `json:"networkId,omitempty"`
	BufferID  int64                 `json:"bufferId,omitempty"`
	Msg       *store.Message        `json:"msg,omitempty"`
	Messages  []store.Message       `json:"messages,omitempty"`
	Hits      []store.Hit           `json:"hits,omitempty"`
	Query     string                `json:"query,omitempty"`
	MsgID     int64                 `json:"msgId,omitempty"`
	Newer     bool                  `json:"newer,omitempty"` // around: lines after these exist
	More      bool                  `json:"more,omitempty"`
	Pending   bool                  `json:"pending,omitempty"`
	Buffer    *BufferInfo           `json:"buffer,omitempty"`
	Network   *NetworkInfo          `json:"network,omitempty"`
	Networks  []NetworkInfo         `json:"networks,omitempty"`
	Users     []chanUser            `json:"users,omitempty"`
	Topic     string                `json:"topic,omitempty"`
	Connected *bool                 `json:"connected,omitempty"`
	Active    *bool                 `json:"active,omitempty"`
	Failed    *bool                 `json:"failed,omitempty"`  // network_status: last attempt ended in an error
	Secrets   map[string]string     `json:"secrets,omitempty"` // network_secret: the saved passwords, on request
	Nick      string                `json:"nick,omitempty"`
	Avatar    string                `json:"avatar,omitempty"`
	Locked    bool                  `json:"avatarLocked,omitempty"` // init/my_avatar: an admin locked it
	Host      string                `json:"host,omitempty"`
	Realname  string                `json:"realname,omitempty"`
	Realnames map[string]string     `json:"realnames,omitempty"` // folded nick → real name (end of a WHO)
	Account   string                `json:"account,omitempty"`
	Fallback  string                `json:"fallback,omitempty"` // avatar: IRCCloud picture if the main one fails
	Username  string                `json:"username,omitempty"`
	Error     string                `json:"error,omitempty"`
	Re        string                `json:"re,omitempty"` // request type an error answers
	Settings  json.RawMessage       `json:"settings,omitempty"`
	Whois     *WhoisInfo            `json:"whois,omitempty"`
	Purge     *PurgeInfo            `json:"purge,omitempty"`    // purge: preview or result of deleting old history
	Export    *ExportInfo           `json:"export,omitempty"`   // export: the user's log ZIPs
	Register  *RegReply             `json:"register,omitempty"` // register: the network's answer
	Bans      *BanList              `json:"bans,omitempty"`     // bans: the reply to /banlist
	Reads     map[int64]int64       `json:"reads,omitempty"`    // read_all: buffer → last line read
	Modes     string                `json:"modes,omitempty"`    // chan_modes: "+ntl 20"
	Emoji     string                `json:"emoji,omitempty"`    // react: the emoji
	Remove    bool                  `json:"remove,omitempty"`   // react: taken back
	Ref       string                `json:"ref,omitempty"`      // react: the msgid reacted to
	NoReply   bool                  `json:"noReply,omitempty"`
	NoReact   bool                  `json:"noReact,omitempty"`
	Sessions  any                   `json:"sessions,omitempty"`
	Admin     *AdminInfo            `json:"admin,omitempty"`
	Requests  *RequestInfo          `json:"requests,omitempty"` // init (admins), requests, requests_open
	IsAdmin   bool                  `json:"isAdmin,omitempty"`
	MaxNets   int                   `json:"maxNetworks,omitempty"` // init/network_limit: networks the user may have (0 = no limit)
	PMBlocked []store.BlockedSender `json:"pmBlocked,omitempty"`
	Ignores   []store.Ignore        `json:"ignores,omitempty"`
	Plugins   []PluginInfo          `json:"plugins,omitempty"`
	// third-party uploads (Settings → General → Uploads)
	RemoteUploads []store.RemoteUpload `json:"remoteUploads,omitempty"`
	AdminUploads  []store.Upload       `json:"adminUploads,omitempty"` // "admin_uploads": every file here
	Uploads       []store.Upload       `json:"uploads,omitempty"`      // "uploads": the user's files on this server
	UploadUsed    int64                `json:"uploadUsed,omitempty"`   // bytes
	UploadQuota   int64                `json:"uploadQuota,omitempty"`
	Order         []int64              `json:"order,omitempty"` // network_order: network ids, first to last
	Out           bool                 `json:"out,omitempty"`   // raw: a line we sent (else received)
	Line          string               `json:"line,omitempty"`  // raw: the IRC line
}

type BufferInfo struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Joined     bool       `json:"joined"`
	In         bool       `json:"in"` // channel: in it right now (Joined: should be)
	Topic      string     `json:"topic,omitempty"`
	Unread     int        `json:"unread"`
	Highlights int        `json:"highlights"`
	LastRead   int64      `json:"lastRead"`
	Muted      bool       `json:"muted"`
	Pinned     int64      `json:"pinned"`
	Presence   string     `json:"presence"`          // query: online, away, offline, "" = unknown
	Ignored    string     `json:"ignored,omitempty"` // query: the ignore mask that matches the nick
	Users      []chanUser `json:"users,omitempty"`
	// Messages/More are only filled in the init snapshot.
	Messages []store.Message `json:"messages,omitempty"`
	More     bool            `json:"more,omitempty"`
}

type NetworkInfo struct {
	store.Network
	Connected   bool         `json:"connected"`
	Active      bool         `json:"active"`
	Failed      bool         `json:"failed,omitempty"` // last connection ended in an error (retrying)
	CurrentNick string       `json:"currentNick"`
	NoReply     bool         `json:"noReply,omitempty"` // replies blocked (no message-tags, CLIENTTAGDENY)
	NoReact     bool         `json:"noReact,omitempty"` // reactions blocked
	Secure      bool         `json:"secure"`
	PrefixModes string       `json:"prefixModes"`
	PrefixSyms  string       `json:"prefixSyms"`
	ChanTypes   string       `json:"chanTypes"`
	Buffers     []BufferInfo `json:"buffers"`
	// write-only secrets are reported as "set", certificates by fingerprint
	HasServicesPass bool              `json:"hasServicesPass"`
	HasServerPass   bool              `json:"hasServerPass"`
	HasSASLPass     bool              `json:"hasSaslPass"`
	CertFP          string            `json:"certFP,omitempty"`       // SHA-256
	CertFP512       string            `json:"certFP512,omitempty"`    // SHA-512
	Avatars         map[string]string `json:"avatars,omitempty"`      // folded nick → URL
	CloudAvatars    map[string]string `json:"cloudAvatars,omitempty"` // folded nick → IRCCloud picture (fallback)
	Bots            []string          `json:"bots,omitempty"`         // folded nicks of bots (IRCv3 bot mode)
	Opers           []string          `json:"opers,omitempty"`        // folded nicks of IRC operators
	Realnames       map[string]string `json:"realnames,omitempty"`    // folded nick → real name (Extended layout)
	Icon            string            `json:"icon,omitempty"`         // the network's icon (ISUPPORT draft/ICON)
	Register        *RegInfo          `json:"register"`               // an account can be registered; null = no
}

// bufferInfo builds the client view of a buffer. Caller holds n.mu.
func (n *NetConn) bufferInfo(b *bufState) *BufferInfo {
	unread, hl, _ := n.u.m.store.Unread(context.Background(), b.ID, b.LastRead)
	bi := &BufferInfo{ID: b.ID, Name: b.Name, Kind: b.Kind, Joined: b.Joined, In: b.In, Topic: b.Topic,
		Unread: unread, Highlights: hl, LastRead: b.LastRead, Muted: b.Muted, Pinned: b.Pinned, Presence: n.presence(b), Users: n.usersList(b)}
	if b.Kind == "query" {
		bi.Ignored = n.ignoredBy(b.Name, "", "")
	}
	return bi
}

func (n *NetConn) info() NetworkInfo {
	n.mu.Lock()
	defer n.mu.Unlock()
	ni := NetworkInfo{Network: *n.cfg, Connected: n.connected, Active: n.active, Failed: n.failed, CurrentNick: n.nick,
		Secure: n.cfg.TLS || strings.HasPrefix(n.cfg.Host, "wss://") || n.connected && n.tlsNow, PrefixModes: n.prefixes, PrefixSyms: n.prefixSym, ChanTypes: n.chanTypes}
	ni.HasServicesPass = n.cfg.ServicesPass != ""
	ni.HasServerPass = n.cfg.ServerPass != ""
	if n.connected {
		ni.NoReply, ni.NoReact = n.tagBlocks()
	}
	ni.HasSASLPass = n.cfg.SASLPass != ""
	ni.CertFP, ni.CertFP512 = certFingerprints(n.cfg.ClientCert)
	ni.SASLPass, ni.ServerPass, ni.ServicesPass = "", "", "" // never sent back to the browser
	for k := range n.bots {
		ni.Bots = append(ni.Bots, k)
	}
	for k := range n.opers {
		ni.Opers = append(ni.Opers, k)
	}
	if len(n.cloud) > 0 {
		ni.CloudAvatars = make(map[string]string, len(n.cloud))
		for k, v := range n.cloud {
			ni.CloudAvatars[k] = v
		}
	}
	if len(n.avatars) > 0 {
		ni.Avatars = make(map[string]string, len(n.avatars))
		for k, v := range n.avatars {
			ni.Avatars[k] = v
		}
	}
	ni.Icon, ni.Register = n.icon, n.regInfo()
	for k, p := range n.people { // only people in our channels and queries
		if p.Realname != "" && n.shares(k) {
			if ni.Realnames == nil {
				ni.Realnames = map[string]string{}
			}
			ni.Realnames[k] = p.Realname
		}
	}
	for _, b := range n.buffers {
		ni.Buffers = append(ni.Buffers, *n.bufferInfo(b))
	}
	sort.Slice(ni.Buffers, func(i, j int) bool {
		a, b := ni.Buffers[i], ni.Buffers[j]
		if (a.Kind == "server") != (b.Kind == "server") {
			return a.Kind == "server"
		}
		if a.Kind != b.Kind {
			return a.Kind == "channel"
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return ni
}

// Client is an attached web client. Events are dropped (and the client
// disconnected) if it falls too far behind.
type Client struct {
	ip     string
	C      chan Event
	Closed chan struct{}
	once   sync.Once
}

func (c *Client) close() { c.once.Do(func() { close(c.Closed) }) }

type UserState struct {
	m    *Manager
	User store.User

	addMu    sync.Mutex     // one network added or edited at a time (limit, blocks)
	gone     atomic.Bool    // suspended or deleted: see unload
	downs    map[*Down]bool // logged-in IRC apps (under mu)
	mu       sync.Mutex
	clients  map[*Client]struct{}
	networks map[int64]*NetConn
	lastIP   string // address of the most recently attached browser
	rules    highlightRules
	ircN     int                        // IRC clients attached through the listener (count as "here")
	avatar   *string                    // own avatar URL, cached (nil = not loaded)
	awayMu   sync.Mutex                 // serialises auto-away decisions + sends (never held with n.mu)
	awaySet  map[*NetConn]bool          // networks auto-away marked away (under awayMu)
	alone    time.Time                  // since when nobody is attached (under mu)
	awayT    *time.Timer                // pending auto-away after the grace period (under mu)
	focused  map[*Client]time.Time      // windows that reported focus, and when
	rawSubs  map[*Client]map[int64]bool // raw log windows open, by network
	pushQ    chan pushPayload           // push worker queue

	pluginRows map[string]store.PluginUser // cached opt-ins (nil = reload)
	printLog   map[string][]time.Time      // plugin print rate limit
	netsDirty  atomic.Bool                 // see netsChanged
}

func (u *UserState) LastIP() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.lastIP
}

func (u *UserState) broadcast(ev Event) {
	switch ev.Type {
	case "network_new", "network_update", "network_status", "network_remove":
		u.netsChanged()
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for c := range u.clients {
		select {
		case c.C <- ev:
		default:
			c.close()
			delete(u.clients, c)
			delete(u.focused, c)
			u.dropRaw(c)
		}
	}
}

func (u *UserState) Attach(ip string) *Client {
	c := &Client{C: make(chan Event, 512), Closed: make(chan struct{}), ip: ip}
	u.mu.Lock()
	u.lastIP = ip
	first := len(u.clients)+u.ircN == 0
	u.clients[c] = struct{}{}
	if u.gone.Load() {
		c.close()
	}
	u.mu.Unlock()
	u.markUsed()
	u.noteAddr(ip)
	if first {
		u.updateAway() // back now; a pending away is dropped by its own check
	}
	return c
}

func (u *UserState) Detach(c *Client) {
	u.mu.Lock()
	_, was := u.clients[c]
	delete(u.clients, c)
	delete(u.focused, c)
	u.dropRaw(c)
	last := was && len(u.clients)+u.ircN == 0
	if last {
		u.alone = time.Now()
	}
	u.mu.Unlock()
	c.close()
	u.markUsed()
	if last {
		u.awaySoon()
	}
}

func (u *UserState) netList() []*NetConn {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]*NetConn, 0, len(u.networks))
	for _, n := range u.networks {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].pos != out[j].pos {
			return out[i].pos < out[j].pos
		}
		return out[i].cfg.ID < out[j].cfg.ID
	})
	return out
}

// NetworkSecrets returns a network's saved passwords for the owner's
// edit form (the eye button). Only sent on request, to that one client.
func (u *UserState) NetworkSecrets(id int64) (*Event, error) {
	n := u.net(id)
	if n == nil {
		return nil, fmt.Errorf("no such network")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return &Event{Type: "network_secret", NetworkID: id, Secrets: map[string]string{
		"serverPass": n.cfg.ServerPass, "saslPass": n.cfg.SASLPass, "servicesPass": n.cfg.ServicesPass}}, nil
}

func (u *UserState) net(id int64) *NetConn {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.networks[id]
}

// Snapshot is the init payload for a freshly attached client.
func (u *UserState) Snapshot() Event {
	me := u.user()
	ev := Event{Type: "init", Username: me.Username, IsAdmin: me.Admin, MaxNets: u.maxNetworks(), Networks: []NetworkInfo{}, Settings: u.SettingsJSON(), Avatar: u.avatarURL(), Locked: u.AvatarLocked()}
	if me.Admin {
		ev.Requests = u.m.requestCount()
	}
	lines := u.m.cfg.Now().History.InitialLines
	for _, n := range u.netList() {
		ni := n.info()
		if lines > 0 { // DB reads happen outside n.mu
			for i := range ni.Buffers {
				b := &ni.Buffers[i]
				msgs, err := u.m.store.History(context.Background(), b.ID, 0, lines+1)
				if err != nil {
					log.Printf("init history %d: %v", b.ID, err)
					continue
				}
				if b.More = len(msgs) > lines; b.More {
					msgs = msgs[1:]
				}
				b.Messages = msgs
			}
		}
		ev.Networks = append(ev.Networks, ni)
	}
	return ev
}

func (u *UserState) findBuffer(id int64) (*NetConn, *bufState) {
	for _, n := range u.netList() {
		n.mu.Lock()
		b := n.byID[id]
		n.mu.Unlock()
		if b != nil {
			return n, b
		}
	}
	return nil, nil
}

func (u *UserState) History(bufferID, before int64, limit int) (Event, error) {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return Event{}, fmt.Errorf("no such buffer")
	}
	limit = max(1, min(limit, u.m.cfg.Now().History.PageLines))
	msgs, err := u.m.store.History(context.Background(), bufferID, before, limit+1)
	if err != nil {
		return Event{}, err
	}
	more := len(msgs) > limit
	if more {
		msgs = msgs[1:]
	}
	ev := Event{Type: "history", BufferID: bufferID, Messages: msgs, More: more}
	if !more && n.RequestOlder(b) {
		ev.Pending = true // the server is fetching older lines; "history_more" follows
	}
	return ev, nil
}

func (u *UserState) MarkRead(bufferID, msgID int64) {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return
	}
	n.mu.Lock()
	if msgID != b.LastRead && u.m.store.IsLater(context.Background(), b.ID, msgID, b.LastRead) {
		b.LastRead = msgID
		u.m.store.SetLastRead(context.Background(), b.ID, msgID)
	}
	info := n.bufferInfo(b)
	n.mu.Unlock()
	u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: info}) // sync unread across tabs
	n.notifyRead(b)
}

func (u *UserState) SetMuted(bufferID int64, muted bool) error {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return fmt.Errorf("no such buffer")
	}
	n.mu.Lock()
	b.Muted = muted
	u.m.store.SetMuted(context.Background(), b.ID, muted)
	info := n.bufferInfo(b)
	n.mu.Unlock()
	u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: info})
	return nil
}

// SetPinned pins a channel or query to the top of its network's list.
func (u *UserState) SetPinned(bufferID int64, pinned bool) error {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return fmt.Errorf("no such buffer")
	}
	n.mu.Lock()
	if b.Kind == "server" {
		n.mu.Unlock()
		return fmt.Errorf("the server buffer is always first")
	}
	b.Pinned = 0
	if pinned {
		b.Pinned = time.Now().UnixMilli()
	}
	u.m.store.SetPinned(context.Background(), b.ID, b.Pinned)
	info := n.bufferInfo(b)
	n.mu.Unlock()
	u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: info})
	return nil
}

func (u *UserState) ClearHistory(bufferID int64) error {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return fmt.Errorf("no such buffer")
	}
	if err := u.m.store.ClearHistory(context.Background(), b.ID); err != nil {
		return err
	}
	u.m.dropExports(u.User.ID, n.cfg.ID) // a ZIP would still have it
	n.mu.Lock()
	info := n.bufferInfo(b)
	n.mu.Unlock()
	u.broadcast(Event{Type: "history_cleared", NetworkID: n.cfg.ID, BufferID: b.ID, Buffer: info})
	return nil
}

func (u *UserState) CloseBuffer(bufferID int64) error {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return fmt.Errorf("no such buffer")
	}
	if b.Kind == "server" {
		return fmt.Errorf("can't close the server buffer; remove the network instead")
	}
	if b.Kind == "channel" && b.Joined {
		n.send(u.partCmd(b.Name, ""))
	}
	n.mu.Lock()
	delete(n.buffers, fold(b.Name))
	delete(n.byID, b.ID)
	n.syncMonitor()
	n.mu.Unlock()
	if err := u.m.store.DeleteBuffer(context.Background(), b.ID); err != nil {
		return err
	}
	u.m.dropExports(u.User.ID, n.cfg.ID) // a ZIP would still have it
	u.broadcast(Event{Type: "buffer_remove", NetworkID: n.cfg.ID, BufferID: b.ID})
	return nil
}

// ---- networks ----

// AddNetwork creates and connects a network. clientIP is the browser user's
// address, kept for WEBIRC.
func (u *UserState) AddNetwork(cfg *store.Network, clientIP string) error {
	u.addMu.Lock()
	defer u.addMu.Unlock()
	if max := u.maxNetworks(); max > 0 && len(u.netList()) >= max {
		return errors.New(i18n.T("Your account has all the networks it's allowed. Ask an admin for more."))
	}
	cfg.UserID = u.User.ID
	cfg.STSPort, cfg.STSDuration, cfg.STSUntil = 0, 0, 0
	cfg.ClientIP = clientIP
	cfg.Enabled = true
	if err := u.m.applyLock(cfg); err != nil { // first: a locked network fills in the host
		return err
	}
	if strings.TrimSpace(cfg.Host) == "" {
		return errors.New(i18n.T("host is required"))
	}
	if clientIP != "" && u.m.cfg.Now().WebIRCFor(serverHost(cfg.Host)) != nil {
		cfg.ClientHost = resolveClientHost(clientIP)
	}
	fillNetworkDefaults(cfg, u.User.Username)
	if err := checkServer(cfg); err != nil {
		return err
	}
	if err := u.checkBlocked(cfg); err != nil {
		return err
	}
	if err := u.m.store.CreateNetwork(context.Background(), cfg); err != nil {
		return err
	}
	n := newNetConn(u, cfg, nil)
	u.mu.Lock()
	u.networks[cfg.ID] = n
	u.mu.Unlock()
	info := n.info()
	u.broadcast(Event{Type: "network_new", Network: &info})
	n.start()
	return nil
}

// maxNetworks is how many networks the user may have (0 = no limit): the
// admin's number for this user, else [networks] max_per_user.
func (u *UserState) maxNetworks() int {
	if n := u.user().MaxNetworks; n >= 0 {
		return n
	}
	return max(u.m.cfg.Now().Networks.MaxPerUser, 0)
}

// EditNetwork updates a network's settings and reconnects it. Empty
// passwords keep the stored ones (the browser never receives them).
func (u *UserState) EditNetwork(upd *store.Network) error {
	u.addMu.Lock()
	defer u.addMu.Unlock()
	n := u.net(upd.ID)
	if n == nil {
		return fmt.Errorf("no such network")
	}
	n.mu.Lock()
	old := *n.cfg
	n.mu.Unlock()
	cfg := old
	cfg.Name, cfg.Host, cfg.Port, cfg.TLS = upd.Name, upd.Host, upd.Port, upd.TLS
	cfg.Username, cfg.Realname, cfg.SASLUser = upd.Username, upd.Realname, upd.SASLUser
	if upd.Nick != "" { // empty: unchanged in the form (a /nick since then must not be undone)
		cfg.Nick = upd.Nick
	}
	if upd.ServerPass == "\x00clear" {
		cfg.ServerPass = ""
	} else if upd.ServerPass != "" {
		cfg.ServerPass = upd.ServerPass
	}
	if upd.SASLPass == "\x00clear" {
		cfg.SASLPass = ""
	} else if upd.SASLPass != "" {
		cfg.SASLPass = upd.SASLPass
	}
	if upd.SASLUser == "" {
		cfg.SASLPass = ""
	}
	if upd.ServicesPass == "\x00clear" {
		cfg.ServicesPass = ""
	} else if upd.ServicesPass != "" {
		cfg.ServicesPass = upd.ServicesPass
	}
	cfg.Perform, cfg.AutoRejoin, cfg.TLSInsecure = upd.Perform, upd.AutoRejoin, upd.TLSInsecure
	if _, ok := Encodings[upd.Encoding]; ok || upd.Encoding == "" {
		cfg.Encoding = upd.Encoding
	}
	cfg.EncodeOut = upd.EncodeOut
	if err := u.m.applyLock(&cfg); err != nil {
		return err
	}
	cfg.PMBlock, cfg.PMAllow, cfg.PMReply, cfg.PMReplyOff = upd.PMBlock, normAllow(upd.PMAllow), strings.TrimSpace(upd.PMReply), upd.PMReplyOff
	cfg.JoinDelay = max(0, min(upd.JoinDelay, 300))
	fillNetworkDefaults(&cfg, u.User.Username)
	if cfg.Host == "" {
		return fmt.Errorf("host is required")
	}
	if err := checkServer(&cfg); err != nil {
		return err
	}
	if cfg.Host != old.Host || cfg.Name != old.Name {
		if err := u.checkBlocked(&cfg); err != nil {
			return err
		}
	}
	if err := u.m.store.UpdateNetwork(context.Background(), &cfg); err != nil {
		return err
	}
	if !strings.EqualFold(cfg.Host, old.Host) && cfg.STSUntil > 0 { // the old server's policy
		cfg.STSPort, cfg.STSDuration, cfg.STSUntil = 0, 0, 0
		_ = u.m.store.SetSTS(context.Background(), &cfg)
	}
	// server and SASL passwords are only sent when connecting: a change is
	// used next time, no reconnect needed
	reconnect := cfg.Host != old.Host || cfg.Port != old.Port || cfg.TLS != old.TLS || cfg.TLSInsecure != old.TLSInsecure || cfg.Username != old.Username ||
		cfg.SASLUser != old.SASLUser
	n.mu.Lock()
	*n.cfg = cfg
	n.setEnc(cfg.Encoding, cfg.EncodeOut)
	// a new real name goes out with SETNAME where the server has it (IRCv3
	// setname); elsewhere only a reconnect changes it
	setname := cfg.Realname != old.Realname && n.connected && n.caps["setname"]
	if cfg.Realname != old.Realname && !setname {
		reconnect = true
	}
	n.mu.Unlock()
	if reconnect && n.running() {
		n.stop("Reconnecting")
		n.start()
		return u.networkUpdated(n)
	}
	if setname {
		n.send("SETNAME :" + cfg.Realname)
	}
	if cfg.Nick != old.Nick {
		n.send("NICK " + cfg.Nick)
	}
	return u.networkUpdated(n)
}

func (u *UserState) networkUpdated(n *NetConn) error {
	info := n.info()
	u.broadcast(Event{Type: "network_update", Network: &info})
	return nil
}

func fillNetworkDefaults(cfg *store.Network, username string) {
	// values written straight into registration lines: one word / one line
	cfg.Nick, cfg.Username = ircWord(cfg.Nick), ircWord(cfg.Username)
	cfg.Realname, cfg.ServerPass = ircSafe(cfg.Realname), ircSafe(cfg.ServerPass)
	cfg.ServicesPass, cfg.PMReply = ircSafe(cfg.ServicesPass), ircSafe(cfg.PMReply)
	cfg.Host = strings.TrimSpace(ircSafe(cfg.Host))
	cfg.JoinDelay = max(0, min(cfg.JoinDelay, 300))
	if _, ok := Encodings[cfg.Encoding]; !ok {
		cfg.Encoding = ""
	}
	cfg.PMAllow = normAllow(cfg.PMAllow)
	if cfg.ServicesPass == "\x00clear" {
		cfg.ServicesPass = ""
	}
	if cfg.Port == 0 && !isWebSocketURL(cfg.Host) {
		cfg.Port = 6697
	}
	if cfg.Name == "" {
		cfg.Name = serverHost(cfg.Host)
	}
	if cfg.Nick == "" {
		cfg.Nick = username
	}
	if cfg.Username == "" {
		cfg.Username = cfg.Nick
	}
	if cfg.Realname == "" {
		cfg.Realname = cfg.Nick
	}
}

// SetNetworkOrder puts the user's networks in the order of ids (all of
// them, each once) and tells every open window.
func (u *UserState) SetNetworkOrder(ids []int64) error {
	u.mu.Lock()
	ok := len(ids) == len(u.networks)
	seen := map[int64]bool{}
	for _, id := range ids {
		if u.networks[id] == nil || seen[id] {
			ok = false
		}
		seen[id] = true
	}
	u.mu.Unlock()
	if !ok {
		return errors.New(i18n.T("the network list changed; reload and try again"))
	}
	if err := u.m.store.SetNetworkOrder(context.Background(), u.User.ID, ids); err != nil {
		return err
	}
	u.mu.Lock()
	for i, id := range ids {
		if n := u.networks[id]; n != nil {
			n.pos = i + 1
		}
	}
	u.mu.Unlock()
	u.broadcast(Event{Type: "network_order", Order: ids})
	return nil
}

func (u *UserState) RemoveNetwork(id int64) error {
	n := u.net(id)
	if n == nil {
		return fmt.Errorf("no such network")
	}
	n.stop(u.quitReason("Network removed"))
	n.mu.Lock()
	for d := range n.downs { // IRC apps on it
		d.sendRaw("ERROR :This network was removed")
		d.close()
	}
	n.mu.Unlock()
	u.mu.Lock()
	delete(u.networks, id)
	u.mu.Unlock()
	if err := u.m.store.DeleteNetwork(context.Background(), u.User.ID, id); err != nil {
		return err
	}
	u.m.dropExports(u.User.ID, id) // a ZIP would still have it
	n.mu.Lock()
	name := n.cfg.Name
	n.mu.Unlock()
	u.m.dropTextLogs(u.User.ID, u.User.Username, name)
	u.broadcast(Event{Type: "network_remove", NetworkID: id})
	return nil
}

// ---- manager ----

type Manager struct {
	vapidPub, vapidPriv string
	cfg                 *config.Config
	store               *store.Store
	mu                  sync.Mutex
	users               map[int64]*UserState
	poolsP              atomic.Pointer[[]netip.Prefix] // [upstream] user_ip (swapped on reload)
	ident               *identTable
	guestSTSTold        sync.Map                 // guest networks guestSTS has logged
	guestTry            atomic.Uint32            // rotates server addresses for GuestRelay
	guestSecret         []byte                   // see guestKey
	textlog             atomic.Pointer[textLog]  // [logs] text (nil = off; swapped on reload)
	purging             atomic.Bool              // a web purge is deleting (one at a time)
	exportMu            sync.Mutex               // exports and the ZIP files, see export.go
	exports             map[exportKey]*exportJob // ZIPs being built
	exportSend          sync.Mutex               // held while telling browsers
	exportSlots         chan struct{}            // how many are built at once
	lst                 listenerRun              // the IRC listener (restarted on reload)
	live                sync.Map                 // "server\x00folded nick" → user id, for every connected network

	sendEvery  time.Duration // instead of sendInterval, for tests
	adminMu    sync.Mutex    // changes to who is an admin that can log in
	plugMu     sync.RWMutex  // guards plugins
	plugins    map[string]*pluginProc
	plugReload sync.Mutex // one plugin sync at a time
}

func NewManager(cfg *config.Config, st *store.Store) (*Manager, error) {
	pools, err := parsePools(cfg.Upstream.UserIP)
	if err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, store: st, users: map[int64]*UserState{}, ident: &identTable{m: map[identKey][]identEntry{}}, exportSlots: make(chan struct{}, 2)}
	m.poolsP.Store(&pools)
	if cfg.Logs.Text {
		dir, err := filepath.Abs(cfg.Logs.Dir)
		if err != nil {
			return nil, err
		}
		m.textlog.Store(newTextLog(dir))
	}
	return m, nil
}

// Start loads every user and connects their enabled networks.
func (m *Manager) Start() error {
	users, err := m.store.Users(context.Background())
	if err != nil {
		return err
	}
	m.startPlugins()
	if !m.cfg.Now().Private.Enabled { // guest-only server: no bouncer accounts run
		return nil
	}
	for _, usr := range users {
		if _, err := m.load(usr); err != nil && !errors.Is(err, ErrSuspended) {
			return err
		}
	}
	return nil
}

func (m *Manager) load(usr store.User) (*UserState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u := m.users[usr.ID]; u != nil {
		return u, nil
	}
	// the caller's copy may be old: suspended or deleted since
	now, err := m.store.UserByID(context.Background(), usr.ID)
	if err != nil {
		return nil, err
	}
	if now.SuspendedAt > 0 {
		return nil, ErrSuspended
	}
	usr = *now
	u := &UserState{m: m, User: usr, alone: time.Now(), clients: map[*Client]struct{}{}, networks: map[int64]*NetConn{}}
	u.loadSettings()
	nets, err := m.store.Networks(context.Background(), usr.ID)
	if err != nil {
		return nil, err
	}
	for _, cfg := range nets {
		bufs, err := m.store.Buffers(context.Background(), cfg.ID)
		if err != nil {
			return nil, err
		}
		n := newNetConn(u, cfg, bufs)
		u.networks[cfg.ID] = n
		if cfg.Enabled {
			n.start()
		}
	}
	m.users[usr.ID] = u
	log.Printf("loaded user %s (%d networks)", usr.Username, len(nets))
	return u, nil
}

// User returns the runtime state for a user, loading it on first use
// (e.g. a user created with the CLI while the server runs).
func (m *Manager) User(usr *store.User) (*UserState, error) { return m.load(*usr) }

// stopUsers disconnects every account's networks and clients: [private]
// was turned off by a reload.
func (m *Manager) stopUsers() {
	m.mu.Lock()
	users := make([]*UserState, 0, len(m.users))
	for id, u := range m.users {
		users = append(users, u)
		delete(m.users, id)
	}
	m.mu.Unlock()
	for _, u := range users {
		for _, n := range u.netList() {
			go n.stop(u.quitReason("{name} shutting down"))
		}
		u.mu.Lock()
		for c := range u.clients {
			c.close()
		}
		u.mu.Unlock()
	}
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	users := make([]*UserState, 0, len(m.users))
	for _, u := range m.users {
		users = append(users, u)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, u := range users {
		for _, n := range u.netList() {
			wg.Add(1)
			go func() { defer wg.Done(); n.stop(u.quitReason("{name} shutting down")) }()
		}
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
	}
	m.StopPlugins()
	if tl := m.textlog.Load(); tl != nil { // the "Disconnected" lines just written, too
		tl.close(max(time.Until(deadline), time.Second))
	}
}

// SendTyping relays this user's +typing state (active, paused, done) to the
// channel or query, if the server supports client tags.
func (u *UserState) SendTyping(bufferID int64, state string) {
	switch state {
	case "active", "paused", "done":
	default:
		return
	}
	n, b := u.findBuffer(bufferID)
	if b == nil || b.Kind == "server" {
		return
	}
	n.mu.Lock()
	ok := n.connected && n.caps["message-tags"] && (b.Kind != "channel" || b.Joined)
	name := b.Name
	n.mu.Unlock()
	if ok {
		n.send("@+typing=" + state + n.quietTag(b) + " TAGMSG " + name)
	}
}

// Package config loads the LoungeChat TOML configuration.
package config

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"
)

type Database struct {
	// Driver is "sqlite" or "postgres".
	Driver string `toml:"driver"`
	// DSN is a file path for sqlite, or a libpq/URL connection string for postgres.
	DSN string `toml:"dsn"`
}

type WebIRC struct {
	// Host matches the network host (or the host part of a ws:// / wss:// URL).
	Host     string `toml:"host"`
	Password string `toml:"password"`
	// Gateway is the gateway name sent in WEBIRC (default "loungechat").
	Gateway string `toml:"gateway"`
}

// WebIRCFor returns the WEBIRC block for host, if any.
func (c *Config) WebIRCFor(host string) *WebIRC {
	for i := range c.WebIRC {
		if strings.EqualFold(c.WebIRC[i].Host, host) {
			w := c.WebIRC[i]
			if w.Gateway == "" {
				w.Gateway = "loungechat"
			}
			return &w
		}
	}
	return nil
}

type History struct {
	// InitialLines is how many recent lines per buffer are sent on login /
	// reconnect; older lines are fetched from the database on demand.
	InitialLines int `toml:"initial_lines"`
	// PageLines is the most lines one "load older" request may return.
	PageLines int `toml:"page_lines"`
}

type Uploads struct {
	Enabled bool   `toml:"enabled"`
	Dir     string `toml:"dir"`
	// MaxSizeMB is the largest single file.
	MaxSizeMB int64 `toml:"max_size_mb"`
	// QuotaMB is the total a user may store (0 = unlimited).
	QuotaMB int64 `toml:"quota_mb"`
	// TTL deletes files this long after upload ("0" = keep forever).
	TTL Duration `toml:"ttl"`
	// PublicURL is the base for links (e.g. "https://chat.example.org");
	// empty = derived from the request.
	PublicURL string `toml:"public_url"`
	// PasteLines: pastes with more lines than this offer "send as file".
	PasteLines int `toml:"paste_lines"`
	// Providers are third-party hosts users can pick instead of the
	// built-in storage (Settings → General → Uploads).
	Providers []UploadProvider `toml:"provider"`
	// Fallback stores the file here when the chosen host fails (within
	// max_size_mb and the quota). Default true.
	Fallback bool `toml:"fallback"`
}

// UploadProvider is a third-party file host defined by the admin.
type UploadProvider struct {
	ID    string `toml:"id"`    // a-z 0-9 _ -
	Label string `toml:"label"` // shown to users
	// Type: 0x0 (single_php_filehost or a compatible host), litterbox,
	// catbox, jirafeau, custom.
	Type      string `toml:"type"`
	URL       string `toml:"url"`
	MaxSizeMB int64  `toml:"max_size_mb"`
	// Expiry choices offered to users (type-specific values: hours for 0x0,
	// 1h/12h/24h/72h for litterbox, minute/hour/day/week/month/… for
	// Jirafeau). The first one is the default.
	Expiry []string `toml:"expiry"`
	// 0x0: ask for long, hard-to-guess names.
	Secret bool `toml:"secret"`
	// Jirafeau: the instance's upload password, if it has one.
	UploadPassword string `toml:"upload_password"`
	// Jirafeau: let users set a download password / one-time download.
	AllowPassword bool `toml:"allow_password"`
	AllowOneTime  bool `toml:"allow_one_time"`
	// Catbox: let users add their own userhash (files go to their account
	// and can be deleted).
	AllowUserhash bool `toml:"allow_userhash"`
	// custom: multipart field for the file, extra fields, headers, and how
	// to find the URL in the reply: "text" (whole body), "json:a.b.c", or
	// "regex:<pattern with one group>".
	FileField string            `toml:"file_field"`
	Fields    map[string]string `toml:"fields"`
	Headers   map[string]string `toml:"headers"`
	Response  string            `toml:"response"`
}

// Duration parses Go durations plus a "d" (days) suffix.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	s := string(b)
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil {
			return err
		}
		d.Duration = time.Duration(n) * 24 * time.Hour
		return nil
	}
	v, err := time.ParseDuration(s)
	d.Duration = v
	return err
}

type Config struct {
	// live holds the config a reload swapped in; read it with Now.
	live *atomic.Pointer[Config]

	Listen   string   `toml:"listen"`
	Database Database `toml:"database"`
	// SecureCookies marks the session cookie Secure (set when served over HTTPS).
	SecureCookies bool      `toml:"secure_cookies"`
	History       History   `toml:"history"`
	Retention     Retention `toml:"retention"`
	Logs          Logs      `toml:"logs"`
	Branding      Branding  `toml:"branding"`
	Uploads       Uploads   `toml:"uploads"`
	// Previews enables server-side link previews and the media proxy.
	Previews struct {
		Enabled bool `toml:"enabled"`
	} `toml:"previews"`
	// Slap is the /slap command.
	Slap struct {
		Enabled bool `toml:"enabled"`
		// File replaces the built-in phrases (see examples/slaps.toml).
		File string `toml:"file"`
	} `toml:"slap"`
	// Radio is the player in the sidebar.
	Radio Radio `toml:"radio"`
	// TrustProxy takes the client IP from X-Forwarded-For (set when behind a reverse proxy).
	TrustProxy bool `toml:"trust_proxy"`
	// WebIRC lists ircds that accept WEBIRC from this gateway.
	WebIRC []WebIRC `toml:"webirc"`
	// Upstream controls how LoungeChat connects out to IRC servers.
	Upstream Upstream `toml:"upstream"`
	// Identd answers RFC 1413 ident queries for LoungeChat's connections.
	Identd Identd `toml:"identd"`
	// Listener lets IRC clients (WeeChat, Goguma, …) attach to LoungeChat.
	Listener Listener `toml:"listener"`
	// Plugins are separate programs speaking JSON lines (see docs/PLUGINS.md).
	Plugins []Plugin `toml:"plugin"`
	// Networks, when locked, limits users to the networks listed here: they
	// pick one by name; server, port and TLS come from this list.
	Networks struct {
		Lock    bool            `toml:"lock"`
		Allowed []LockedNetwork `toml:"allowed"`
		// MaxPerUser: how many networks a user may add themselves
		// (0 = no limit). Admins can set another number per user.
		MaxPerUser int `toml:"max_per_user"`
	} `toml:"networks"`
	// Public is the guest webchat at /public: no account, and the browser
	// speaks IRC to the network, directly or through LoungeChat.
	Public Public `toml:"public"`
	// Private is the bouncer at /private (accounts, history, push…).
	Private struct {
		Enabled bool `toml:"enabled"`
		// DeleteAccount lets users delete their own account (default on).
		DeleteAccount bool `toml:"delete_account"`
		// RemoveNeverUsed deletes accounts that never logged in for this
		// long, RemoveInactive those not used for this long (0 = off).
		RemoveNeverUsed Duration `toml:"remove_never_used"`
		RemoveInactive  Duration `toml:"remove_inactive"`
		// AddressHistory: how long to remember the addresses accounts were
		// used from, to warn admins about shared ones (0 = off).
		AddressHistory Duration `toml:"address_history"`
	} `toml:"private"`
	// Requests: people ask for an account on IRC, admins answer in
	// Settings → Requests.
	Requests Requests `toml:"requests"`
	// DefaultNetwork pre-fills the "add network" form.
	DefaultNetwork struct {
		Name string `toml:"name" json:"name"`
		Host string `toml:"host" json:"host"`
		Port int    `toml:"port" json:"port"`
		TLS  bool   `toml:"tls" json:"tls"`
	} `toml:"default_network"`
}

// Public configures the guest webchat.
type Public struct {
	Enabled bool `toml:"enabled"`
	// Nick is the suggested nick; each ? becomes a random digit.
	Nick string `toml:"nick"`
	// Uploads lets guests send files to this server (kept UploadTTL). Pastes
	// is only for text, when Uploads is off.
	Uploads     bool     `toml:"uploads"`
	Pastes      bool     `toml:"pastes"`
	PasteMaxKB  int64    `toml:"paste_max_kb"`
	UploadTTL   Duration `toml:"upload_ttl"`
	UploadMaxMB int64    `toml:"upload_max_mb"`
	// UploadQuotaMB is what one IP may upload per UploadTTL.
	UploadQuotaMB int64 `toml:"upload_quota_mb"`
	// RelayMaxPerIP is how many relayed connections one IP may have open.
	RelayMaxPerIP int `toml:"relay_max_per_ip"`
	// Ident is what guests connect with: "hash" (default), a code made from
	// each one's IP, or a fixed word for all of them. Networks with
	// shared_ip and no [[webirc]] block always get the code.
	Ident    string          `toml:"ident"`
	Networks []PublicNetwork `toml:"networks"`
}

// PublicNetwork is a network guests can pick. With a ws:// or wss:// URL as
// Host the browser connects to it directly; with a plain host name the
// connection goes through LoungeChat (Relay), which announces the guest's
// IP with the host's [[webirc]] block.
type PublicNetwork struct {
	Name     string   `toml:"name" json:"name"`
	Host     string   `toml:"host" json:"-"`
	Port     int      `toml:"port" json:"-"`
	URL      string   `toml:"-" json:"url"`     // where the browser connects
	Address  string   `toml:"-" json:"address"` // what the guest sees
	Relay    bool     `toml:"-" json:"relay"`
	Secure   bool     `toml:"-" json:"secure"`
	Channels []string `toml:"channels" json:"channels"`

	// Relayed networks only.
	TLS         *bool `toml:"tls" json:"-"` // default true
	TLSInsecure bool  `toml:"tls_insecure" json:"-"`
	// SharedIP allows a network without a [[webirc]] block: every guest
	// then has the server's IP there, so one ban hits them all.
	SharedIP bool `toml:"shared_ip" json:"-"`
}

// UseTLS: relayed connections use TLS unless tls = false.
func (n *PublicNetwork) UseTLS() bool { return n.TLS == nil || *n.TLS }

// LockedNetwork is one network users may connect to when networks are locked.
type LockedNetwork struct {
	Name        string `toml:"name" json:"name"`
	Host        string `toml:"host" json:"host"`
	Port        int    `toml:"port" json:"port"`
	TLS         bool   `toml:"tls" json:"tls"`
	TLSInsecure bool   `toml:"tls_insecure" json:"-"`
}

// LockedNetwork returns the allowed network with this name (case-insensitive).
func (c *Config) LockedNetwork(name string) *LockedNetwork {
	for i := range c.Networks.Allowed {
		if strings.EqualFold(strings.TrimSpace(name), c.Networks.Allowed[i].Name) {
			return &c.Networks.Allowed[i]
		}
	}
	return nil
}

var (
	guestIdentRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,9}$`)
	userIdentRe  = regexp.MustCompile(`(?i)^(lc|uid|sid)\d+$`)
)

// GuestWord is the fixed ident guests use on a network of
// [[public.networks]], "" = the code made from their IP.
func (c *Config) GuestWord(host string) string {
	if c.Public.Ident == "hash" || !strings.Contains(host, "://") && c.WebIRCFor(host) == nil {
		return "" // everyone has this server's IP there: the code is all ops can ban
	}
	return c.Public.Ident
}

// checkPublicNetwork validates one [[public.networks]] entry and decides how
// guests reach it: directly (ws:// or wss://) or through this server.
func (c *Config) checkPublicNetwork(i int) error {
	n := &c.Public.Networks[i]
	n.Host = strings.TrimSpace(n.Host)
	if strings.Contains(n.Host, "://") {
		u, err := url.Parse(n.Host)
		if err != nil || (u.Scheme != "wss" && u.Scheme != "ws") || u.Hostname() == "" || u.Port() != "" {
			return fmt.Errorf("host must be irc.example.org, or a ws:// or wss:// URL, without a port (the port goes in port)")
		}
		if n.TLS != nil || n.TLSInsecure || n.SharedIP {
			log.Printf("public.networks #%d: tls, tls_insecure and shared_ip are ignored with a ws:// or wss:// host: the guest's browser makes that connection and always checks the certificate (use a plain host name to connect through LoungeChat)", i+1)
		}
		if strings.TrimSpace(n.Name) == "" {
			n.Name = u.Hostname()
		}
		if n.Port != 0 {
			u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(n.Port))
		}
		n.URL, n.Address, n.Secure = u.String(), u.String(), u.Scheme == "wss"
		return nil
	}
	if n.Host == "" || strings.ContainsAny(n.Host, "/ ?#@") || (strings.Contains(n.Host, ":") && net.ParseIP(n.Host) == nil) {
		return fmt.Errorf("host must be irc.example.org, or a ws:// or wss:// URL, without a port (the port goes in port)")
	}
	if n.TLSInsecure && !n.UseTLS() {
		return fmt.Errorf("tls_insecure needs tls = true")
	}
	if w := c.WebIRCFor(n.Host); w == nil && !n.SharedIP {
		return fmt.Errorf("%s needs a [[webirc]] block with host = %q, so the network sees each guest's own IP; without one, set shared_ip = true (all guests then share this server's IP, and one ban hits them all)", n.Host, n.Host)
	} else if w != nil && w.Password == "" {
		return fmt.Errorf("the [[webirc]] block for %s has no password", n.Host)
	}
	if strings.TrimSpace(n.Name) == "" {
		n.Name = n.Host
	}
	if n.Port == 0 {
		n.Port = map[bool]int{true: 6697, false: 6667}[n.UseTLS()]
	}
	n.Relay, n.Secure = true, n.UseTLS()
	n.URL = "/ws/guest/" + strconv.Itoa(i) // under /ws, which proxies already pass on
	n.Address = net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
	return nil
}

// Now returns the config in effect: the one a reload last swapped in, or c.
// Long-lived holders keep the pointer they started with and call Now, so a
// reload never changes a Config that someone is reading.
func (c *Config) Now() *Config {
	if c.live != nil {
		if p := c.live.Load(); p != nil {
			return p
		}
	}
	return c
}

// Swap makes next the config Now returns, for c and every copy of it.
func (c *Config) Swap(next *Config) {
	if c.live == nil {
		c.live = new(atomic.Pointer[Config])
	}
	next.live = c.live
	c.live.Store(next)
}

func Load(path string) (*Config, error) {
	c := &Config{Listen: "127.0.0.1:9000", live: new(atomic.Pointer[Config])}
	c.History = History{InitialLines: 100, PageLines: 200}
	c.Previews.Enabled = true
	c.Slap.Enabled = true
	c.Radio.Volume = 0.5
	c.Identd.Listen = "127.0.0.1:1133"
	c.Uploads = Uploads{Fallback: true, Enabled: true, Dir: "uploads", MaxSizeMB: 25, QuotaMB: 500,
		TTL: Duration{30 * 24 * time.Hour}, PasteLines: 3}
	c.Retention.KeepLines = 200
	c.Upstream.StrictPools = true
	c.Upstream.PingInterval = Duration{90 * time.Second}
	c.Logs.Dir = "logs"
	c.Private.Enabled, c.Private.DeleteAccount = true, true
	c.Private.AddressHistory.Duration = 90 * 24 * time.Hour
	c.Requests.AskAgain.Duration = 30 * 24 * time.Hour
	c.Public = Public{Nick: "Guest?????", Pastes: true, PasteMaxKB: 256, UploadTTL: Duration{24 * time.Hour}, UploadMaxMB: 10, UploadQuotaMB: 50, RelayMaxPerIP: 3, Ident: "hash"}
	c.Database.Driver = "sqlite"
	c.Database.DSN = "loungechat.db"
	if path != "" {
		md, err := toml.DecodeFile(path, c)
		if err != nil {
			return nil, fmt.Errorf("config %s: %w", path, err)
		}
		for _, k := range md.Undecoded() {
			ks := k.String()
			// plugin config/env are free-form
			if len(k) >= 2 && k[0] == "plugin" && (k[1] == "config" || k[1] == "env") {
				continue
			}
			hint := ""
			switch k[len(k)-1] {
			case "listen", "secure_cookies", "trust_proxy":
				if len(k) > 1 {
					hint = " (top-level keys must come before the first [section])"
				}
			}
			log.Printf("config %s: unknown key %q ignored%s", path, ks, hint)
		}
	}
	c.History.InitialLines = max(0, min(c.History.InitialLines, 2000))
	if c.History.PageLines <= 0 {
		c.History.PageLines = 200
	}
	c.History.PageLines = min(c.History.PageLines, 1000)
	switch c.Database.Driver {
	case "sqlite", "postgres":
	default:
		return nil, fmt.Errorf("database.driver must be sqlite or postgres, got %q", c.Database.Driver)
	}
	switch c.Identd.Ident {
	case "":
		c.Identd.Ident = "username"
	case "username", "id":
	default:
		return nil, fmt.Errorf(`identd.ident must be "username" or "id", got %q`, c.Identd.Ident)
	}
	if !c.Public.Enabled && !c.Private.Enabled {
		return nil, fmt.Errorf("[public] and [private] are both disabled: nothing to serve")
	}
	for name, d := range map[string]Duration{"remove_never_used": c.Private.RemoveNeverUsed, "remove_inactive": c.Private.RemoveInactive} {
		if d.Duration != 0 && d.Duration < 24*time.Hour { // a typo would delete everyone
			return nil, fmt.Errorf(`private.%s must be at least a day, e.g. "30d" (or "0" = off)`, name)
		}
	}
	if c.Public.UploadTTL.Duration <= 0 || c.Public.UploadQuotaMB <= 0 || c.Public.PasteMaxKB <= 0 { // 0 was fine with uploads = false
		c.Public.Pastes = false
	}
	if c.Public.Enabled && c.Public.Uploads {
		if c.Public.UploadTTL.Duration <= 0 {
			return nil, fmt.Errorf("public.upload_ttl must be more than 0 when guest uploads are on (files would never expire)")
		}
		if c.Public.UploadMaxMB <= 0 || c.Public.UploadQuotaMB <= 0 {
			return nil, fmt.Errorf("public.upload_max_mb and public.upload_quota_mb must be more than 0 when guest uploads are on (set uploads = false instead)")
		}
	}
	if c.Public.Enabled {
		if len(c.Public.Networks) == 0 {
			return nil, fmt.Errorf("[public] is enabled but no [[public.networks]] is listed")
		}
		if c.Public.Ident == "" {
			c.Public.Ident = "hash"
		}
		if !guestIdentRe.MatchString(c.Public.Ident) {
			return nil, fmt.Errorf(`public.ident must be "hash" or a word of up to 10 letters, digits, - and _, got %q`, c.Public.Ident)
		}
		if userIdentRe.MatchString(c.Public.Ident) {
			return nil, fmt.Errorf("public.ident can't be %q: it looks like a LoungeChat or IRCCloud user's ident, which avatars are found by", c.Public.Ident)
		}
		if c.Public.RelayMaxPerIP <= 0 {
			return nil, fmt.Errorf("public.relay_max_per_ip must be more than 0")
		}
		for i := range c.Public.Networks {
			if err := c.checkPublicNetwork(i); err != nil {
				return nil, fmt.Errorf("public.networks #%d: %w", i+1, err)
			}
			if n := c.Public.Networks[i]; c.Public.Ident != "hash" && c.GuestWord(n.Host) == "" {
				log.Printf("public.networks #%d (%s): guests keep the ident made from their IP: with shared_ip and no [[webirc]] block, ops have nothing else to ban one guest by", i+1, n.Host)
			}
		}
	}
	if c.Networks.Lock && len(c.Networks.Allowed) == 0 {
		return nil, fmt.Errorf("networks.lock is on but no [[networks.allowed]] is listed")
	}
	for i, a := range c.Networks.Allowed {
		if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Host) == "" {
			return nil, fmt.Errorf("networks.allowed #%d needs a name and a host", i+1)
		}
		if a.Port == 0 {
			c.Networks.Allowed[i].Port = map[bool]int{true: 6697, false: 6667}[a.TLS]
		}
	}
	if c.Requests.AskAgain.Duration < 0 {
		return nil, fmt.Errorf(`requests.ask_again can't be negative`)
	}
	if r := c.Requests; r.Account != "" {
		if u, err := url.Parse(r.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.ContainsAny(r.URL, " ?#") {
			return nil, fmt.Errorf(`requests.url %q must be this server's address, e.g. "https://chat.example.org"`, r.URL)
		}
		for key, list := range map[string]Places{"channels": r.Channels, "staff_channel": r.StaffChannel} {
			for _, p := range list {
				if _, _, ok := SplitPlace(p); !ok {
					return nil, fmt.Errorf(`requests.%s: %q must be the network's name and a channel, e.g. "Libera.Chat/#chat"`, key, p)
				}
			}
		}
	}
	if err := c.Radio.check(); err != nil {
		return nil, err
	}
	if a := strings.TrimSpace(c.Branding.NameAccent); !strings.Contains(c.Branding.Name, a) {
		return nil, fmt.Errorf("branding.name_accent %q isn't part of branding.name %q (capitals matter)", a, c.Branding.Name)
	}
	if l := c.Branding.DefaultLayout; l != "" && l != "extended" && l != "compact" {
		return nil, fmt.Errorf(`branding.default_layout %q: must be "extended" or "compact"`, l)
	}
	if th := c.Branding.DefaultTheme; th != "" && !slices.Contains(Themes, th) {
		return nil, fmt.Errorf("branding.default_theme %q: must be one of %s", th, strings.Join(Themes, ", "))
	}
	return c, nil
}

// Radio is the player in the sidebar, for accounts and guests.
type Radio struct {
	Enabled bool `toml:"enabled"`
	// Volume (0 to 1) until people pick their own.
	Volume   float64   `toml:"volume"`
	Stations []Station `toml:"station"`
}

// Station is one radio. Browsers play Stream themselves; the server asks
// NowPlaying for the song.
type Station struct {
	Name       string `toml:"name"`
	Stream     string `toml:"stream"`
	NowPlaying string `toml:"now_playing"`
	// Channels are links under the player.
	Channels []string `toml:"channels"`
}

func (r Radio) check() error {
	if r.Volume < 0 || r.Volume > 1 {
		return fmt.Errorf("radio.volume %v: must be between 0 and 1", r.Volume)
	}
	if r.Enabled && len(r.Stations) == 0 {
		return fmt.Errorf("[radio] is enabled but no [[radio.station]] is listed")
	}
	for i, s := range r.Stations {
		if strings.TrimSpace(s.Name) == "" {
			return fmt.Errorf("radio.station #%d needs a name", i+1)
		}
		for key, v := range map[string]string{"stream": s.Stream, "now_playing": s.NowPlaying} {
			if v == "" && key == "now_playing" {
				continue
			}
			if u, err := url.Parse(v); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("radio.station %q: %s %q must be an http:// or https:// address", s.Name, key, v)
			}
		}
		for _, ch := range s.Channels {
			if ch == "" || !strings.ContainsAny(ch[:1], "#&!+") || strings.ContainsAny(ch, " ,\r\n") {
				return fmt.Errorf("radio.station %q: channels: %q isn't a channel, e.g. \"#radio\"", s.Name, ch)
			}
		}
	}
	return nil
}

// Branding replaces LoungeChat's name and pictures in the web interface.
type Branding struct {
	Name       string `toml:"name"`        // page title, login, sidebar, installed app
	NameAccent string `toml:"name_accent"` // the part of name shown in the accent colour
	Logo       string `toml:"logo"`        // image file shown before the name (login + sidebar)
	Icon       string `toml:"icon"`        // square image: favicon, app icon, notifications
	StatusIcon string `toml:"status_icon"` // white symbol, transparent PNG: Android's status bar
	LoginText  string `toml:"login_text"`  // short text under the login form
	ThemeColor string `toml:"theme_color"` // browser/app bar colour, e.g. "#2b3a46"
	// DefaultTheme is what people see until they pick a theme ("" = auto).
	DefaultTheme string `toml:"default_theme"`
	// DefaultLayout: the same for the message layout ("" = extended).
	DefaultLayout string `toml:"default_layout"`
	// What others on IRC see when a user who has no message of their own
	// leaves a network or a channel ("" = the name; no reason).
	QuitMessage string `toml:"quit_message"`
	PartMessage string `toml:"part_message"`
	// WelcomeMessage greets IRC apps that attach ("" = "Welcome to <name>…");
	// {name}, {network} and {nick} are filled in.
	WelcomeMessage string `toml:"welcome_message"`
}

// DisplayName is the configured name, or LoungeChat.
func (b Branding) DisplayName() string {
	if n := strings.TrimSpace(b.Name); n != "" {
		return n
	}
	return "LoungeChat"
}

// Themes are the values of default_theme: the ids in web/src/theme.jsx.
var Themes = []string{"auto", "lounge", "lounge-dark", "light", "dark", "teal", "cloud", "cloud-dawn", "cloud-ash", "cloud-dusk",
	"cloud-emerald", "cloud-orchid", "cloud-rust", "cloud-sand", "cloud-tropic"}

// Retention: how long chat history is kept. Uploads have their own TTL.
type Retention struct {
	// Messages older than this are deleted (0 = keep forever).
	Messages Duration `toml:"messages"`
	// The newest KeepLines lines of every buffer are kept regardless of age,
	// so quiet channels don't end up empty.
	KeepLines int `toml:"keep_lines"`
	// How often old messages are deleted (default 12h; under a minute
	// counts as the default). Upload records and avatar files are checked
	// hourly whatever this is.
	Interval Duration `toml:"interval"`
}

// RetentionDefaultInterval is used when [retention] interval isn't set.
const RetentionDefaultInterval = 12 * time.Hour

// MessageInterval is how often old messages are deleted.
func (r Retention) MessageInterval() time.Duration {
	if r.Interval.Duration < time.Minute {
		return RetentionDefaultInterval
	}
	return r.Interval.Duration
}

// Requests configures !request.
type Requests struct {
	Account      string   `toml:"account"`       // the LoungeChat account that answers on IRC ("" = off)
	URL          string   `toml:"url"`           // this server's address, for the invite links
	StaffChannel Places   `toml:"staff_channel"` // told about requests; one or a list ("" = none)
	Channels     Places   `toml:"channels"`      // the only places for !request (none = everywhere)
	Memo         bool     `toml:"memo"`          // send a memo with MemoServ to people who aren't there for the answer
	AskAgain     Duration `toml:"ask_again"`     // how long after a denial (default 30 days; 0 = right away)
}

// Places are channels as "Network/#channel": one text, or a list.
type Places []string

func (p *Places) UnmarshalTOML(v any) error {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	*p = nil
	for _, x := range list {
		s, ok := x.(string)
		if !ok {
			return fmt.Errorf(`must be a text like "Libera.Chat/#chat", or a list of them`)
		}
		if s != "" {
			*p = append(*p, s)
		}
	}
	return nil
}

// SplitPlace splits "Network/#channel".
func SplitPlace(s string) (network, channel string, ok bool) {
	i := strings.LastIndex(s, "/")
	if i < 1 || i+2 > len(s)-1 || !strings.ContainsRune("#&", rune(s[i+1])) || strings.ContainsAny(s[i:], " ,:\r\n\x00\a") {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// Logs: plain-text copies of every account's chat, on the server's disk
// (like TheLounge's "text" message storage). History still comes from the
// database.
type Logs struct {
	Text bool   `toml:"text"`
	Dir  string `toml:"dir"`
}

type Upstream struct {
	// UserIP lists CIDR pools (at most one per address family). Each user's
	// connections leave from base+userID, unless an admin set an address.
	UserIP []string `toml:"user_ip"`
	// Freebind lets LoungeChat bind pool addresses that aren't configured on
	// an interface (IP_FREEBIND). Otherwise route the prefix locally:
	//   ip -6 route add local 2001:db8::/64 dev lo
	Freebind bool `toml:"freebind"`
	// AllowPrivate lets users connect networks on loopback/LAN/link-local
	// addresses. Off by default: otherwise any user could make the server
	// talk to internal services (Redis, SMTP, cloud metadata…).
	AllowPrivate bool `toml:"allow_private"`
	// StrictPools (the default): with pools, refuse an address family they
	// don't cover instead of using the server's own address.
	StrictPools bool `toml:"strict_pools"`
	// PingInterval: after this long without a line from the server,
	// LoungeChat sends PING; no answer within the same time = disconnect.
	PingInterval Duration `toml:"ping_interval"`
}

// Plugin is installed by the admin; each user opts in in Settings → Plugins.
type Plugin struct {
	Name    string   `toml:"name"`
	Command []string `toml:"command"` // argv, e.g. ["python3", "/opt/lc-plugins/dice.py"]
	Dir     string   `toml:"dir"`     // working directory (optional)
	// Scopes the admin grants; the plugin gets the intersection with what it
	// asks for. events raw commands send print filter_in filter_out storage http
	Scopes []string `toml:"scopes"`
	// DefaultOn enables the plugin for users who never touched it.
	DefaultOn bool `toml:"default_on"`
	// Global plugins are on for every user and can't be turned off by them
	// (third-party uploads, avatars, network-wide policy…).
	Global bool `toml:"global"`
	// Config is passed to the plugin as is (API keys and such).
	Config map[string]any `toml:"config"`
	// Env adds environment variables (the plugin gets a minimal environment).
	Env map[string]string `toml:"env"`
}

type Listener struct {
	// Listen is a plain-text address (e.g. "127.0.0.1:6667"); empty = off.
	Listen string `toml:"listen"`
	// ListenTLS is a TLS address (e.g. ":6697"); needs TLSCert/TLSKey.
	// The files are re-read when they change, so certbot renewals just work.
	ListenTLS string `toml:"listen_tls"`
	TLSCert   string `toml:"tls_cert"`
	TLSKey    string `toml:"tls_key"`
	// STS announces IRCv3 Strict Transport Security: clients then only use
	// TLS, for this long after each connection. "0s" takes it back; not set =
	// not announced. STSPort is the TLS port clients reach, if it isn't
	// ListenTLS's (port forwarding).
	STS     *Duration `toml:"sts"`
	STSPort int       `toml:"sts_port"`
}

type Identd struct {
	Enabled bool `toml:"enabled"`
	// Listen is where queries arrive; e.g. "127.0.0.1:1133" with oidentd's
	// "force forward 127.0.0.1 1133", or ":113" to run standalone (needs
	// CAP_NET_BIND_SERVICE).
	Listen string `toml:"listen"`
	// Ident is what users connect with: "username" (default) or "id", which
	// sends lc<user id> so other LoungeChat users can find the avatar at
	// /avatar-redirect/<id>, like IRCCloud's uid<n>.
	Ident string `toml:"ident"`
}

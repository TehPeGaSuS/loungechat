package core

import (
	"context"
	"errors"
	"fmt"
	"loungechat/internal/i18n"
	"strconv"
	"strings"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/store"
)

// Ignore list. Lines from ignored senders are stored like any other, but
// flagged with the mask that matched (messages.ignored): they don't count
// as unread, never highlight or notify, and the web client hides them
// behind an "N ignored messages · Show" marker. Removing an ignore only
// affects new lines.

// normMask turns "nick" into "nick!*@*" and "user@host" into "*!user@host".
func normMask(m string) string {
	m = strings.TrimSpace(m)
	switch {
	case strings.Contains(m, "!"):
		if !strings.Contains(m, "@") {
			m += "@*"
		}
	case strings.Contains(m, "@"):
		m = "*!" + m
	default:
		m += "!*@*"
	}
	return m
}

// maskMatch is an IRC glob: only * and ? are special (no character
// classes, "/" is an ordinary character), case-insensitive.
func maskMatch(mask, full string) bool {
	p, s := []rune(fold(mask)), []rune(fold(full))
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == s[si]):
			pi++
			si++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// loadIgnores caches the network's rules. Caller holds n.mu.
func (n *NetConn) loadIgnores() {
	if n.ignLoaded {
		return
	}
	list, err := n.u.m.store.Ignores(context.Background(), n.cfg.ID)
	if err == nil {
		n.ignores, n.ignLoaded = list, true
	}
}

// ignoredBy returns the mask that ignores this sender in target ("" for a
// network-wide event like QUIT), or "". Caller holds n.mu.
func (n *NetConn) ignoredBy(nick, userhost, target string) string {
	if nick == "" || strings.Contains(nick, ".") || fold(nick) == fold(n.nick) {
		return ""
	}
	n.loadIgnores()
	if userhost == "" {
		userhost = n.hosts[fold(nick)]
	}
	if userhost == "" {
		userhost = "*@*"
	}
	full := nick + "!" + userhost
	now := time.Now().UnixMilli()
	for _, ig := range n.ignores {
		if ig.Expires > 0 && ig.Expires < now {
			continue
		}
		if ig.Channels != "" {
			if target == "" || !n.isChannel(target) {
				continue
			}
			hit := false
			for _, c := range strings.Fields(ig.Channels) {
				if fold(c) == fold(target) {
					hit = true
				}
			}
			if !hit {
				continue
			}
		}
		if maskMatch(ig.Mask, full) {
			return ig.Mask
		}
	}
	return ""
}

// noteHost remembers user@host for nick (for masks and nick-menu ignores).
// Caller holds n.mu.
func (n *NetConn) noteHost(p *irc.Prefix) {
	if p == nil || p.User == "" || p.Host == "" || p.Name == "" {
		return
	}
	if len(n.hosts) > 50000 {
		clear(n.hosts) // huge, long-lived connection: start over
	}
	if uh := p.User + "@" + p.Host; n.hosts[fold(p.Name)] != uh {
		n.hosts[strings.Clone(fold(p.Name))] = uh
	}
	delete(n.kicked, fold(p.Name)) // here again
	n.cloudSeen(p.Name, p.User)
}

// suggestMask builds *!*@host for a known nick, nick!*@* otherwise.
func (n *NetConn) suggestMask(nick string) string {
	if uh := n.knownHost(nick); uh != "" {
		_, host, _ := strings.Cut(uh, "@")
		return "*!*@" + host
	}
	return nick + "!*@*"
}

// parseDuration accepts 30m, 2h, 1d, 1w (and Go durations); "" = forever.
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "0" || s == "never" || s == "forever" {
		return 0, nil
	}
	if n, err := strconv.Atoi(strings.TrimRight(s, "dw")); err == nil && n > 0 {
		switch {
		case strings.HasSuffix(s, "d"):
			return time.Duration(n) * 24 * time.Hour, nil
		case strings.HasSuffix(s, "w"):
			return time.Duration(n) * 7 * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%q isn't a duration (try 30m, 2h, 1d, 1w)", s)
	}
	return d, nil
}

// AddIgnore adds a rule; target may be a nick (masked from its known host)
// or a mask.
func (u *UserState) AddIgnore(networkID int64, target, duration, channels, note string) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	target = strings.TrimSpace(target)
	if target == "" || strings.ContainsAny(target, " \t") {
		return errors.New(i18n.T("give a nick or a nick!user@host mask"))
	}
	mask := target
	if !strings.ContainsAny(target, "!@*?") {
		mask = n.suggestMask(target)
	}
	mask = normMask(mask)
	if mask == "*!*@*" {
		return errors.New(i18n.T("that would ignore everyone"))
	}
	d, err := parseDuration(duration)
	if err != nil {
		return err
	}
	ig := store.Ignore{NetworkID: networkID, Mask: mask, Channels: strings.Join(strings.Fields(strings.ReplaceAll(channels, ",", " ")), " "), Note: strings.TrimSpace(note)}
	if d > 0 {
		ig.Expires = time.Now().Add(d).UnixMilli()
	}
	if err := u.m.store.AddIgnore(context.Background(), &ig); err != nil {
		return err
	}
	n.mu.Lock()
	n.ignLoaded = false
	n.refreshQueryIgnores()
	n.mu.Unlock()
	switch {
	case ig.Channels == "" && d > 0:
		n.statusL("Ignoring {mask} everywhere on {network} for {duration}", "mask", mask, "network", n.cfg.Name, "duration", duration)
	case ig.Channels == "":
		n.statusL("Ignoring {mask} everywhere on {network}", "mask", mask, "network", n.cfg.Name)
	case d > 0:
		n.statusL("Ignoring {mask} in {channels} for {duration}", "mask", mask, "channels", ig.Channels, "duration", duration)
	default:
		n.statusL("Ignoring {mask} in {channels}", "mask", mask, "channels", ig.Channels)
	}
	return nil
}

// RemoveIgnore removes a rule by id, or by mask/nick when id is 0.
func (u *UserState) RemoveIgnore(networkID, id int64, maskOrNick string) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	list, err := u.m.store.Ignores(context.Background(), networkID)
	if err != nil {
		return err
	}
	removed := 0
	for i, ig := range list {
		hit := ig.ID == id
		if id == 0 && maskOrNick != "" {
			want := maskOrNick
			if num, err := strconv.Atoi(want); err == nil {
				hit = num == i+1 // "/unignore 2": the number shown by /ignore
			} else {
				hit = fold(ig.Mask) == fold(normMask(want)) || maskMatch(ig.Mask, want+"!"+n.hostOf(want))
			}
		}
		if hit {
			if err := u.m.store.DeleteIgnore(context.Background(), networkID, ig.ID); err != nil {
				return err
			}
			removed++
			n.statusL("No longer ignoring {mask}", "mask", ig.Mask)
		}
	}
	if removed == 0 {
		return errors.New(i18n.T("no matching ignore"))
	}
	n.mu.Lock()
	n.ignLoaded = false
	n.refreshQueryIgnores()
	n.mu.Unlock()
	return nil
}

func (n *NetConn) hostOf(nick string) string {
	if uh := n.knownHost(nick); uh != "" {
		return uh
	}
	return "*@*"
}

// IgnoreList returns the rules (expired ones are dropped on the way).
func (u *UserState) IgnoreList(networkID int64) (*Event, error) {
	if u.net(networkID) == nil {
		return nil, errors.New(i18n.T("no such network"))
	}
	ctx := context.Background()
	list, err := u.m.store.Ignores(ctx, networkID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	keep := []store.Ignore{}
	for _, ig := range list {
		if ig.Expires > 0 && ig.Expires < now {
			u.m.store.DeleteIgnore(ctx, networkID, ig.ID)
			continue
		}
		keep = append(keep, ig)
	}
	return &Event{Type: "ignore_list", NetworkID: networkID, Ignores: keep}, nil
}

// ignoreCmd implements /ignore [nick|mask [duration] [#chan,...]] and /unignore.
func (n *NetConn) ignoreCmd(add bool, args string) error {
	f := strings.Fields(args)
	if !add {
		if len(f) == 0 {
			return errors.New(i18n.T("usage: /unignore <nick|mask|number>"))
		}
		return n.u.RemoveIgnore(n.cfg.ID, 0, f[0])
	}
	if len(f) == 0 {
		ev, err := n.u.IgnoreList(n.cfg.ID)
		if err != nil {
			return err
		}
		if len(ev.Ignores) == 0 {
			n.statusL("Nobody is ignored on {network}", "network", n.cfg.Name)
		}
		for i, ig := range ev.Ignores {
			// the note is the user's own text, kept as a value
			kv := []string{"n", strconv.Itoa(i + 1), "mask", ig.Mask, "channels", ig.Channels,
				"until", time.UnixMilli(ig.Expires).Format("2006-01-02 15:04"), "note", ig.Note}
			var m *store.Message
			switch ch, ex, no := ig.Channels != "", ig.Expires > 0, ig.Note != ""; {
			case ch && ex && no:
				m = msgL("status", "{n}. {mask} in {channels} until {until} ({note})", kv...)
			case ch && ex:
				m = msgL("status", "{n}. {mask} in {channels} until {until}", kv...)
			case ch && no:
				m = msgL("status", "{n}. {mask} in {channels} ({note})", kv...)
			case ch:
				m = msgL("status", "{n}. {mask} in {channels}", kv...)
			case ex && no:
				m = msgL("status", "{n}. {mask} until {until} ({note})", kv...)
			case ex:
				m = msgL("status", "{n}. {mask} until {until}", kv...)
			case no:
				m = msgL("status", "{n}. {mask} ({note})", kv...)
			default:
				m = msgL("status", "{n}. {mask}", kv...)
			}
			n.mu.Lock()
			n.addMsg(n.buffers["*"], m)
			n.mu.Unlock()
		}
		return nil
	}
	dur, chans := "", ""
	for _, x := range f[1:] {
		if n.isChannel(strings.Split(x, ",")[0]) {
			chans = x
		} else {
			dur = x
		}
	}
	return n.u.AddIgnore(n.cfg.ID, f[0], dur, chans, "")
}

// refreshQueryIgnores re-sends private chats so their "ignored" mark follows
// the rules. Caller holds n.mu.
func (n *NetConn) refreshQueryIgnores() {
	for _, b := range n.buffers {
		if b.Kind == "query" {
			n.u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: n.bufferInfo(b)})
		}
	}
}

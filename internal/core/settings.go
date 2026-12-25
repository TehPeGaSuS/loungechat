package core

import (
	"context"
	"encoding/json"
	"log"
	"loungechat/internal/config"
	"regexp"
	"strings"
	"time"
)

// ServerSettings are the per-user settings the server itself acts on. The
// full settings blob (appearance etc.) is stored opaquely for sync.
type ServerSettings struct {
	Highlights          string `json:"highlights"`           // comma-separated extra words
	HighlightExceptions string `json:"highlightExceptions"`  // words that suppress a highlight
	HighlightNicks      string `json:"highlightIgnoreNicks"` // nicks or masks that never highlight in channels
	AutoAway            *bool  `json:"autoAway"`             // set /away when no client is attached (default off)
	AwayMessage         string `json:"awayMessage"`          // the away reason
	WhoisOutput         string `json:"whoisOutput"`          // popup (default), query or server
	PartMessage         string `json:"partMessage"`          // reason for /part and Leave without one
	QuitMessage         string `json:"quitMessage"`          // reason for /quit, removing a network, shutdown
	// third-party upload host chosen in Settings ("" = built-in)
	UploadProvider string            `json:"uploadProvider"`
	UploadExpiry   string            `json:"uploadExpiry"`
	UploadOptions  map[string]string `json:"uploadOptions"`
}

// UploadPrefs returns the user's upload host choice.
func (u *UserState) UploadPrefs() (provider, expiry string, opts map[string]string) {
	var ss ServerSettings
	json.Unmarshal(u.SettingsJSON(), &ss)
	return ss.UploadProvider, ss.UploadExpiry, ss.UploadOptions
}

// oneLine trims a user-set reason and keeps it on one IRC line.
func oneLine(s string) string {
	s = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(s))
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "")
	}
	return s
}

// partCmd is "PART #chan", with the reason given or else the user's part
// message.
func (u *UserState) partCmd(channel, reason string) string {
	if reason == "" {
		u.mu.Lock()
		reason = u.rules.partMsg
		u.mu.Unlock()
	}
	if reason == "" {
		reason = oneLine(u.branding().PartMessage)
	}
	if reason == "" {
		return "PART " + channel
	}
	return "PART " + channel + " :" + reason
}

func (u *UserState) branding() config.Branding {
	if u.m == nil || u.m.cfg == nil {
		return config.Branding{}
	}
	return u.m.cfg.Now().Branding
}

// quitReason is the user's quit message, or the server's, or else def,
// where {name} is the configured name.
func (u *UserState) quitReason(def string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.rules.quitMsg != "" {
		return u.rules.quitMsg
	}
	b := u.branding()
	if s := oneLine(b.QuitMessage); s != "" {
		return s
	}
	return strings.ReplaceAll(def, "{name}", oneLine(b.DisplayName()))
}

// wordsRegexp builds a case-insensitive whole-word matcher for a
// comma-separated list, or nil when empty.
func wordsRegexp(list string) *regexp.Regexp {
	var parts []string
	for _, w := range strings.Split(list, ",") {
		if w = strings.TrimSpace(w); w != "" {
			parts = append(parts, regexp.QuoteMeta(w))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return regexp.MustCompile(`(?i)(?:^|[^\pL\pN_])(?:` + strings.Join(parts, "|") + `)(?:$|[^\pL\pN_])`)
}

// nickMasks turns a list of nicks or masks (commas or spaces) into masks.
func nickMasks(list string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		out = append(out, normMask(w))
	}
	return out
}

type highlightRules struct {
	extra, except *regexp.Regexp
	nicks         []string // masks whose channel messages never highlight
	away          string
	whois         string // popup, query or server
	partMsg       string // PartMessage
	quitMsg       string // QuitMessage
}

// SettingsJSON returns the stored settings blob ("{}" if none).
func (u *UserState) SettingsJSON() json.RawMessage {
	v, err := u.m.store.Settings(context.Background(), u.User.ID)
	if err != nil || v == "" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(v)
}

// SetSettings stores the blob, applies the server-side parts and tells
// the user's other browsers (settings sync).
func (u *UserState) SetSettings(raw json.RawMessage) error {
	var ss ServerSettings
	if err := json.Unmarshal(raw, &ss); err != nil {
		return err
	}
	if err := u.m.store.SetSettings(context.Background(), u.User.ID, string(raw)); err != nil {
		return err
	}
	u.applySettings(ss)
	u.broadcast(Event{Type: "settings", Settings: raw})
	return nil
}

func (u *UserState) loadSettings() {
	var ss ServerSettings
	if err := json.Unmarshal(u.SettingsJSON(), &ss); err != nil {
		log.Printf("settings for %s: %v", u.User.Username, err)
	}
	u.applySettings(ss)
}

func (u *UserState) applySettings(ss ServerSettings) {
	away := ""
	msg := strings.TrimSpace(ss.AwayMessage)
	// before the switch existed, a non-empty message meant "on"
	if (ss.AutoAway != nil && *ss.AutoAway) || (ss.AutoAway == nil && msg != "") {
		away = msg
		if away == "" {
			away = "Away"
		}
	}
	u.mu.Lock()
	old := u.rules.away
	u.rules = highlightRules{extra: wordsRegexp(ss.Highlights), except: wordsRegexp(ss.HighlightExceptions), nicks: nickMasks(ss.HighlightNicks), away: away, whois: ss.WhoisOutput, partMsg: oneLine(ss.PartMessage), quitMsg: oneLine(ss.QuitMessage)}
	u.mu.Unlock()
	switch {
	case old != "" && away == "":
		go u.clearAway() // switched off: don't leave anyone marked away
	case away != old:
		go func() { // a new message: send it again where we're away
			u.awayMu.Lock()
			u.awaySet = nil
			u.awayMu.Unlock()
			u.updateAway()
		}()
	}
}

func (u *UserState) highlightRules() highlightRules {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.rules
}

// updateAway sets or clears /away on every network depending on whether
// any browser is attached (TheLounge's awayMessage behaviour).
func (u *UserState) updateAway() {
	u.awayMu.Lock() // read the state and send in one go, in order
	defer u.awayMu.Unlock()
	u.mu.Lock()
	attached := len(u.clients)+u.ircN > 0
	msg := u.rules.away
	u.mu.Unlock()
	if msg == "" {
		return
	}
	for _, n := range u.netList() {
		n.mu.Lock()
		connected := n.connected
		n.mu.Unlock()
		if !connected {
			continue
		}
		if attached {
			if u.awaySet[n] { // only undo our own away, not one set with /away
				n.send("AWAY")
				delete(u.awaySet, n)
			}
		} else if !u.awaySet[n] {
			n.send("AWAY :" + msg)
			if u.awaySet == nil {
				u.awaySet = map[*NetConn]bool{}
			}
			u.awaySet[n] = true
		}
	}
}

// awayGrace: how long nobody may be attached before auto-away. Covers a
// LoungeChat restart (networks reconnect before the browsers do) and a tab
// reloading, which used to show others "away" then "back" seconds apart.
var awayGrace = 60 * time.Second

// awaySoon sets auto-away after awayGrace if still nobody is attached.
func (u *UserState) awaySoon() {
	u.mu.Lock()
	if u.awayT != nil {
		u.awayT.Stop()
	}
	u.awayT = time.AfterFunc(awayGrace, u.updateAway)
	u.mu.Unlock()
}

// awayForgetNet: a network reconnected, so the server no longer has us away.
func (u *UserState) awayForgetNet(n *NetConn) {
	u.awayMu.Lock()
	delete(u.awaySet, n)
	u.awayMu.Unlock()
}

func (u *UserState) hasClients() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.clients)+u.ircN > 0
}

// ircClient counts listener clients; the first one in or the last one out
// flips auto-away. Safe to call with a network lock held.
func (u *UserState) ircClient(delta int) {
	u.mu.Lock()
	before := len(u.clients)+u.ircN > 0
	u.ircN += delta
	after := len(u.clients)+u.ircN > 0
	if before && !after {
		u.alone = time.Now()
	}
	u.mu.Unlock()
	if before != after {
		if after {
			go u.updateAway()
		} else {
			u.awaySoon()
		}
	}
}

func (u *UserState) clearAway() {
	u.awayMu.Lock()
	defer u.awayMu.Unlock()
	u.awaySet = nil
	for _, n := range u.netList() {
		n.mu.Lock()
		connected := n.connected
		n.mu.Unlock()
		if connected {
			n.send("AWAY")
		}
	}
}

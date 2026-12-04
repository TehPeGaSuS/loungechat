package core

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"strings"
)

// ServerSettings are the per-user settings the server itself acts on. The
// full settings blob (appearance etc.) is stored opaquely for sync.
type ServerSettings struct {
	Highlights          string `json:"highlights"`          // comma-separated extra words
	HighlightExceptions string `json:"highlightExceptions"` // words that suppress a highlight
	AwayMessage         string `json:"awayMessage"`         // set /away when no browser is attached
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

type highlightRules struct {
	extra, except *regexp.Regexp
	away          string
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
	u.mu.Lock()
	u.rules = highlightRules{extra: wordsRegexp(ss.Highlights), except: wordsRegexp(ss.HighlightExceptions), away: strings.TrimSpace(ss.AwayMessage)}
	u.mu.Unlock()
}

func (u *UserState) highlightRules() highlightRules {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.rules
}

// updateAway sets or clears /away on every network depending on whether
// any browser is attached (TheLounge's awayMessage behaviour).
func (u *UserState) updateAway() {
	u.mu.Lock()
	attached := len(u.clients) > 0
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
			n.send("AWAY")
		} else {
			n.send("AWAY :" + msg)
		}
	}
}

func (u *UserState) hasClients() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.clients) > 0
}

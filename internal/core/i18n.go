package core

import (
	"encoding/json"
	"strings"

	"loungechat/internal/store"
)

// LoungeChat's own lines (status, errors) are stored in English and as a
// translation key plus values, so each browser shows them in its language.
// Only our wording is translated: anything from the IRC server (a quit
// reason, an error text) goes in as a value and stays as sent.
//
//	n.statusL("Connecting to {host}…", "host", cfg.Host)

// tr fills {name} placeholders in key with the given name/value pairs and
// returns the English text plus the JSON for messages.i18n.
func tr(key string, kv ...string) (text, i18n string) {
	vals := map[string]string{}
	pairs := make([]string, 0, len(kv))
	for i := 0; i+1 < len(kv); i += 2 {
		vals[kv[i]] = kv[i+1]
		pairs = append(pairs, "{"+kv[i]+"}", kv[i+1])
	}
	text = strings.NewReplacer(pairs...).Replace(key)
	b, _ := json.Marshal([]any{key, vals})
	return text, string(b)
}

// msgL builds a message of the given type from a translation key.
func msgL(typ, key string, kv ...string) *store.Message {
	text, i18n := tr(key, kv...)
	return &store.Message{Type: typ, Text: text, I18n: i18n}
}

// statusL is status() with a translation key.
func (n *NetConn) statusL(key string, kv ...string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.addMsg(n.buffers["*"], msgL("status", key, kv...))
}

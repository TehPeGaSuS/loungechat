package core

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"gopkg.in/irc.v4"
)

// Encodings a network can fall back to for lines that aren't UTF-8 (old
// clients sending their local code page). "" is Windows-1252.
var Encodings = map[string]*charmap.Charmap{
	"windows-1252": charmap.Windows1252, // Western European
	"windows-1250": charmap.Windows1250, // Central European
	"windows-1251": charmap.Windows1251, // Cyrillic
	"koi8-r":       charmap.KOI8R,       // Cyrillic (KOI8-R)
	"windows-1253": charmap.Windows1253, // Greek
	"windows-1254": charmap.Windows1254, // Turkish
	"windows-1255": charmap.Windows1255, // Hebrew
	"windows-1256": charmap.Windows1256, // Arabic
	"windows-1257": charmap.Windows1257, // Baltic
	"windows-1258": charmap.Windows1258, // Vietnamese
	"iso-8859-15":  charmap.ISO8859_15,  // Western European with €
}

func charmapFor(name string) *charmap.Charmap {
	if cm, ok := Encodings[name]; ok {
		return cm
	}
	return charmap.Windows1252
}

// fixUTF8 decodes s with cm when it isn't valid UTF-8 (best effort: valid
// UTF-8 is always kept as it is).
func fixUTF8(s string, cm *charmap.Charmap) string {
	if utf8.ValidString(s) {
		return s
	}
	if out, err := cm.NewDecoder().String(s); err == nil {
		return out
	}
	return strings.ToValidUTF8(s, "�")
}

// decodeMsg repairs every non-UTF-8 field of an incoming message.
func decodeMsg(m *irc.Message, cm *charmap.Charmap) {
	if m.Prefix != nil {
		m.Prefix.Name, m.Prefix.User, m.Prefix.Host = fixUTF8(m.Prefix.Name, cm), fixUTF8(m.Prefix.User, cm), fixUTF8(m.Prefix.Host, cm)
	}
	for i, p := range m.Params {
		m.Params[i] = fixUTF8(p, cm)
	}
	for k, v := range m.Tags {
		m.Tags[k] = fixUTF8(v, cm)
	}
}

// encodeOut turns an outgoing UTF-8 line into cm; characters it can't
// represent become "?".
func encodeOut(p []byte, cm *charmap.Charmap) []byte {
	out := make([]byte, 0, len(p))
	for _, r := range string(p) {
		if b, ok := cm.EncodeRune(r); ok {
			out = append(out, b)
		} else {
			out = append(out, '?')
		}
	}
	return out
}

type encCfg struct {
	cm  *charmap.Charmap
	out bool
}

// setEnc records the network's encoding settings for the reader and writer
// (lock-free: writes happen with n.mu held).
func (n *NetConn) setEnc(name string, out bool) {
	n.enc.Store(&encCfg{cm: charmapFor(name), out: out && !n.utf8Only})
}

// setUTF8Only follows ISUPPORT UTF8ONLY: nothing but UTF-8 may be sent,
// whatever the network's settings say. Caller holds n.mu.
func (n *NetConn) setUTF8Only(on bool) {
	n.utf8Only = on
	n.setEnc(n.cfg.Encoding, n.cfg.EncodeOut)
}

func (n *NetConn) charmap() *charmap.Charmap {
	if e := n.enc.Load(); e != nil {
		return e.cm
	}
	return charmap.Windows1252
}

// encodeTap sends in the network's encoding when the user asked for it.
type encodeTap struct {
	transport
	n *NetConn
}

func (t encodeTap) Write(p []byte) (int, error) {
	e := t.n.enc.Load()
	if e == nil || !e.out {
		return t.transport.Write(p)
	}
	if _, err := t.transport.Write(encodeOut(p, e.cm)); err != nil {
		return 0, err
	}
	return len(p), nil
}

package core

import (
	"testing"

	"golang.org/x/text/encoding/charmap"
	"gopkg.in/irc.v4"
)

func TestDecodeMsg(t *testing.T) {
	m := irc.MustParseMessage(":Guvenlik!g@h PRIVMSG #k :Koragg, g\xfcvenlik taramas\xfdndan ge\xe7iyorsunuz")
	decodeMsg(m, charmap.Windows1254)
	if got, want := m.Trailing(), "Koragg, güvenlik taramasından geçiyorsunuz"; got != want {
		t.Errorf("1254: %q, want %q", got, want)
	}
	m = irc.MustParseMessage(":a!b@c PRIVMSG #k :já UTF-8 ş")
	decodeMsg(m, charmap.Windows1254)
	if got := m.Trailing(); got != "já UTF-8 ş" {
		t.Errorf("valid UTF-8 changed: %q", got)
	}
	m = irc.MustParseMessage(":Ba\xfeakk!x@y JOIN #k")
	decodeMsg(m, charmapFor(""))
	if got := m.Prefix.Name; got != "Baþakk" {
		t.Errorf("default 1252 nick: %q", got)
	}
	if got := string(encodeOut([]byte("PRIVMSG #k :Başak 🙂\r\n"), charmap.Windows1254)); got != "PRIVMSG #k :Ba\xfeak ?\r\n" {
		t.Errorf("encodeOut: %q", got)
	}
}

func TestSplitEmoji(t *testing.T) {
	for in, want := range map[string]string{
		"Dear\xed\xa0\xbd\xed\xb2\x8d - a ’60s":            "Dear💍 - a ’60s", // split emoji
		"\xed\xa0\xbc\xed\xbe\xb5\xed\xa0\xbd\xed\xb8\x80": "🎵😀",
		"ok 💍 ’60s é":                                      "ok 💍 ’60s é", // already fine
		"caf\xe9 \x9360s\x94":                              "café “60s”",  // Windows-1252
		"\xed\xa0\xbd":                                     "í\u00a0½",    // half an emoji: as before
		"x\xed":                                            "xí",
		"":                                                 "",
	} {
		if got := fixUTF8(in, charmap.Windows1252); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

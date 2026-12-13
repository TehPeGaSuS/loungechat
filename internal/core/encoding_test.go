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

package core

import (
	"testing"

	"loungechat/internal/store"
)

func TestCheckServer(t *testing.T) {
	ok := map[string]string{
		"irc.example.org":               "irc.example.org",
		"wss://irc.example.org":         "wss://irc.example.org",
		"WSS://Irc.example.org/":        "wss://Irc.example.org",
		"ws://[2001:db8::1]":            "ws://[2001:db8::1]",
		"wss://irc.example.org/webirc/": "wss://irc.example.org/webirc",
		"wss://irc.example.org/?x=1":    "wss://irc.example.org/?x=1",
	}
	for in, want := range ok {
		n := &store.Network{Host: in}
		if err := checkServer(n); err != nil || n.Host != want {
			t.Errorf("%q: got %q, %v", in, n.Host, err)
		}
	}
	for _, in := range []string{"wss://irc.example.org:8097", "wss://u:p@irc.example.org", "wss://irc.example.org:", "wss://irc.example.org:8000/webirc", "wss://", "https://irc.example.org", "irc.example.org/x", "irc.example.org\r\nQUIT"} {
		if err := checkServer(&store.Network{Host: in}); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicIdent(t *testing.T) {
	for v, want := range map[string]string{"": "hash", `ident=""`: "hash", `ident="hash"`: "hash", `ident="guest"`: "guest", `ident="web-chat_1"`: "web-chat_1",
		`ident="lc7"`: "!", `ident="UID12"`: "!", `ident="two words"`: "!", `ident="elevenchars"`: "!", `ident="-x"`: "!"} {
		p := filepath.Join(t.TempDir(), "c.toml")
		os.WriteFile(p, []byte("[public]\nenabled=true\n"+v+"\n[[public.networks]]\nhost=\"wss://irc.example.org\"\n"), 0o600)
		got, err := Load(p)
		if want == "!" {
			if err == nil || !strings.Contains(err.Error(), "public.ident") {
				t.Errorf("%s: error %v", v, err)
			}
		} else if err != nil || got.Public.Ident != want {
			t.Errorf("%s: %v %+v", v, err, got)
		}
	}
}

func TestPublicNetworks(t *testing.T) {
	const webirc = "\n[[webirc]]\nhost=\"irc.example.org\"\npassword=\"x\"\n"
	for _, c := range []struct{ net, extra, url, addr, err string }{
		{`host="wss://irc.example.org"` + "\nport=443", "", "wss://irc.example.org:443", "wss://irc.example.org:443", ""},
		{`host="irc.example.org"`, webirc, "/ws/guest/0", "irc.example.org:6697", ""},
		{`host="irc.example.org"` + "\ntls=false", webirc, "/ws/guest/0", "irc.example.org:6667", ""},
		{`host="irc.example.org"` + "\nshared_ip=true", "", "/ws/guest/0", "irc.example.org:6697", ""},
		{`host="irc.example.org"`, "", "", "", "[[webirc]]"},
		{`host="wss://irc.example.org"` + "\ntls_insecure=true", "", "wss://irc.example.org", "wss://irc.example.org", ""},
		{`host="irc.example.org:6697"`, webirc, "", "", "without a port"},
		{`host="https://irc.example.org"`, webirc, "", "", "without a port"},
	} {
		p := filepath.Join(t.TempDir(), "c.toml")
		os.WriteFile(p, []byte("[public]\nenabled=true\n[[public.networks]]\n"+c.net+"\n"+c.extra), 0o600)
		got, err := Load(p)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: error %v, want %q", c.net, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.net, err)
			continue
		}
		if n := got.Public.Networks[0]; n.URL != c.url || n.Address != c.addr {
			t.Errorf("%s: %q %q", c.net, n.URL, n.Address)
		}
	}
}

// The example must load as shipped.
func TestExampleConfig(t *testing.T) {
	if _, err := Load("../../config.example.toml"); err != nil {
		t.Fatal(err)
	}
}

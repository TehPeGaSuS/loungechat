package core

import (
	"testing"

	"loungechat/internal/config"
)

func TestLeaveMessages(t *testing.T) {
	cfg := &config.Config{}
	u := &UserState{m: &Manager{cfg: cfg}}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	check("nothing set", u.quitReason("{name} shutting down"), "LoungeChat shutting down")
	check("nothing set", u.partCmd("#a", ""), "PART #a")
	cfg.Branding.Name = "HashIRC"
	check("name", u.quitReason("{name} shutting down"), "HashIRC shutting down")
	check("name", u.quitReason("{name}"), "HashIRC")
	cfg.Branding.QuitMessage, cfg.Branding.PartMessage = " hashirc.stream\r\nQUIT ", "bye"
	check("server's", u.quitReason("{name} shutting down"), "hashirc.stream  QUIT")
	check("server's", u.partCmd("#a", ""), "PART #a :bye")
	check("typed", u.partCmd("#a", "lunch"), "PART #a :lunch")
	u.rules.quitMsg, u.rules.partMsg = "mine", "my part"
	check("user's", u.quitReason("{name}"), "mine")
	check("user's", u.partCmd("#a", ""), "PART #a :my part")
}

func TestWelcome(t *testing.T) {
	cfg := &config.Config{}
	m := &Manager{cfg: cfg}
	for _, c := range []struct{ name, msg, network, want string }{
		{"", "", "Net", "Welcome to LoungeChat (Net), bob"},
		{"HashIRC", "", "", "Welcome to HashIRC, bob"},
		{"HashIRC", "Hi {nick}, this is {name}\nRules: https://x.example", "Net", "Hi bob, this is HashIRC Rules: https://x.example"},
	} {
		cfg.Branding.Name, cfg.Branding.WelcomeMessage = c.name, c.msg
		if got := m.welcome(c.network, "bob"); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

package core

import "testing"

func TestHighlightIgnoreNicks(t *testing.T) {
	u := &UserState{}
	n := &NetConn{u: u, nick: "pegasus", hosts: map[string]string{"relay": "bot@bots.example.org"}}
	u.applySettings(ServerSettings{Highlights: "unreal", HighlightExceptions: "lag", HighlightNicks: "Duckie, *bot *!*@bots.example.org"})
	for _, c := range []struct {
		nick, text string
		want       bool
	}{
		{"Koragg", "pegasus: hi", true},
		{"Koragg", "unreal is up", true},
		{"Koragg", "pegasus: lag", false},
		{"duckie", "pegasus: quack", false},
		{"Duckie2", "pegasus: quack", true},
		{"GitBot", "unreal: new commit", false},
		{"relay", "pegasus: hi", false},
	} {
		if got := n.isHighlight(c.nick, c.text); got != c.want {
			t.Errorf("<%s> %s: %v, want %v", c.nick, c.text, got, c.want)
		}
	}
}

func TestPartCmd(t *testing.T) {
	u := &UserState{}
	if got := u.partCmd("#c", ""); got != "PART #c" {
		t.Errorf("no message: %q", got)
	}
	u.applySettings(ServerSettings{PartMessage: "  bye\nall  "})
	if got := u.partCmd("#c", ""); got != "PART #c :bye all" {
		t.Errorf("part message: %q", got)
	}
	if got := u.partCmd("#c", "typed"); got != "PART #c :typed" {
		t.Errorf("typed reason: %q", got)
	}
}

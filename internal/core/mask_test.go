package core

import "testing"

func TestMaskMatch(t *testing.T) {
	cases := []struct {
		m, s string
		want bool
	}{
		{"*!*@*", "nick!id@user/foo", true},
		{"nick!*@*", "Nick!id@gateway/web/irccloud.com/x", true},
		{"[bot]!*@*", "[Bot]!a@b", true},
		{"[bot]!*@*", "b!a@b", false},
		{"*!*@*.example.org", "a!b@host.example.org", true},
		{"*!*@*.example.org", "a!b@example.org", false},
		{"t?oll*!*@*", "troll42!x@y", true},
		{"foo\\!*@*", "foo\\!a@b", true},
		{"a*b*c", "abxbxc", true},
		{"a*b*c", "abxbx", false},
	}
	for _, c := range cases {
		if got := maskMatch(c.m, c.s); got != c.want {
			t.Errorf("maskMatch(%q, %q) = %v, want %v", c.m, c.s, got, c.want)
		}
	}
}

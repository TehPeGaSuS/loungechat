package core

import "testing"

func TestIRCCloudAvatar(t *testing.T) {
	for ident, want := range map[string]string{
		"uid12345": "https://static.irccloud-cdn.com/avatar-redirect/12345",
		"sid42":    "https://static.irccloud-cdn.com/avatar-redirect/42",
		"~uid7":    "https://static.irccloud-cdn.com/avatar-redirect/7",
		"uid":      "",
		"uid12a":   "",
		"xuid1":    "",
		"pegasus":  "",
	} {
		if got := irccloudAvatar(ident); got != want {
			t.Errorf("%q: got %q, want %q", ident, got, want)
		}
	}
}

func TestLoungeAvatar(t *testing.T) {
	for in, want := range map[string]string{"lc7": "/avatar-redirect/7", "~lc42": "/avatar-redirect/42", "lcx": "", "alc7": "", "uid5": ""} {
		if got := loungeAvatar(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

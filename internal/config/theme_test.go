package config

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

func TestDefaultTheme(t *testing.T) {
	// the same ids as the web client
	src, err := os.ReadFile("../../web/src/theme.jsx")
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)THEMES = \[(.*?)\n\];`).FindSubmatch(src)
	if list == nil {
		t.Fatal("no THEMES in theme.jsx")
	}
	var ids []string
	for _, m := range regexp.MustCompile(`\["([a-z-]+)",`).FindAllSubmatch(list[1], -1) {
		ids = append(ids, string(m[1]))
	}
	if !slices.Equal(ids, Themes) {
		t.Errorf("theme.jsx has %v, config %v", ids, Themes)
	}
	file := filepath.Join(t.TempDir(), "c.toml")
	for th, ok := range map[string]bool{"": true, "teal": true, "Teal": false, "purple": false} {
		os.WriteFile(file, []byte("[branding]\ndefault_theme = \""+th+"\"\n"), 0o600)
		c, err := Load(file)
		if (err == nil) != ok {
			t.Errorf("%q: %v", th, err)
		}
		if ok && err == nil && !c.Private.DeleteAccount {
			t.Error("delete_account is off by default")
		}
	}
}

func TestDefaultLayout(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.toml")
	for l, ok := range map[string]bool{"": true, "extended": true, "compact": true, "Compact": false, "cozy": false} {
		os.WriteFile(file, []byte("[branding]\ndefault_layout = \""+l+"\"\n"), 0o600)
		if _, err := Load(file); (err == nil) != ok {
			t.Errorf("%q: %v", l, err)
		}
	}
}

func TestNameAccent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.toml")
	for conf, ok := range map[string]bool{
		`name = "HashIRC"`:                              true,
		"name = \"HashIRC\"\nname_accent = \"IRC\"":     true,
		"name = \"HashIRC\"\nname_accent = \"irc\"":     false,
		`name_accent = "IRC"`:                           false,
		"name = \"ACME Chat\"\nname_accent = \" Chat\"": true,
	} {
		os.WriteFile(file, []byte("[branding]\n"+conf+"\n"), 0o600)
		if _, err := Load(file); (err == nil) != ok {
			t.Errorf("%s: %v", conf, err)
		}
	}
}

func TestRequestsConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.toml")
	for conf, ok := range map[string]bool{
		`account = ""`:    true,
		`account = "bot"`: false,
		"account = \"bot\"\nurl = \"https://c.example\"":                                       true,
		"account = \"bot\"\nurl = \"https://c.example\"\nchannels = [\"Net/#a\", \"Net/#b\"]":  true,
		"account = \"bot\"\nurl = \"https://c.example\"\nchannels = [\"#a\"]":                  false,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = \"\"":                 true,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = [\"a/#b\", \"c/#d\"]": true,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = [\"a/#b\", \"c\"]":    false,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = 5":                    false,
		"account = \"bot\"\nurl = \"c.example\"":                                               false,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = \"#staff\"":           false,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = \"a/b/#staff\"":       true,
		"account = \"bot\"\nurl = \"https://c.example\"\nstaff_channel = \"a/#s x\"":           false,
	} {
		os.WriteFile(file, []byte("[requests]\n"+conf+"\n"), 0o600)
		if _, err := Load(file); (err == nil) != ok {
			t.Errorf("%s: %v", conf, err)
		}
	}
}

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

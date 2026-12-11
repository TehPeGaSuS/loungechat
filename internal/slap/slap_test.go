package slap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"slaps=['hits {nick} with {x}']\n[words]\nx=['a']": "",
		"slaps=['hits {nick} with {x}']":                   "unknown {x}",
		"[words]\nx=['a']":                                 "no phrases",
		"slaps=['a']\n[words]\nnick=['a']":                 "already has a meaning",
		"slaps=['a']\n[words]\nx=[]":                       "is empty",
		"slaps=[\"a\\nQUIT\"]":                             "one line",
	} {
		_, err := parse(in)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

func TestReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "slaps.toml")
	s := New(p)
	built := len(s.Get().Slaps)
	write := func(v string) {
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if built < 10 {
		t.Errorf("missing file: %d built-in phrases", built)
	}
	write("slaps=['one']")
	if l := s.Get(); len(l.Slaps) != 1 || l.Slaps[0] != "one" {
		t.Errorf("after creating the file: %v", l.Slaps)
	}
	write("slaps=['broken")
	if l := s.Get(); len(l.Slaps) != 1 {
		t.Errorf("a broken file replaced the phrases: %v", l.Slaps)
	}
	write("slaps=['one','two']")
	if l := s.Get(); len(l.Slaps) != 2 {
		t.Errorf("after the fix: %v", l.Slaps)
	}
}

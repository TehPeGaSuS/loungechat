package core

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"loungechat/internal/config"
)

func TestReload(t *testing.T) {
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), cfg)

	next, _ := config.Load("")
	next.Public.Enabled = true
	next.Retention.KeepLines = 50
	next.Listen = "127.0.0.1:9999" // restart only
	next.Uploads.MaxSizeMB = 99    // live
	next.Uploads.Dir = "elsewhere" // restart only
	next.Logs.Text, next.Logs.Dir = true, t.TempDir()
	applied, restart, err := m.Reload(next)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"retention", "logs", "uploads", "public"}; !reflect.DeepEqual(applied, want) {
		t.Errorf("applied = %q, want %q", applied, want)
	}
	if want := []string{"listen", "uploads.enabled/dir"}; !reflect.DeepEqual(restart, want) {
		t.Errorf("restart = %q, want %q", restart, want)
	}
	if !cfg.Public.Enabled || cfg.Retention.KeepLines != 50 || cfg.Uploads.MaxSizeMB != 99 {
		t.Error("live sections not applied")
	}
	if cfg.Listen == "127.0.0.1:9999" || cfg.Uploads.Dir == "elsewhere" {
		t.Error("restart-only settings changed while running")
	}
	if m.textlog.Load() == nil {
		t.Error("text log not started")
	}

	// a bad section is rejected and nothing changes
	bad, _ := config.Load("")
	bad.Upstream.UserIP = []string{"not-a-prefix"}
	bad.Public.Enabled = false
	if _, _, err := m.Reload(bad); err == nil {
		t.Error("bad [upstream] accepted")
	}
	if !cfg.Public.Enabled {
		t.Error("a failed reload changed the config")
	}

	same, _ := config.Load("")
	*same = *cfg
	if a, r, _ := m.Reload(same); len(a)+len(r) != 0 {
		t.Errorf("no-op reload reported %q / %q", a, r)
	}
}

func TestJoinLines(t *testing.T) {
	got := joinLines([]string{"#a", "#b", "#k", "#c"}, []string{"", "", "sekrit", ""})
	if len(got) != 1 || got[0] != "#k,#a,#b,#c sekrit" {
		t.Errorf("joinLines = %q", got)
	}
	var many, none []string
	for i := 0; i < 100; i++ {
		many = append(many, fmt.Sprintf("#channel-%03d", i))
		none = append(none, "")
	}
	lines := joinLines(many, none)
	n := 0
	for _, l := range lines {
		if len(l) > 410 {
			t.Errorf("line too long: %d", len(l))
		}
		n += strings.Count(l, "#")
	}
	if n != 100 || len(lines) < 3 {
		t.Errorf("%d lines, %d channels", len(lines), n)
	}
}

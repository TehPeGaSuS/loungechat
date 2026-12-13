package core

import (
	"context"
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
	if now := cfg.Now(); !now.Public.Enabled || now.Retention.KeepLines != 50 || now.Uploads.MaxSizeMB != 99 {
		t.Error("live sections not applied")
	}
	if now := cfg.Now(); now.Listen == "127.0.0.1:9999" || now.Uploads.Dir == "elsewhere" {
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
	if !cfg.Now().Public.Enabled {
		t.Error("a failed reload changed the config")
	}

	same, _ := config.Load("")
	*same = *cfg.Now()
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

// Turning [private] off by reload stops every account and refuses listener
// logins; turning it back on loads them again.
func TestReloadPrivateOff(t *testing.T) {
	cfg, _ := config.Load("")
	cfg.Public.Enabled = true
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), cfg)
	uid, err := m.store.CreateUser(context.Background(), "tester", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(context.Background(), uid)
	if _, err := m.User(usr); err != nil {
		t.Fatal(err)
	}
	next, _ := config.Load("")
	next.Public.Enabled, next.Private.Enabled = true, false
	if _, _, err := m.Reload(next); err != nil {
		t.Fatal(err)
	}
	if len(m.users) != 0 {
		t.Errorf("%d account(s) still running with [private] off", len(m.users))
	}
	if (&Down{m: m, ip: "192.0.2.1"}).checkLogin("tester", "pw") {
		t.Error("listener login accepted with [private] off")
	}
	next2, _ := config.Load("")
	next2.Public.Enabled = true
	if _, _, err := m.Reload(next2); err != nil {
		t.Fatal(err)
	}
	if len(m.users) != 1 {
		t.Errorf("%d account(s) loaded after turning [private] back on, want 1", len(m.users))
	}
}

// Readers never see a Config change under them (run with -race).
func TestReloadConcurrentReads(t *testing.T) {
	cfg, _ := config.Load("")
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), cfg)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			pub := cfg.Now().Public
			if n := len(pub.Networks); n > 0 {
				_ = pub.Networks[n-1].URL
			}
		}
	}()
	for i := 0; i < 20; i++ {
		next, _ := config.Load("")
		next.Public.Enabled = true
		next.Public.Networks = make([]config.PublicNetwork, i%3)
		if _, _, err := m.Reload(next); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}

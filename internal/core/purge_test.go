package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

// A user's purge must never touch another account.
func TestPurgeOwnOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open("sqlite", filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &config.Config{}
	cfg.Logs.Dir = filepath.Join(dir, "logs")
	m, err := NewManager(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -100)
	us := map[string]*UserState{}
	file := func(name string) string {
		return filepath.Join(cfg.Logs.Dir, pathPart(name), "net", "#c", old.Format("2006-01-02")+".log")
	}
	for i, name := range []string{"alice", "bob", "Bob"} {
		id, err := st.CreateUser(ctx, fmt.Sprint("user", i), "x", false)
		if err != nil {
			t.Fatal(err)
		}
		oldName(t, filepath.Join(dir, "t.db"), id, name)
		n := &store.Network{UserID: id, Name: "net", Host: "h", Port: 1}
		if err := st.CreateNetwork(ctx, n); err != nil {
			t.Fatal(err)
		}
		b := &store.Buffer{NetworkID: n.ID, Name: "#c", Kind: "channel"}
		if err := st.CreateBuffer(ctx, b, "#c"); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 3; j++ {
			st.AddMessage(ctx, &store.Message{BufferID: b.ID, Time: old.UnixMilli() + int64(j), Type: "message", Nick: "x", Text: fmt.Sprint(i, j)})
		}
		os.MkdirAll(filepath.Dir(file(name)), 0o700)
		os.WriteFile(file(name), []byte("x\n"), 0o600)
		us[name] = &UserState{m: m, User: store.User{ID: id, Username: name}}
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	p, err := us["alice"].Purge(ctx, 90, "both", false, false)
	if err != nil || p.Messages != 3 || p.Total != 3 || p.Files != 1 || !p.TextLogs || !exists(file("alice")) {
		t.Fatalf("preview: %+v, %v", p, err)
	}
	if p, err = us["alice"].Purge(ctx, 90, "db", false, true); err != nil || p.Messages != 3 || p.Files != 0 || !exists(file("alice")) {
		t.Fatalf("db only: %+v, %v", p, err)
	}
	if p, err = us["alice"].Purge(ctx, 90, "text", false, true); err != nil || p.Files != 1 || exists(file("alice")) {
		t.Fatalf("text only: %+v, %v", p, err)
	}
	// bob and Bob share a directory: no text logs for either
	if p, err = us["bob"].Purge(ctx, 90, "both", false, false); err != nil || p.Messages != 3 || p.TextLogs || p.Files != 0 {
		t.Fatalf("shared directory: %+v, %v", p, err)
	}
	if _, err = us["bob"].Purge(ctx, 0, "both", false, true); err == nil {
		t.Error("0 days accepted")
	}
	if p, err = us["alice"].Purge(ctx, 90, "both", true, true); err != nil || p.Messages != 6 || p.Files != 1 || exists(file("bob")) {
		t.Fatalf("all: %+v, %v", p, err)
	}
}

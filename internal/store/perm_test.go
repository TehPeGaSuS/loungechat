package store

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPrivateFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	db := filepath.Join(t.TempDir(), "p.db")
	check := func(what string) {
		t.Helper()
		for _, p := range []string{db, db + "-wal", db + "-shm"} {
			st, err := os.Stat(p)
			if err != nil {
				t.Errorf("%s: %v", what, err)
			} else if st.Mode().Perm() != 0o600 {
				t.Errorf("%s: %s is %v", what, filepath.Base(p), st.Mode().Perm())
			}
		}
	}
	s, err := Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(context.Background(), "alice", "h", false); err != nil {
		t.Fatal(err)
	}
	check("new")
	// as older versions left them, with the server still running
	for _, p := range []string{db, db + "-wal", db + "-shm"} {
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s2, err := Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	defer s.Close()
	check("old")
	if _, err := s2.UserByName(context.Background(), "alice"); err != nil {
		t.Error(err)
	}
}

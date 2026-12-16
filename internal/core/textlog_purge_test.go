package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOldTextLogs(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		"a/net/#c/2026-01-01.log", "a/net/#c/2026-01-02.log", "a/net/#c/2026-01-03.log", // 2nd is cut halfway: stays
		"a/net/#c/notes.log", "a/net/#c/2026-01-01.txt", "a/2026-01-01.log", "2026-01-01.log",
	} {
		f := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(f), 0o700)
		if err := os.WriteFile(f, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := OldTextLogs(dir, "", time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local))
	if err != nil || len(got) != 1 || got[0].Path != filepath.Join(dir, "a/net/#c/2026-01-01.log") || got[0].Size != 5 {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := OldTextLogs(filepath.Join(dir, "nope"), "", time.Now()); !os.IsNotExist(err) {
		t.Errorf("missing dir: %v", err)
	}
}

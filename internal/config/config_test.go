package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRetentionInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{"": 12 * time.Hour, "30s": 12 * time.Hour, "1h": time.Hour, "2d": 48 * time.Hour} {
		var r Retention
		if in != "" {
			if err := r.Interval.UnmarshalText([]byte(in)); err != nil {
				t.Fatal(err)
			}
		}
		if got := r.MessageInterval(); got != want {
			t.Errorf("interval %q: got %s, want %s", in, got, want)
		}
	}
}

func TestRemoveUnusedTooShort(t *testing.T) {
	for v, ok := range map[string]bool{"0": true, "1d": true, "90d": true, "36h": true, "90m": false, "-7d": false} {
		p := filepath.Join(t.TempDir(), "c.toml")
		if err := os.WriteFile(p, []byte("[private]\nremove_inactive = \""+v+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); (err == nil) != ok {
			t.Errorf("%s: %v", v, err)
		}
	}
}

package config

import (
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

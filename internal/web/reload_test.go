package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"loungechat/internal/config"
)

// A reload changes [previews], [slap] and the images in [branding].
func TestReloadedSections(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Previews.Enabled, cfg.Slap.Enabled = false, false
	s := New(cfg, nil, nil, nil)
	h := s.Handler()
	get := func(path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code {
			t.Errorf("%s: %d, want %d", path, w.Code, code)
		}
		return w.Body.String()
	}
	get("/api/slaps", 404)
	get("/api/preview?url=x", 404)
	get("/api/proxy?url=x", 404)
	get("/branding/logo", 404)

	next := *cfg.Now()
	next.Previews.Enabled, next.Slap.Enabled = true, true
	next.Slap.File = write("slaps.toml", `slaps = ["pokes {nick}"]`)
	next.Branding.Logo = write("a.svg", "<svg>one</svg>")
	cfg.Swap(&next)
	if b := get("/api/slaps", 200); !strings.Contains(b, "pokes") {
		t.Errorf("phrases: %s", b)
	}
	if b := get("/branding/logo", 200); b != "<svg>one</svg>" {
		t.Errorf("logo: %s", b)
	}
	old := s.logo().sum
	write("a.svg", "<svg>changed</svg>") // same name
	if b := get("/branding/logo", 200); b != "<svg>changed</svg>" || s.logo().sum == old {
		t.Errorf("changed logo: %s", b)
	}

	off := next
	off.Slap.Enabled, off.Branding.Logo = false, ""
	cfg.Swap(&off)
	get("/api/slaps", 404)
	get("/branding/logo", 404)
}

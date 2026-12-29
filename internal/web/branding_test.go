package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"loungechat/internal/config"
)

// Notifications and iPhones get [branding] icon when they can show it.
func TestOwnIcon(t *testing.T) {
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	h := New(cfg, nil, nil, nil).Handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	use := func(name, data string) {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		next := *cfg.Now()
		next.Branding.Icon = p
		cfg.Swap(&next)
	}
	paths := []string{"/icon-192.png", "/icon-512.png", "/apple-touch-icon.png", "/favicon.ico", "/favicon.svg"}
	const png = "\x89PNG\r\n\x1a\nmine"

	use("a.png", png)
	for _, p := range paths {
		w := get(p)
		if w.Body.String() != png || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: not the configured icon: %v", p, w.Header())
		}
	}
	if m := get("/manifest.webmanifest").Body.String(); !strings.Contains(m, "/branding/icon?v=") {
		t.Errorf("manifest: %s", m)
	}

	const svg = "<svg>mine</svg>"
	use("a.svg", svg)
	for _, p := range paths {
		if get(p).Body.String() == svg {
			t.Errorf("%s: SVG where it can't be shown", p)
		}
	}
	if b := get("/branding/icon").Body.String(); b != svg {
		t.Errorf("icon: %s", b)
	}
}

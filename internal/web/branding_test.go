package web

import (
	"bytes"
	"image"
	"image/png"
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

// Android's status bar shows only the shape of [branding] status_icon.
func TestStatusIcon(t *testing.T) {
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	h := New(cfg, nil, nil, nil).Handler()
	encode := func(a uint8) string {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		img.Pix[3] = a // one corner
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	for _, c := range []struct {
		name, data string
		used       bool
	}{
		{"shape.png", encode(0), true},
		{"square.png", encode(255), false},
		{"a.svg", "<svg>mine</svg>", false},
	} {
		p := filepath.Join(t.TempDir(), c.name)
		if err := os.WriteFile(p, []byte(c.data), 0o600); err != nil {
			t.Fatal(err)
		}
		next := *cfg.Now()
		next.Branding.StatusIcon = p
		cfg.Swap(&next)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/badge-96.png", nil))
		if got := w.Body.String() == c.data; got != c.used {
			t.Errorf("%s: used %v, want %v", c.name, got, c.used)
		}
	}
}

// The page has [branding] name without running its scripts.
func TestBrandPage(t *testing.T) {
	page, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, nil, nil, nil)
	if got := s.brandPage(string(page)); got != string(page) {
		t.Errorf("changed without [branding]: %s", got)
	}
	next := *cfg.Now()
	next.Branding.Name, next.Branding.ThemeColor = `A <b> & "C"`, "#123456"
	cfg.Swap(&next)
	got := s.brandPage(string(page))
	for _, want := range []string{
		"<title>A &lt;b&gt; &amp; &#34;C&#34;</title>",
		`name="apple-mobile-web-app-title" content="A &lt;b&gt; &amp; &#34;C&#34;"`,
		`name="theme-color" content="#123456"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if strings.Contains(got, "LoungeChat") {
		t.Errorf("still LoungeChat: %s", got)
	}
}

// The admin's images have addresses of their own, so caches can't mix them up
// with LoungeChat's.
func TestIconVersions(t *testing.T) {
	sw, err := os.ReadFile("../../web/public/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, nil, nil, nil)
	if s.brandIcons(string(sw)) != string(sw) {
		t.Error("changed without [branding]")
	}
	p := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(p, []byte("\x89PNG\r\n\x1a\nmine"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := *cfg.Now()
	next.Branding.Icon = p
	cfg.Swap(&next)
	got := s.brandIcons(string(sw))
	if strings.Contains(got, `"/icon-192.png"`) || !strings.Contains(got, `icon: "/icon-192.png?v=`) {
		t.Error("icon without a version")
	}
	if !strings.Contains(got, `badge: "/badge-96.png"`) {
		t.Error("badge: changed without status_icon")
	}
	if s.brandConfig()["notifyIcon"] != s.iconURL("/icon-192.png") {
		t.Error("the page has another address")
	}
}

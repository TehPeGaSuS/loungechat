package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"html"
	"image/png"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

type brandFile struct {
	data []byte
	ct   string
	sum  uint32 // for the address, so browsers fetch a changed image
}

// brandImage is the logo or the icon: loaded when first asked for, and again
// when the config names another file or the file changes.
type brandImage struct {
	what string
	mu   sync.Mutex
	path string
	mod  time.Time
	size int64
	f    *brandFile // nil = none, or it can't be used (logged once)
}

func (b *brandImage) get(path string) *brandFile {
	b.mu.Lock()
	defer b.mu.Unlock()
	var mod time.Time
	size := int64(-1) // missing
	if path != "" {
		if st, err := os.Stat(path); err == nil {
			mod, size = st.ModTime(), st.Size()
		}
	}
	if path != b.path || size != b.size || !mod.Equal(b.mod) {
		b.path, b.mod, b.size = path, mod, size
		b.f = loadBrandFile(b.what, path)
	}
	return b.f
}

func (s *Server) logo() *brandFile { return s.brandLogo.get(s.cfg.Now().Branding.Logo) }
func (s *Server) icon() *brandFile { return s.brandIcon.get(s.cfg.Now().Branding.Icon) }

// statusIcon is the symbol of notifications in Android's status bar.
func (s *Server) statusIcon() *brandFile {
	return s.brandStatus.get(s.cfg.Now().Branding.StatusIcon)
}

var colourRe = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// loadBrandFile reads an admin-configured image (logo/icon) into memory.
func loadBrandFile(what, path string) *brandFile {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("branding: %s: %v", what, err)
		return nil
	}
	if len(b) > 2<<20 {
		log.Printf("branding: %s: %s is over 2 MB, ignored", what, path)
		return nil
	}
	ct := http.DetectContentType(b)
	if strings.HasSuffix(strings.ToLower(path), ".svg") {
		ct = "image/svg+xml"
	}
	switch {
	case strings.HasPrefix(ct, "image/png"), strings.HasPrefix(ct, "image/jpeg"), strings.HasPrefix(ct, "image/gif"),
		strings.HasPrefix(ct, "image/webp"), ct == "image/x-icon", ct == "image/vnd.microsoft.icon", ct == "image/svg+xml":
	default:
		log.Printf("branding: %s: %s isn't a PNG/JPEG/GIF/WebP/ICO/SVG image (%s), ignored", what, path, ct)
		return nil
	}
	if what == "status_icon" {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			log.Printf("branding: %s: %s isn't a PNG image, ignored", what, path)
			return nil
		}
		if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
			log.Printf("branding: %s: %s has no transparent background, so Android would show a white square, ignored", what, path)
			return nil
		}
	}
	if what == "icon" && !iconEverywhere(ct) {
		log.Printf("branding: %s: %s works in browsers, but notifications and the app on iPhones need a PNG; they show LoungeChat's icon", what, path)
	}
	return &brandFile{data: b, ct: ct, sum: crc32.ChecksumIEEE(b)}
}

// iconEverywhere: iPhones' home screen and the browsers' notifications can't
// show SVG or ICO.
func iconEverywhere(ct string) bool {
	return ct == "image/png" || ct == "image/jpeg"
}

// ownIcon is [branding] icon or status_icon for the addresses of LoungeChat's own icon files,
// which notifications and iPhones ask for; nil = use the built-in file.
func (s *Server) ownIcon(path string) *brandFile {
	switch path {
	case "/icon-192.png", "/icon-512.png", "/apple-touch-icon.png", "/favicon.ico", "/favicon.svg":
		if f := s.icon(); f != nil && iconEverywhere(f.ct) {
			return f
		}
	case "/badge-96.png":
		return s.statusIcon()
	}
	return nil
}

func (f *brandFile) serve(w http.ResponseWriter, r *http.Request, cache string) {
	if f == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ct)
	h.Set("Cache-Control", cache)
	h.Set("X-Content-Type-Options", "nosniff")
	// SVGs are images here: no scripts even when opened directly
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Write(f.data)
}

func (s *Server) brandName() string { return s.cfg.Now().Branding.DisplayName() }

func (s *Server) themeColour() string {
	if colourRe.MatchString(s.cfg.Now().Branding.ThemeColor) {
		return s.cfg.Now().Branding.ThemeColor
	}
	return "#2b3a46"
}

// manifest is the web app manifest, with the configured name and icon.
func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	icons := []map[string]string{
		{"src": "/icon-192.png", "sizes": "192x192", "type": "image/png"},
		{"src": "/icon-512.png", "sizes": "512x512", "type": "image/png"},
		{"src": "/icon-maskable-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
	}
	if f := s.icon(); f != nil {
		icons = []map[string]string{{"src": fmt.Sprintf("/branding/icon?v=%x", f.sum), "sizes": "any", "type": f.ct}}
	}
	name := s.brandName()
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]any{
		"name": name, "short_name": name, "description": "IRC client and bouncer",
		"start_url": "/", "scope": "/", "display": "standalone",
		"background_color": "#1f272e", "theme_color": s.themeColour(), "icons": icons,
	})
}

// iconURL is the address of one of LoungeChat's icon files. With the admin's
// image in its place it has a version, so that a cached copy (Cloudflare can
// tell browsers to keep it for hours) isn't shown after a change.
func (s *Server) iconURL(path string) string {
	if f := s.ownIcon(path); f != nil {
		return fmt.Sprintf("%s?v=%x", path, f.sum)
	}
	return path
}

// brandIcons puts those addresses into the page or the service worker.
func (s *Server) brandIcons(text string) string {
	for _, p := range []string{"/icon-192.png", "/badge-96.png", "/apple-touch-icon.png", "/favicon.ico", "/favicon.svg"} {
		text = strings.ReplaceAll(text, `"`+p+`"`, `"`+s.iconURL(p)+`"`)
	}
	return text
}

// brandPage puts the configured name and colour into the app's page, for
// programs that don't run its scripts, like bots that announce link titles.
func (s *Server) brandPage(page string) string {
	name := html.EscapeString(s.brandName())
	return s.brandIcons(strings.NewReplacer(
		"<title>LoungeChat</title>", "<title>"+name+"</title>",
		`name="apple-mobile-web-app-title" content="LoungeChat"`, `name="apple-mobile-web-app-title" content="`+name+`"`,
		`name="theme-color" content="#2b3a46"`, `name="theme-color" content="`+s.themeColour()+`"`,
	).Replace(page))
}

func (s *Server) brandConfig() map[string]any {
	b := map[string]any{"name": s.brandName(), "custom": strings.TrimSpace(s.cfg.Now().Branding.Name) != "", "themeColor": s.themeColour(), "theme": s.cfg.Now().Branding.DefaultTheme, "layout": s.cfg.Now().Branding.DefaultLayout,
		"quit": strings.TrimSpace(s.cfg.Now().Branding.QuitMessage), "part": strings.TrimSpace(s.cfg.Now().Branding.PartMessage)}
	if a := strings.TrimSpace(s.cfg.Now().Branding.NameAccent); a != "" {
		b["accent"] = a
	}
	if f := s.logo(); f != nil {
		b["logo"] = fmt.Sprintf("/branding/logo?v=%x", f.sum)
	}
	if f := s.icon(); f != nil {
		b["icon"] = fmt.Sprintf("/branding/icon?v=%x", f.sum)
	}
	b["notifyIcon"], b["statusIcon"] = s.iconURL("/icon-192.png"), s.iconURL("/badge-96.png")
	if t := strings.TrimSpace(s.cfg.Now().Branding.LoginText); t != "" {
		if len(t) > 1000 {
			t = strings.ToValidUTF8(t[:1000], "") // not half a letter
		}
		b["loginText"] = t
	}
	return b
}

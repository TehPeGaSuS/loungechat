package web

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
)

type brandFile struct {
	data []byte
	ct   string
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
	return &brandFile{data: b, ct: ct}
}

func (f *brandFile) serve(w http.ResponseWriter, r *http.Request) {
	if f == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ct)
	h.Set("Cache-Control", "public, max-age=3600")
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
	if s.brandIcon != nil {
		icons = []map[string]string{{"src": "/branding/icon", "sizes": "any", "type": s.brandIcon.ct}}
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

func (s *Server) brandConfig() map[string]any {
	b := map[string]any{"name": s.brandName(), "custom": strings.TrimSpace(s.cfg.Now().Branding.Name) != "", "themeColor": s.themeColour(), "theme": s.cfg.Now().Branding.DefaultTheme,
		"quit": strings.TrimSpace(s.cfg.Now().Branding.QuitMessage), "part": strings.TrimSpace(s.cfg.Now().Branding.PartMessage)}
	if a := strings.TrimSpace(s.cfg.Now().Branding.NameAccent); a != "" {
		b["accent"] = a
	}
	if s.brandLogo != nil {
		b["logo"] = fmt.Sprintf("/branding/logo?v=%d", len(s.brandLogo.data))
	}
	if s.brandIcon != nil {
		b["icon"] = fmt.Sprintf("/branding/icon?v=%d", len(s.brandIcon.data))
	}
	if t := strings.TrimSpace(s.cfg.Now().Branding.LoginText); t != "" {
		if len(t) > 1000 {
			t = strings.ToValidUTF8(t[:1000], "") // not half a letter
		}
		b["loginText"] = t
	}
	return b
}

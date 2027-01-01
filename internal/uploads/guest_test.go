package uploads

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

// With uploads off and pastes on, guests can send text and nothing else.
func TestGuestPastes(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open("sqlite", filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &config.Config{}
	cfg.Uploads.Dir = filepath.Join(dir, "up")
	cfg.Public = config.Public{Enabled: true, Pastes: true, PasteMaxKB: 256, UploadTTL: config.Duration{Duration: time.Hour}, UploadMaxMB: 10, UploadQuotaMB: 1}
	s, err := New(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	send := func(name, data string) (int, map[string]any) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		p, _ := mw.CreateFormFile("file", name)
		p.Write([]byte(data))
		mw.Close()
		r := httptest.NewRequest("POST", "http://chat.example/api/public/upload", &b)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		s.HandleGuestUpload(w, r, "192.0.2.1")
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	for _, c := range []struct {
		name, data string
		code       int
		saved      string
	}{
		{"paste-1.txt", "olá 🎉\n\x02bold\x02\nline", 200, "paste-1.txt"},
		{"page.html", "<html><script>alert(1)</script>", 200, "page.html.txt"},
		{"run.bat", "del *", 200, "run.bat.txt"},
		{"photo.txt", png, 415, ""},
		{"nul.txt", "a\x00b", 415, ""},
		{"latin1.txt", "ol\xe1", 415, ""},
		{"fits.txt", strings.Repeat("x", 256<<10), 200, "fits.txt"},
		{"big.txt", strings.Repeat("x", 256<<10+1), 413, ""},
	} {
		code, out := send(c.name, c.data)
		if code != c.code {
			t.Errorf("%s: %d %v, want %d", c.name, code, out, c.code)
			continue
		}
		if code != 200 {
			continue
		}
		u, _ := out["url"].(string)
		if out["name"] != c.saved || !strings.HasSuffix(u, "/"+c.saved) {
			t.Errorf("%s: saved as %v at %s, want %s", c.name, out["name"], u, c.saved)
		}
		r := httptest.NewRequest("GET", u, nil)
		r.SetPathValue("token", strings.Split(u, "/")[4])
		w := httptest.NewRecorder()
		s.Serve(w, r)
		if w.Code != http.StatusOK || w.Body.String() != c.data || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("%s: served %d %s", c.name, w.Code, w.Header().Get("Content-Type"))
		}
	}
	// the quota counts for pastes too: 1 MB, a quarter of it used
	full := 0
	for range 5 {
		if code, _ := send("more.txt", strings.Repeat("x", 256<<10)); code == http.StatusTooManyRequests {
			full++
		}
	}
	if full != 3 && full != 2 {
		t.Errorf("%d of 5 refused by the quota", full)
	}

	cfg.Public.Uploads = true
	cfg.Public.UploadQuotaMB = 50
	if code, out := send("photo.png", png); code != 200 || out["name"] != "photo.png" {
		t.Errorf("uploads on: %d %v", code, out)
	}
}

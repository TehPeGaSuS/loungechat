// Package uploads stores user files on disk, serves them under /u/, and
// runs the janitor (TTL expiry, orphan cleanup in both directions).
package uploads

import (
	"loungechat/internal/fsutil"

	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"loungechat/internal/config"
	"loungechat/internal/i18n"
	"loungechat/internal/preview"
	"loungechat/internal/store"
)

type Service struct {
	cfg *config.Config
	st  *store.Store
	dir string

	quotaMu sync.Mutex // serialises the final quota check + insert

	// PrefsFor returns a user's upload host choice (set by main).
	PrefsFor func(userID int64) Prefs
}

func New(cfg *config.Config, st *store.Store) (*Service, error) {
	dir, err := filepath.Abs(cfg.Uploads.Dir)
	if err != nil {
		return nil, err
	}
	if err := fsutil.EnsureDir(dir, 0o750); err != nil {
		return nil, err
	}
	if err := fsutil.EnsureDir(filepath.Join(dir, "avatars"), 0o755); err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, st: st, dir: dir}, nil
}

func (s *Service) path(token string) string { return filepath.Join(s.dir, token) }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// cleanName keeps a filename readable but safe for URLs and headers.
func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-+", r):
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		out = "file"
	}
	if len(out) > 100 {
		ext := filepath.Ext(out)
		if len(ext) > 12 {
			ext = ""
		}
		out = out[:100-len(ext)] + ext
	}
	return out
}

// HandleUpload accepts one multipart "file" field from a logged-in user.
func (s *Service) HandleUpload(w http.ResponseWriter, r *http.Request, user *store.User) {
	var prov *config.UploadProvider
	var prefs Prefs
	note := ""
	if s.PrefsFor != nil {
		prefs = s.PrefsFor(user.ID)
		prov = s.providers()[prefs.Provider]
	}
	max := s.cfg.Now().Uploads.MaxSizeMB << 20
	if prov != nil && prov.MaxSizeMB > 0 {
		max = prov.MaxSizeMB << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, max+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart upload"})
		return
	}
	var part interface {
		io.Reader
		FileName() string
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no file in upload"})
			return
		}
		if p.FormName() == "file" {
			part = p
			break
		}
	}

	used, err := s.st.UploadUsage(r.Context(), user.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "database error"})
		return
	}
	quota := s.cfg.Now().Uploads.QuotaMB << 20
	if prov == nil && quota > 0 && used >= quota {
		writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": "Upload quota reached; old files are removed automatically after a while."})
		return
	}

	tok := make([]byte, 12)
	rand.Read(tok)
	token := base64.RawURLEncoding.EncodeToString(tok)
	tmp, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "storage error"})
		return
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	n, err := io.Copy(tmp, io.LimitReader(part, max+1))
	tmp.Close()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "upload interrupted"})
		return
	}
	if n > max {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("File is larger than %d MB.", max>>20)})
		return
	}
	if prov != nil {
		name := cleanName(part.FileName())
		mt := sniff(tmp.Name(), name)
		link, del, exp, err := s.forward(r.Context(), prov, tmp.Name(), name, mt, prefs)
		if err == nil {
			s.st.AddRemoteUpload(r.Context(), &store.RemoteUpload{UserID: user.ID, Provider: prov.ID, URL: link, Name: name, Size: n, DeleteInfo: del, Expires: exp})
			writeJSON(w, http.StatusOK, map[string]any{"url": link, "name": name, "size": n, "type": mt})
			return
		}
		builtinMax := s.cfg.Now().Uploads.MaxSizeMB << 20
		if !s.cfg.Now().Uploads.Fallback || r.Context().Err() != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if n > builtinMax {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("%v (and the file is too big for this server: over %d MB)", err, s.cfg.Now().Uploads.MaxSizeMB)})
			return
		}
		note = fmt.Sprintf("%v. Sent via this server instead.", err)
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	if quota > 0 { // re-check: parallel uploads may have used it up meanwhile
		if used, err = s.st.UploadUsage(r.Context(), user.ID); err != nil || used+n > quota {
			writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": "This file would exceed your upload quota."})
			return
		}
	}

	name := cleanName(part.FileName())
	mt := sniff(tmp.Name(), name)
	if err := os.Rename(tmp.Name(), s.path(token)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "storage error"})
		return
	}
	up := &store.Upload{UserID: user.ID, Token: token, Name: name, MIME: mt, Size: n}
	if err := s.st.AddUpload(r.Context(), up); err != nil {
		os.Remove(s.path(token))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "database error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": s.publicURL(r) + "/u/" + token + "/" + url.PathEscape(name), "name": name, "size": n, "type": mt, "note": note})
}

// Mine lists a user's files here with their links and expiry, plus the
// total used and the quota (bytes, 0 = unlimited).
func (s *Service) Mine(r *http.Request, userID int64) (list []store.Upload, used, quota int64, err error) {
	if list, err = s.st.UserUploads(r.Context(), userID); err != nil {
		return
	}
	base := s.publicURL(r)
	for i := range list {
		u := &list[i]
		used += u.Size
		u.URL = base + "/u/" + u.Token + "/" + url.PathEscape(u.Name)
		if ttl := s.cfg.Now().Uploads.TTL.Duration; ttl > 0 {
			u.Expires = u.CreatedAt + ttl.Milliseconds()
		}
	}
	return list, used, s.cfg.Now().Uploads.QuotaMB << 20, nil
}

// DeleteMine removes one of the user's files (token) or, with token "*",
// all of them. Other users' files are left alone.
func (s *Service) DeleteMine(r *http.Request, userID int64, token string) error {
	list, err := s.st.UserUploads(r.Context(), userID)
	if err != nil {
		return err
	}
	for _, u := range list {
		if token != "*" && u.Token != token {
			continue
		}
		if err := os.Remove(s.path(u.Token)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := s.st.DeleteUpload(r.Context(), u.Token); err != nil {
			return err
		}
	}
	return nil
}

// All lists every file here for admins, with links and expiry.
func (s *Service) All(r *http.Request) ([]store.Upload, error) {
	list, err := s.st.AllUploads(r.Context())
	if err != nil {
		return nil, err
	}
	base := s.publicURL(r)
	ttl, gttl := s.cfg.Now().Uploads.TTL.Duration, s.cfg.Now().Public.UploadTTL.Duration
	for i := range list {
		u := &list[i]
		u.URL = base + "/u/" + u.Token + "/" + url.PathEscape(u.Name)
		t := ttl
		if u.UserID == 0 { // a guest's file
			t = gttl
		}
		if t > 0 {
			u.Expires = u.CreatedAt + t.Milliseconds()
		}
	}
	return list, nil
}

// DeleteAny removes files for an admin: one token, or every file of a
// user ("user:<id>") or of a guest IP ("ip:<ip>").
func (s *Service) DeleteAny(r *http.Request, what string) (int, error) {
	list, err := s.st.AllUploads(r.Context())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, u := range list {
		match := u.Token == what
		if id, ok := strings.CutPrefix(what, "user:"); ok {
			match = u.UserID != 0 && strconv.FormatInt(u.UserID, 10) == id
		} else if ip, ok := strings.CutPrefix(what, "ip:"); ok {
			match = u.UserID == 0 && u.IP == ip
		}
		if !match {
			continue
		}
		if err := os.Remove(s.path(u.Token)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return n, err
		}
		if err := s.st.DeleteUpload(r.Context(), u.Token); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Service) publicURL(r *http.Request) string {
	if s.cfg.Now().Uploads.PublicURL != "" {
		return strings.TrimRight(s.cfg.Now().Uploads.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || (s.cfg.Now().TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// sniff picks a MIME type from content, falling back to the extension.
func sniff(path, name string) string {
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	mt := http.DetectContentType(buf[:n])
	if strings.HasPrefix(mt, "application/octet-stream") || strings.HasPrefix(mt, "text/plain") {
		if byExt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); byExt != "" {
			if strings.HasPrefix(mt, "text/plain") && !strings.HasPrefix(byExt, "text/") {
				return mt // don't let an extension upgrade text into something active
			}
			return byExt
		}
	}
	return mt
}

// inlineSafe types are shown in the browser; everything else downloads.
func inlineSafe(mt string) bool {
	base, _, _ := strings.Cut(mt, ";")
	switch {
	case strings.HasPrefix(base, "image/") && base != "image/svg+xml":
		return true
	case strings.HasPrefix(base, "video/"), strings.HasPrefix(base, "audio/"):
		return true
	case base == "text/plain", base == "application/pdf":
		return true
	}
	return false
}

// Serve handles GET /u/{token}/{name}. Links are public: they get posted to IRC.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	up, err := s.st.UploadByToken(r.Context(), token)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(s.path(up.Token))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "public, max-age=86400")
	mt := up.MIME
	disposition := "attachment"
	if inlineSafe(mt) {
		disposition = "inline"
	}
	if strings.HasPrefix(mt, "text/") {
		mt = "text/plain; charset=utf-8" // never render uploaded HTML/JS
	}
	h.Set("Content-Type", mt)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": up.Name}))
	http.ServeContent(w, r, "", time.UnixMilli(up.CreatedAt), f)
}

// RunJanitor removes expired uploads and orphans every interval until ctx ends.
func (s *Service) RunJanitor(ctx context.Context, interval time.Duration) {
	s.sweep(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep(ctx)
		}
	}
}

func (s *Service) sweep(ctx context.Context) {
	removed := 0
	if ttl := s.cfg.Now().Public.UploadTTL.Duration; ttl > 0 {
		expired, _ := s.st.ExpiredGuestUploads(ctx, time.Now().Add(-ttl).UnixMilli())
		for _, tok := range expired {
			if err := os.Remove(s.path(tok)); err == nil || errors.Is(err, os.ErrNotExist) {
				s.st.DeleteUpload(ctx, tok)
				removed++
			}
		}
	}
	if ttl := s.cfg.Now().Uploads.TTL.Duration; ttl > 0 {
		expired, err := s.st.ExpiredUploads(ctx, time.Now().Add(-ttl).UnixMilli())
		if err != nil {
			log.Printf("janitor: %v", err)
			return
		}
		for _, tok := range expired {
			if err := os.Remove(s.path(tok)); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("janitor: remove %s: %v", tok, err)
				continue
			}
			s.st.DeleteUpload(ctx, tok)
			removed++
		}
	}
	// Orphans: rows without a file, and files without a row.
	tokens, err := s.st.AllUploadTokens(ctx)
	if err != nil {
		log.Printf("janitor: %v", err)
		return
	}
	known := make(map[string]bool, len(tokens))
	for _, tok := range tokens {
		known[tok] = true
		if _, err := os.Stat(s.path(tok)); errors.Is(err, os.ErrNotExist) {
			s.st.DeleteUpload(ctx, tok)
			removed++
		}
	}
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		stale := strings.HasPrefix(name, ".upload-") && time.Since(info.ModTime()) > time.Hour // interrupted uploads
		if stale || (!strings.HasPrefix(name, ".") && !known[name]) {
			os.Remove(filepath.Join(s.dir, name))
			removed++
		}
	}
	if removed > 0 {
		log.Printf("janitor: removed %d upload(s)", removed)
	}
}

// LocalPreview answers previews for this server's own /u/ links straight
// from the database and disk. ok=false means "not one of ours".
func (s *Service) LocalPreview(ctx context.Context, u *url.URL) (*preview.Preview, bool) {
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "u" {
		return nil, false
	}
	up, err := s.st.UploadByToken(ctx, parts[1])
	if err != nil {
		return nil, false
	}
	p := &preview.Preview{URL: u.String(), Title: up.Name, Size: up.Size, MIME: up.MIME, Media: "/u/" + up.Token + "/" + url.PathEscape(up.Name)}
	base, _, _ := strings.Cut(up.MIME, ";")
	switch {
	case strings.HasPrefix(base, "image/") && base != "image/svg+xml":
		p.Type = "image"
	case strings.HasPrefix(base, "video/"):
		p.Type = "video"
	case strings.HasPrefix(base, "audio/"):
		p.Type = "audio"
	case strings.HasPrefix(base, "text/"):
		p.Type = "text"
		f, err := os.Open(s.path(up.Token))
		if err != nil {
			return nil, true
		}
		defer f.Close()
		head := make([]byte, 6000)
		n, _ := io.ReadFull(f, head)
		text := strings.ToValidUTF8(string(head[:n]), "�")
		lines := strings.Split(text, "\n")
		if len(lines) > 40 {
			lines = lines[:40]
		}
		p.Text = strings.Join(lines, "\n")
		// count all lines (files are capped by max_size_mb)
		f.Seek(0, io.SeekStart)
		total, buf := 0, make([]byte, 64<<10)
		var last byte = '\n'
		for {
			k, err := f.Read(buf)
			for _, c := range buf[:k] {
				if c == '\n' {
					total++
				}
			}
			if k > 0 {
				last = buf[k-1]
			}
			if err != nil {
				break
			}
		}
		if last != '\n' {
			total++
		}
		p.Lines = total
	default:
		return nil, true // ours, but nothing to show
	}
	return p, true
}

// isText: UTF-8 without NUL bytes, whatever the file is called.
func isText(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && utf8.Valid(b) && !bytes.ContainsRune(b, 0)
}

// HandleGuestUpload accepts one multipart "file" field from a /public guest,
// within [public] upload_max_mb and upload_quota_mb per IP per upload_ttl. With
// uploads off, only text, up to paste_max_kb.
func (s *Service) HandleGuestUpload(w http.ResponseWriter, r *http.Request, ip string) {
	pc := s.cfg.Now().Public
	max := pc.UploadMaxMB << 20
	if !pc.Uploads {
		max = pc.PasteMaxKB << 10
	}
	r.Body = http.MaxBytesReader(w, r.Body, max+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart upload"})
		return
	}
	var part interface {
		io.Reader
		FileName() string
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no file in upload"})
			return
		}
		if p.FormName() == "file" {
			part = p
			break
		}
	}
	tmp, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "storage error"})
		return
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(part, max+1))
	tmp.Close()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "upload interrupted"})
		return
	}
	if !pc.Uploads && n > max {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("Text is larger than %d KB.", pc.PasteMaxKB)})
		return
	}
	if !pc.Uploads && !isText(tmp.Name()) {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": i18n.T("Guests can only send text here, not files.")})
		return
	}
	if n > max {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("File is larger than %d MB.", pc.UploadMaxMB)})
		return
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	if quota := pc.UploadQuotaMB << 20; quota > 0 {
		used, _, err := s.st.GuestUsage(r.Context(), ip, time.Now().Add(-pc.UploadTTL.Duration).UnixMilli())
		if err != nil || used+n > quota {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": fmt.Sprintf("Guests can upload up to %d MB every %d hours; try again later.", pc.UploadQuotaMB, int(pc.UploadTTL.Hours()))})
			return
		}
	}
	tok := make([]byte, 12)
	rand.Read(tok)
	token := base64.RawURLEncoding.EncodeToString(tok)
	name := cleanName(part.FileName())
	mt := sniff(tmp.Name(), name)
	if !pc.Uploads { // no scripts or pages, whatever it's called
		mt = "text/plain; charset=utf-8"
		if !strings.EqualFold(filepath.Ext(name), ".txt") {
			name += ".txt"
		}
	}
	if err := os.Rename(tmp.Name(), s.path(token)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "storage error"})
		return
	}
	if err := s.st.AddGuestUpload(r.Context(), &store.GuestUpload{Token: token, IP: ip, Name: name, MIME: mt, Size: n}); err != nil {
		os.Remove(s.path(token))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "database error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": s.publicURL(r) + "/u/" + token + "/" + url.PathEscape(name), "name": name, "size": n, "type": mt,
		"note": fmt.Sprintf("Guest uploads are deleted after %d hours.", int(pc.UploadTTL.Hours()))})
}

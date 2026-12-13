package web

import (
	"loungechat/internal/fsutil"
	"loungechat/internal/i18n"

	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"

	_ "golang.org/x/image/webp"
	"loungechat/internal/core"
)

// Own avatars: uploaded in Settings → Account, cropped to a square,
// scaled to 256 px and re-encoded (which drops EXIF/GPS and anything hidden
// in the file): PNG when the picture has transparent pixels, else JPEG
// (smaller for photos). Served publicly at /avatar/<name>.jpg|.png and
// published with METADATA on networks that support it.

const (
	avatarSize      = 256
	avatarMaxInput  = 5 << 20
	avatarMaxPixels = 16_000_000 // decompression bombs
)

var avatarMu sync.Mutex

var avatarNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,40}\.(jpg|png)$`)

func (s *Server) avatarDir() string {
	return filepath.Join(s.cfg.Now().Uploads.Dir, "avatars")
}

func (s *Server) avatarBase(r *http.Request) string {
	if s.cfg.Now().Uploads.PublicURL != "" {
		return strings.TrimRight(s.cfg.Now().Uploads.PublicURL, "/")
	}
	scheme := "http"
	if s.isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) avatarUpload(w http.ResponseWriter, r *http.Request) {
	usr, err := s.sessionUser(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if o := r.Header.Get("Origin"); (o != "" && !sameOrigin(o, r.Host)) || (o == "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") {
		http.Error(w, "cross-origin", http.StatusForbidden)
		return
	}
	us, err := s.mgr.User(usr)
	if err != nil {
		http.Error(w, "load failed", http.StatusInternalServerError)
		return
	}
	if us.AvatarLocked() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("Your avatar was set by an admin and can't be changed.")})
		return
	}
	s.avatarChange(w, r, us)
}

// avatarAdmin: an admin uploads or removes another user's avatar (also
// when it's locked), e.g. to replace an inappropriate one.
func (s *Server) avatarAdmin(w http.ResponseWriter, r *http.Request) {
	usr, err := s.sessionUser(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if o := r.Header.Get("Origin"); (o != "" && !sameOrigin(o, r.Host)) || (o == "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") {
		http.Error(w, "cross-origin", http.StatusForbidden)
		return
	}
	if actor, err := s.st.UserByID(r.Context(), usr.ID); err != nil || !actor.Admin {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("admins only")})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	target, err2 := s.st.UserByID(r.Context(), id)
	if err != nil || err2 != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": i18n.T("no such user")})
		return
	}
	us, err := s.mgr.User(target)
	if err != nil {
		http.Error(w, "load failed", http.StatusInternalServerError)
		return
	}
	s.avatarChange(w, r, us)
}

// avatarChange stores a new avatar for us (POST, multipart "file") or
// removes it (DELETE).
func (s *Server) avatarChange(w http.ResponseWriter, r *http.Request, us *core.UserState) {
	if r.Method == http.MethodDelete {
		avatarMu.Lock()
		defer avatarMu.Unlock()
		old := us.AvatarURLForWeb()
		if err := us.SetAvatar(""); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("database error")})
			return
		}
		s.removeAvatarFile(old)
		writeJSON(w, http.StatusOK, map[string]string{"url": ""})
		return
	}
	avatarMu.Lock() // one avatar change at a time: no orphaned files
	defer avatarMu.Unlock()
	r.Body = http.MaxBytesReader(w, r.Body, avatarMaxInput+1<<16)
	f, _, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T("No image (5 MB at most).")})
		return
	}
	defer f.Close()
	img, alpha, err := decodeAvatar(f)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := fsutil.EnsureDir(s.avatarDir(), 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("storage error")})
		return
	}
	tok := make([]byte, 15)
	rand.Read(tok)
	ext := ".jpg"
	if alpha {
		ext = ".png"
	}
	name := base64.RawURLEncoding.EncodeToString(tok) + ext
	tmp, err := os.CreateTemp(s.avatarDir(), ".new-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("storage error")})
		return
	}
	defer os.Remove(tmp.Name())
	if alpha {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(tmp, img)
	} else {
		err = jpeg.Encode(tmp, img, &jpeg.Options{Quality: 88})
	}
	tmp.Close()
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(s.avatarDir(), name))
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("storage error")})
		return
	}
	old := us.AvatarURLForWeb()
	url := s.avatarBase(r) + "/avatar/" + name
	if err := us.SetAvatar(url); err != nil {
		os.Remove(filepath.Join(s.avatarDir(), name))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("database error")})
		return
	}
	s.removeAvatarFile(old)
	writeJSON(w, http.StatusOK, map[string]string{"url": url})
}

func (s *Server) removeAvatarFile(url string) {
	if i := strings.LastIndex(url, "/avatar/"); i >= 0 {
		if name := url[i+len("/avatar/"):]; avatarNameRe.MatchString(name) {
			os.Remove(filepath.Join(s.avatarDir(), name))
		}
	}
}

// decodeAvatar crops and scales an upload; alpha reports whether the
// result has transparent pixels (then it's kept as PNG).
func decodeAvatar(f io.ReadSeeker) (img image.Image, alpha bool, err error) {
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, false, errors.New(i18n.T("That isn't a JPEG, PNG, GIF or WebP image."))
	}
	if cfg.Width*cfg.Height > avatarMaxPixels || cfg.Width < 1 || cfg.Height < 1 {
		return nil, false, fmt.Errorf("The image is too large (%d×%d).", cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, false, errors.New(i18n.T("The image couldn't be read."))
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x, y := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2 // centre square
	crop := image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+side, y+side)}
	out := image.NewNRGBA(image.Rect(0, 0, avatarSize, avatarSize))
	xdraw.CatmullRom.Scale(out, out.Bounds(), src, crop, xdraw.Src, nil)
	for i := 3; i < len(out.Pix); i += 4 {
		if out.Pix[i] < 0xff {
			return out, true, nil
		}
	}
	return out, false, nil
}

func (s *Server) avatarServe(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !avatarNameRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	if strings.HasSuffix(name, ".png") {
		h.Set("Content-Type", "image/png")
	} else {
		h.Set("Content-Type", "image/jpeg")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "public, max-age=604800, immutable") // a new avatar gets a new name
	h.Set("Access-Control-Allow-Origin", "*")                   // other webchats may show it
	http.ServeFile(w, r, filepath.Join(s.avatarDir(), name))
}

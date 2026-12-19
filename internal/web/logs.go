package web

import (
	"fmt"
	"mime"
	"net/http"
	"strings"

	"loungechat/internal/core"
)

// logsUser is the signed-in user of a log download; nil = already answered.
func (s *Server) logsUser(w http.ResponseWriter, r *http.Request) *core.UserState {
	usr, err := s.sessionUser(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" { // another site can't start a download
		http.Error(w, "cross-origin", http.StatusForbidden)
		return nil
	}
	us, err := s.mgr.User(usr)
	if err != nil {
		http.Error(w, "load failed", http.StatusInternalServerError)
		return nil
	}
	return us
}

// logsZip serves one of the user's own ZIPs (GET /api/logs/zip/{id}), see core/export.go.
func (s *Server) logsZip(w http.ResponseWriter, r *http.Request) {
	us := s.logsUser(w, r)
	if us == nil {
		return
	}
	id := r.PathValue("id")
	f, name, err := us.OpenExport(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	sw := &sentWriter{ResponseWriter: w}
	http.ServeContent(sw, r, "", fi.ModTime(), f)
	if r.Method == http.MethodGet && sw.all(fi.Size()) {
		us.ExportSent(id)
	}
}

// sentWriter sees whether a reply carried a file up to its last byte.
type sentWriter struct {
	http.ResponseWriter
	status int
	n      int64
}

func (w *sentWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *sentWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.n += int64(n)
	return n, err
}

// all: the whole file went out, or a resumed download's last part did.
func (w *sentWriter) all(size int64) bool {
	switch w.status {
	case http.StatusOK:
		return w.n == size
	case http.StatusPartialContent:
		var from, to, total int64
		cr := strings.TrimPrefix(w.Header().Get("Content-Range"), "bytes ")
		if _, err := fmt.Sscanf(cr, "%d-%d/%d", &from, &to, &total); err != nil {
			return false
		}
		return to == size-1 && w.n == to-from+1
	}
	return false
}

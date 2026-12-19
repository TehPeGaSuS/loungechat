package web

import (
	"fmt"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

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

func logsHeader(w http.ResponseWriter, mimeType, name string) {
	h := w.Header()
	h.Set("Content-Type", mimeType)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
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
	logsHeader(w, "application/zip", name)
	sw := &sentWriter{ResponseWriter: w}
	http.ServeContent(sw, r, "", fi.ModTime(), f)
	if r.Method == http.MethodGet && sw.all(fi.Size()) {
		us.ExportSent(id)
	}
}

// logsOne streams one channel or query as text (GET /api/logs/{buffer}).
func (s *Server) logsOne(w http.ResponseWriter, r *http.Request) {
	us := s.logsUser(w, r)
	if us == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("buffer"), 10, 64)
	name := ""
	if err == nil {
		name = us.LogName(id)
	}
	if name == "" { // no such buffer, or someone else's
		http.NotFound(w, r)
		return
	}
	logsHeader(w, "text/plain; charset=utf-8", name+"-"+time.Now().Format("2006-01-02")+".txt")
	if r.Method == http.MethodHead {
		return
	}
	if err := us.WriteLog(r.Context(), w, id); err != nil {
		if r.Context().Err() == nil {
			log.Printf("export: buffer %d: %v", id, err)
		}
		panic(http.ErrAbortHandler) // cut the connection: the browser must not take it for complete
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

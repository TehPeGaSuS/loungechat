// Package web serves the SPA, the login API and the WebSocket.
package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"loungechat/internal/i18n"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"golang.org/x/crypto/bcrypt"

	"loungechat/internal/config"
	"loungechat/internal/core"
	"loungechat/internal/preview"
	"loungechat/internal/radio"
	"loungechat/internal/slap"
	"loungechat/internal/store"
	"loungechat/internal/uploads"
)

//go:embed all:dist
var distFS embed.FS

const cookieName = "loungechat_session"

type Server struct {
	brandLogo, brandIcon, brandStatus brandImage
	pv                                *preview.Fetcher // link previews, while [previews] is enabled
	up                                *uploads.Service // nil when uploads are disabled
	cfg                               *config.Config
	st                                *store.Store
	mgr                               *core.Manager

	inflight slots // concurrent proxy streams / uploads per IP bucket

	// crude per-IP login throttling
	failMu sync.Mutex
	fails  map[string][]time.Time

	avatars *preview.Fetcher // image-only proxy for other people's avatars

	// per-IP request counts for /public guests (previews, avatars)
	guestMu  sync.Mutex
	guestHit map[string][]time.Time

	// open WebSockets by session token, closed when the session ends
	liveMu sync.Mutex
	live   map[string]map[*int]context.CancelFunc
}

func (s *Server) liveAdd(token string, cancel context.CancelFunc) func() {
	k := new(int)
	s.liveMu.Lock()
	if s.live == nil {
		s.live = map[string]map[*int]context.CancelFunc{}
	}
	if s.live[token] == nil {
		s.live[token] = map[*int]context.CancelFunc{}
	}
	s.live[token][k] = cancel
	s.liveMu.Unlock()
	return func() {
		s.liveMu.Lock()
		delete(s.live[token], k)
		if len(s.live[token]) == 0 {
			delete(s.live, token)
		}
		s.liveMu.Unlock()
	}
}

// endSession deletes a session and closes its open WebSockets.
func (s *Server) endSession(ctx context.Context, token string) {
	s.st.DeleteSession(ctx, token)
	s.liveMu.Lock()
	for _, c := range s.live[token] {
		c()
	}
	s.liveMu.Unlock()
}

// endUserSessions ends all of a user's sessions except keep ("" = all).
func (s *Server) endUserSessions(ctx context.Context, userID int64, keep string) error {
	toks, err := s.st.SessionTokens(ctx, userID)
	if err != nil {
		return err
	}
	for _, t := range toks {
		if t != keep {
			s.endSession(ctx, t)
		}
	}
	return nil
}

func init() {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

func New(cfg *config.Config, st *store.Store, mgr *core.Manager, up *uploads.Service) *Server {
	srv := &Server{cfg: cfg, st: st, mgr: mgr, up: up, fails: map[string][]time.Time{}, avatars: preview.New()}
	srv.brandLogo.what, srv.brandIcon.what, srv.brandStatus.what = "logo", "icon", "status_icon"
	srv.brandLogo.size, srv.brandIcon.size, srv.brandStatus.size = -1, -1, -1
	srv.logo() // report mistakes at startup
	srv.icon()
	srv.statusIcon()
	srv.pv = preview.New() // only used while [previews] is enabled
	if up != nil {
		srv.pv.Local = up.LocalPreview
	}
	return srv
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("POST /api/account/delete", s.deleteAccount)
	mux.HandleFunc("POST /api/invite", s.invite)
	mux.HandleFunc("GET /api/config", s.publicConfig)
	mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	// [slap] and [previews] are looked at per request: a reload changes them
	var slapMu sync.Mutex
	slapFile := s.cfg.Now().Slap.File
	slaps := slap.New(slapFile)
	mux.HandleFunc("GET /api/slaps", func(w http.ResponseWriter, r *http.Request) {
		c := s.cfg.Now().Slap
		if !c.Enabled {
			http.NotFound(w, r)
			return
		}
		slapMu.Lock()
		if c.File != slapFile {
			slapFile, slaps = c.File, slap.New(c.File)
		}
		src := slaps
		slapMu.Unlock()
		writeJSON(w, http.StatusOK, src.Get())
	})
	mux.HandleFunc("GET /api/radio", s.radioTitle(radio.New()))
	mux.HandleFunc("GET /branding/logo", func(w http.ResponseWriter, r *http.Request) { s.logo().serve(w, r, "public, max-age=3600") })
	mux.HandleFunc("GET /branding/icon", func(w http.ResponseWriter, r *http.Request) { s.icon().serve(w, r, "public, max-age=3600") })
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		u, err := s.sessionUser(r)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("not logged in")})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"username": u.Username, "admin": u.Admin})
	})
	mux.HandleFunc("GET /ws", s.ws)
	mux.HandleFunc("GET /ws/guest/{n}", s.guestRelay)
	mux.HandleFunc("GET /api/public/check/{n}", s.guestCheck)
	previews := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.cfg.Now().Previews.Enabled {
				http.NotFound(w, r)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/preview", previews(func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedInOrGuest(r, 30) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("not logged in")})
			return
		}
		p, err := s.pv.Get(r.Context(), r.URL.Query().Get("url"))
		if err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		writeJSON(w, http.StatusOK, p)
	}))
	mux.HandleFunc("GET /api/proxy", previews(func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedInOrGuest(r, 60) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		s.inflight.limit(w, "proxy "+ipBucket(s.clientIP(r)), 16, func() { s.pv.Proxy(w, r) })
	}))
	mux.HandleFunc("GET /api/logs/zip/{id}", s.logsZip)
	mux.HandleFunc("POST /api/avatar", s.avatarUpload)
	mux.HandleFunc("DELETE /api/avatar", s.avatarUpload)
	mux.HandleFunc("POST /api/admin/avatar/{id}", s.avatarAdmin)
	mux.HandleFunc("GET /avatar/{name}", s.avatarServe)
	// IRCCloud-style: lc<id> idents ([identd] ident = "id") map to this
	mux.HandleFunc("GET /avatar-redirect/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		url := ""
		q := r.URL.Query()
		verify := q.Has("nick")
		if verify { // ?network=<public network>&nick=: only if that nick there is this user right now
			host := ""
			for _, pn := range s.cfg.Now().Public.Networks {
				if pn.Name == q.Get("network") {
					host = pn.Host
				}
			}
			if live, ok := s.mgr.LiveUser(host, q.Get("nick")); host == "" || !ok || live != id {
				err = errors.New("not this instance's user")
			}
		}
		if err == nil {
			url = s.st.Avatar(r.Context(), id)
		}
		if url == "" {
			http.NotFound(w, r)
			return
		}
		if verify {
			w.Header().Set("Cache-Control", "no-store") // nicks change hands
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		// only ever to this server's own file: the stored URL's host came
		// from the uploader's request, so it isn't trusted
		name := path.Base(url)
		if i := strings.IndexAny(name, "?#"); i >= 0 {
			name = name[:i]
		}
		if name == "" || name == "." || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") != "" {
			http.NotFound(w, r)
			return
		}
		base := strings.TrimRight(s.cfg.Now().Uploads.PublicURL, "/")
		http.Redirect(w, r, base+"/avatar/"+name, http.StatusFound)
	})
	mux.HandleFunc("GET /api/avatar-img", func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedInOrGuest(r, 120) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		s.avatars.ProxyAvatar(w, r)
	})
	if s.up != nil {
		mux.HandleFunc("POST /api/upload", func(w http.ResponseWriter, r *http.Request) {
			u, err := s.sessionUser(r)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("not logged in")})
				return
			}
			// CSRF: the cookie is SameSite=Lax, but also require same-origin fetches.
			if o := r.Header.Get("Origin"); (o != "" && !sameOrigin(o, r.Host)) || (o == "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("cross-origin upload")})
				return
			}
			s.inflight.limit(w, "upload "+ipBucket(s.clientIP(r)), 3, func() { s.up.HandleUpload(w, r, u) })
		})
		mux.HandleFunc("POST /api/public/upload", func(w http.ResponseWriter, r *http.Request) {
			if pc := s.cfg.Now().Public; !pc.Enabled || (!pc.Uploads && !pc.Pastes) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("Guest uploads are disabled.")})
				return
			}
			if o := r.Header.Get("Origin"); (o != "" && !sameOrigin(o, r.Host)) || (o == "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("cross-origin upload")})
				return
			}
			ip := s.clientIP(r)
			s.inflight.limit(w, "upload "+ipBucket(ip), 3, func() { s.up.HandleGuestUpload(w, r, ipBucket(ip)) })
		})
		mux.HandleFunc("GET /u/{token}/{name}", s.up.Serve)
		mux.HandleFunc("GET /u/{token}", s.up.Serve)
	}
	sub, _ := fs.Sub(distFS, "dist")
	files := http.FileServerFS(sub)
	// Plugin pages. Served sandboxed (opaque origin): they can't read
	// LoungeChat's cookies or call its API as the user.
	pluginPage := func(w http.ResponseWriter, r *http.Request) {
		var us *core.UserState
		// pages opened from another site are anonymous (plugin GETs that
		// change state can't be triggered by a link elsewhere)
		if u, err := s.sessionUser(r); err == nil && r.Header.Get("Sec-Fetch-Site") != "cross-site" {
			us, _ = s.mgr.User(u)
		}
		if r.Method == http.MethodPost && us != nil {
			if o := r.Header.Get("Origin"); o != "" && o != "null" && !sameOrigin(o, r.Host) {
				us = nil // cross-site posts are anonymous
			}
		}
		body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		resp, err := s.mgr.PluginHTTP(r.PathValue("name"), us, r.Method, r.PathValue("path"), r.URL.RawQuery, body)
		if err != nil {
			code := http.StatusBadGateway
			switch err.Error() {
			case "not found":
				code = http.StatusNotFound
			case "forbidden":
				code = http.StatusForbidden
			}
			http.Error(w, err.Error(), code)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups allow-downloads; default-src 'self' data: blob: 'unsafe-inline'; img-src * data: blob:; media-src * data: blob:; connect-src 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Type", resp.ContentType)
		if resp.Cache != "" {
			h.Set("Cache-Control", resp.Cache)
		} else {
			h.Set("Cache-Control", "no-store")
		}
		if localPath(resp.Location) {
			h.Set("Location", resp.Location)
		}
		if resp.Status < 200 || resp.Status > 599 {
			resp.Status = 200
		}
		w.WriteHeader(resp.Status)
		w.Write(resp.Body)
	}
	mux.HandleFunc("GET /plugins/{name}/{path...}", pluginPage)
	mux.HandleFunc("POST /plugins/{name}/{path...}", pluginPage)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/" && r.URL.RawQuery == "":
			// the only mode on, or the bouncer (also when both are on: the
			// login page links to /public)
			to := "/private"
			if !s.cfg.Now().Private.Enabled {
				to = "/public"
			}
			http.Redirect(w, r, to, http.StatusFound)
			return
		case p == "/public" || p == "/private" || p == "/invite":
			if (p == "/public" && !s.cfg.Now().Public.Enabled) || (p != "/public" && !s.cfg.Now().Private.Enabled) {
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
			r = r.Clone(r.Context())
			r.URL.Path = "/" // the same app; it picks the mode from the address
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			// the file name carries the content hash. The emoji picker needs
			// an ETag: without one it hashes the data with crypto.subtle,
			// which browsers only offer over HTTPS, and stays empty on http://
			etag := `"` + path.Base(r.URL.Path) + `"`
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if f := s.ownIcon(r.URL.Path); f != nil {
			f.serve(w, r, "no-cache") // the address stays the same when the image changes
			return
		}
		if r.URL.Path == "/" {
			if page, err := fs.ReadFile(sub, "index.html"); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				io.WriteString(w, s.brandPage(string(page)))
				return
			}
		}
		if r.URL.Path == "/sw.js" {
			if sw, err := fs.ReadFile(sub, "sw.js"); err == nil {
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				io.WriteString(w, s.brandIcons(string(sw)))
				return
			}
		}
		if serveGzip(w, r, sub) {
			return
		}
		files.ServeHTTP(w, r)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// clientIP is the browser's address; with trust_proxy, the last X-Forwarded-For hop.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.Now().TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) throttled(ip string) bool {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	ip = ipBucket(ip)
	cutoff := time.Now().Add(-10 * time.Minute)
	recent := s.fails[ip][:0]
	for _, t := range s.fails[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(s.fails, ip)
		return false
	}
	s.fails[ip] = recent
	return len(recent) >= 10
}

func (s *Server) recordFail(ip string) {
	s.failMu.Lock()
	if len(s.fails) > 100000 {
		clear(s.fails) // address rotation: start over rather than grow
	}
	s.fails[ipBucket(ip)] = append(s.fails[ipBucket(ip)], time.Now())
	s.failMu.Unlock()
}

// dummyHash keeps login timing similar for unknown users.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("x"), bcrypt.DefaultCost)

// guestOK lets a /public guest through up to n requests a minute per IP.
func (s *Server) guestOK(r *http.Request, n int) bool {
	if !s.cfg.Now().Public.Enabled {
		return false
	}
	ip := ipBucket(s.clientIP(r)) // one IPv6 /64 counts as one guest
	now := time.Now()
	s.guestMu.Lock()
	defer s.guestMu.Unlock()
	if s.guestHit == nil {
		s.guestHit = map[string][]time.Time{}
	}
	if len(s.guestHit) > 10000 { // drop only entries idle for a minute
		for k, ts := range s.guestHit {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= time.Minute {
				delete(s.guestHit, k)
			}
		}
	}
	hits := s.guestHit[ip][:0]
	for _, t := range s.guestHit[ip] {
		if now.Sub(t) < time.Minute {
			hits = append(hits, t)
		}
	}
	if len(hits) >= n {
		s.guestHit[ip] = hits
		return false
	}
	s.guestHit[ip] = append(hits, now)
	return true
}

// loggedInOrGuest: a session, or a rate-limited /public guest.
func (s *Server) loggedInOrGuest(r *http.Request, n int) bool {
	if _, err := s.sessionUser(r); err == nil {
		return true
	}
	return s.guestOK(r, n)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Now().Private.Enabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T("Accounts are disabled on this server.")})
		return
	}
	ip := s.clientIP(r)
	if s.throttled(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": i18n.T("Too many failed logins, try again later.")})
		return
	}
	var req struct{ Username, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T("bad request")})
		return
	}
	u, err := s.st.UserByName(r.Context(), req.Username)
	hash := dummyHash
	if err == nil {
		hash = []byte(u.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(req.Password)) != nil || err != nil {
		s.recordFail(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("Invalid username or password.")})
		return
	}
	if u.SuspendedAt > 0 { // only told with the right password
		writeJSON(w, http.StatusForbidden, map[string]string{"error": core.ErrSuspended.Error(), "reason": u.SuspendReason})
		return
	}
	s.startSession(w, r, u, ip)
}

// startSession logs the browser in.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User, ip string) {
	buf := make([]byte, 32)
	rand.Read(buf)
	token := base64.RawURLEncoding.EncodeToString(buf)
	if err := s.st.CreateSession(r.Context(), token, u.ID, ip, r.UserAgent()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T("session error")})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true,
		Secure: s.cfg.Now().SecureCookies || s.isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 180 * 24 * 3600})
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.endSession(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]string{})
}

func (s *Server) publicConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"defaultNetwork": s.cfg.Now().DefaultNetwork,
		"private":        s.cfg.Now().Private.Enabled,
		"deleteAccount":  s.cfg.Now().Private.DeleteAccount,
		"public": func() any {
			pc := s.cfg.Now().Public
			if !pc.Enabled {
				return nil
			}
			// the ident for direct connections; relayed ones get it from the server
			// per network (the same guest gets a different ident on each)
			idents := map[string]string{}
			if s.cfg.Now().TrustProxy || r.Header.Get("X-Forwarded-For") == "" { // else it's the proxy's IP
				for _, n := range pc.Networks {
					idents[n.Name] = s.mgr.GuestIdent(s.clientIP(r), n.Host)
				}
			}
			return map[string]any{"idents": idents, "nick": pc.Nick, "networks": pc.Networks, "uploads": pc.Uploads && s.up != nil, "pastes": (pc.Uploads || pc.Pastes) && s.up != nil, "pasteMaxKB": pc.PasteMaxKB,
				"uploadMaxMB": pc.UploadMaxMB, "uploadHours": int(pc.UploadTTL.Hours())}
		}(),
		"lockedNetworks": func() any {
			if !s.cfg.Now().Networks.Lock {
				return nil
			}
			return s.cfg.Now().Networks.Allowed
		}(),
		"uploads":     s.up != nil,
		"uploadMaxMB": s.cfg.Now().Uploads.MaxSizeMB,
		"uploadProviders": func() any {
			if s.up == nil {
				return []any{}
			}
			return s.up.Providers()
		}(),
		"pmReply": core.DefaultPMReply, "pasteLines": s.cfg.Now().Uploads.PasteLines,
		"previews":       s.cfg.Now().Previews.Enabled,
		"slap":           s.cfg.Now().Slap.Enabled,
		"vapidPublicKey": func() string { k, _ := s.mgr.VAPID(); return k }(),
		"radio":          s.radioConfig(),
		"brand":          s.brandConfig(),
		"version":        core.Version,
	})
}

// isHTTPS reports whether the browser reached us over HTTPS: directly, or
// through a trusted proxy that says so. The session cookie is then Secure
// even when secure_cookies was forgotten.
func (s *Server) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || (s.cfg.Now().TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
}

func sameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, host)
}

func (s *Server) sessionUser(r *http.Request) (*store.User, error) {
	if !s.cfg.Now().Private.Enabled { // guest-only server: sessions are off too
		return nil, errors.New("private mode is off")
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, err
	}
	return s.st.SessionUser(r.Context(), c.Value)
}

// clientMsg is a client→server WebSocket message.
type clientMsg struct {
	Type     string         `json:"type"`
	BufferID int64          `json:"bufferId"`
	Text     string         `json:"text"`
	ReplyTo  string         `json:"replyTo"`
	Remove   bool           `json:"remove"`
	Before   int64          `json:"before"`
	Limit    int            `json:"limit"`
	MsgID    int64          `json:"msgId"`
	Network  *store.Network `json:"network"`
	ID       int64          `json:"networkId"`
	UploadID int64          `json:"uploadId"`
	Networks []int64        `json:"networks"` // plugin_set: nil = unchanged, [] = all
	// Web Push / focus
	Endpoint string          `json:"endpoint"`
	P256dh   string          `json:"p256dh"`
	Auth     string          `json:"auth"`
	Label    string          `json:"label"`
	Focused  bool            `json:"focused"`
	Popups   *bool           `json:"popups"`
	Muted    bool            `json:"muted"`
	Settings json.RawMessage `json:"settings"`
	Old      string          `json:"old"`
	New      string          `json:"new"`
	Session  string          `json:"session"`
	// admin ops
	UserID    int64  `json:"userId"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	Admin     bool   `json:"admin"`
	IP        string `json:"ip"`
	Max       int    `json:"max"` // admin_max_networks: -1 = server default; admin_invite_add: days
	InviteID  int64  `json:"inviteId"`
	RequestID int64  `json:"requestId"`
	OtherID   int64  `json:"otherId"` // admin_address_ok: the second account
	// network_cert
	PEM      string `json:"pem"`
	Generate bool   `json:"generate"`
	// ignore_add
	Mask     string `json:"mask"`
	Duration string `json:"duration"`
	Channels string `json:"channels"`
	Note     string `json:"note"`
	// plugin_set
	Plugin  string `json:"plugin"`
	Enabled bool   `json:"enabled"`
}

// guestCheck tells a guest why their browser couldn't reach a network
// directly (see core.CheckGuestNetwork).
func (s *Server) guestCheck(w http.ResponseWriter, r *http.Request) {
	i, err := strconv.Atoi(r.PathValue("n"))
	pub := s.cfg.Now().Public // one snapshot: a reload can't shrink it mid-check
	if err != nil || !pub.Enabled || i < 0 || i >= len(pub.Networks) || pub.Networks[i].Relay {
		http.NotFound(w, r)
		return
	}
	// one check at a time per IP and a few overall: each one connects out
	s.inflight.limit(w, "check "+ipBucket(s.clientIP(r)), 1, func() {
		s.inflight.limit(w, "check", 5, func() {
			if !s.guestOK(r, 20) {
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": i18n.T("Too many requests at once, try again shortly.")})
				return
			}
			scheme := "http://"
			if s.isHTTPS(r) {
				scheme = "https://"
			}
			writeJSON(w, http.StatusOK, map[string]string{"result": core.CheckGuestNetwork(r.Context(), pub.Networks[i].URL, scheme+r.Host)})
		})
	})
}

// maxRelayed bounds all relayed guest connections together.
const maxRelayed = 1000

// guestRelay is where a /public guest's browser connects for a network
// that's reached through this server (see core.GuestRelay).
func (s *Server) guestRelay(w http.ResponseWriter, r *http.Request) {
	i, err := strconv.Atoi(r.PathValue("n"))
	pub := s.cfg.Now().Public // one snapshot: a reload can't shrink it mid-check
	if err != nil || !pub.Enabled || i < 0 || i >= len(pub.Networks) || !pub.Networks[i].Relay {
		http.NotFound(w, r)
		return
	}
	n := &pub.Networks[i]
	if !s.cfg.Now().TrustProxy && r.Header.Get("X-Forwarded-For") != "" {
		// every guest would have the proxy's IP, in WEBIRC (often 127.0.0.1,
		// which ircds tend to exempt from bans) or in the hashed ident
		log.Printf("guest relay refused: the request came through a reverse proxy but trust_proxy is off, so the guest's IP is unknown")
		http.Error(w, "server misconfigured", http.StatusInternalServerError)
		return
	}
	// Same-origin check is done by websocket.Accept, as in ws.
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"text.ircv3.net"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	ip := s.clientIP(r)
	key := "relay " + ipBucket(ip)
	if !s.inflight.take(key, s.cfg.Now().Public.RelayMaxPerIP) {
		c.Close(core.RelayTooMany, "too many connections")
		return
	}
	defer s.inflight.give(key)
	if !s.inflight.take("relay", maxRelayed) {
		c.Close(core.RelayTooMany, "too many connections")
		return
	}
	defer s.inflight.give("relay")
	s.mgr.GuestRelay(r.Context(), c, n, ip)
}

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	usr, err := s.sessionUser(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ck, _ := r.Cookie(cookieName)
	token := ck.Value
	// Same-origin check is done by websocket.Accept (OriginPatterns unset).
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	c.SetReadLimit(64 * 1024)
	us, err := s.mgr.User(usr)
	if err != nil {
		c.Close(websocket.StatusInternalError, "load failed")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer s.liveAdd(token, cancel)()
	client := us.Attach(s.clientIP(r))
	defer us.Detach(client)

	send := make(chan core.Event, 16) // direct replies (history, errors)
	go func() {
		defer cancel()
		if err := wsjson.Write(ctx, c, us.Snapshot()); err != nil {
			return
		}
		ping := time.NewTicker(30 * time.Second)
		defer ping.Stop()
		for {
			var ev core.Event
			select {
			case <-ctx.Done():
				return
			case <-client.Closed:
				c.Close(websocket.StatusPolicyViolation, "too slow")
				return
			case <-ping.C:
				pctx, pc := context.WithTimeout(ctx, 20*time.Second)
				err := c.Ping(pctx)
				pc()
				if err != nil {
					return
				}
				continue
			case ev = <-client.C:
			case ev = <-send:
			}
			wctx, wc := context.WithTimeout(ctx, 30*time.Second)
			err := wsjson.Write(wctx, c, ev)
			wc()
			if err != nil {
				return
			}
		}
	}()

	for {
		var m clientMsg
		if err := wsjson.Read(ctx, c, &m); err != nil {
			var ce websocket.CloseError
			// closed without a goodbye (page reloaded, phone asleep): not an error
			gone := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET)
			if !errors.As(err, &ce) && !gone && ctx.Err() == nil {
				log.Printf("ws read (%s): %v", usr.Username, err)
			}
			return
		}
		var ev *core.Event
		var opErr error
		switch m.Type {
		case "input":
			opErr = us.Input(m.BufferID, m.Text, m.ReplyTo)
		case "react":
			opErr = us.React(m.BufferID, m.ReplyTo, m.Text, m.Remove)
		case "thread":
			ev, opErr = us.Thread(m.BufferID, m.Text)
		case "search":
			h, err := us.Search(m.Text, m.ID, m.BufferID, m.Before)
			ev, opErr = &h, err
		case "highlights":
			h, err := us.Highlights(m.Before)
			ev, opErr = &h, err
		case "around":
			h, err := us.Around(m.BufferID, m.MsgID)
			ev, opErr = &h, err
		case "history":
			h, err := us.History(m.BufferID, m.Before, m.Limit)
			ev, opErr = &h, err
		case "read":
			us.MarkRead(m.BufferID, m.MsgID)
		case "read_all": // networkId: one network, 0 = all
			us.MarkAllRead(m.ID)
		case "typing":
			us.SendTyping(m.BufferID, m.Text)
		case "chan_modes":
			opErr = us.AskModes(m.BufferID)
		case "close":
			opErr = us.CloseBuffer(m.BufferID)
		case "network_add":
			if m.Network == nil {
				opErr = errors.New(i18n.T("missing network"))
			} else {
				opErr = us.AddNetwork(m.Network, s.clientIP(r))
			}
		case "network_edit":
			if m.Network == nil {
				opErr = errors.New(i18n.T("missing network"))
			} else {
				opErr = us.EditNetwork(m.Network)
			}
		case "pin":
			opErr = us.SetPinned(m.BufferID, m.Muted) // reuses the boolean field
		case "mute":
			opErr = us.SetMuted(m.BufferID, m.Muted)
		case "history_clear":
			opErr = us.ClearHistory(m.BufferID)
		case "settings_set":
			if len(m.Settings) > 64*1024 {
				opErr = errors.New(i18n.T("settings too large"))
			} else {
				opErr = us.SetSettings(m.Settings)
			}
		case "password":
			opErr = s.changePassword(context.WithValue(r.Context(), tokenKey{}, token), usr, m.Old, m.New)
			if opErr == nil {
				ev = &core.Event{Type: "password_changed"}
			}
		case "sessions":
			list, err := s.sessionList(r.Context(), usr.ID, token)
			ev, opErr = &core.Event{Type: "sessions", Sessions: list}, err
		case "session_revoke":
			opErr = s.revokeSession(r.Context(), usr.ID, token, m.Session)
			if opErr == nil {
				list, _ := s.sessionList(r.Context(), usr.ID, token)
				ev = &core.Event{Type: "sessions", Sessions: list}
			}
		case "focus":
			var f *core.Focus
			if m.Focused {
				// a page from before 0.2.4 says no more than this: no push to it
				f = &core.Focus{BufferID: m.BufferID, Session: token, Popups: m.Popups == nil || *m.Popups}
			}
			us.SetFocus(client, f)
		case "push_subscribe":
			if !strings.HasPrefix(m.Endpoint, "https://") || len(m.Endpoint) > 1024 || m.P256dh == "" || m.Auth == "" || len(m.P256dh) > 200 || len(m.Auth) > 100 {
				opErr = errors.New(i18n.T("bad push subscription"))
			} else {
				label := m.Label
				if len(label) > 100 {
					label = label[:100]
				}
				opErr = s.st.AddPushSub(r.Context(), store.PushSub{UserID: usr.ID, Endpoint: m.Endpoint, P256dh: m.P256dh, Auth: m.Auth, Label: label, Session: token})
			}
		case "push_keep": // sent when LoungeChat opens on a device that has push on
			opErr = s.st.KeepPushSub(r.Context(), usr.ID, m.Endpoint, token)
		case "push_unsubscribe":
			opErr = s.st.DeletePushSub(r.Context(), usr.ID, m.Endpoint)
		case "admin_uploads", "admin_upload_delete": // every file on this server, for admins
			if s.up == nil {
				opErr = errors.New(i18n.T("uploads are disabled"))
				break
			}
			if a, err := s.st.UserByID(r.Context(), usr.ID); err != nil || !a.Admin { // fresh, like adminOp
				opErr = errors.New(i18n.T("admins only"))
				break
			}
			if m.Type == "admin_upload_delete" {
				if n, err := s.up.DeleteAny(r, m.Text); err != nil {
					opErr = err
				} else if n > 0 {
					log.Printf("uploads: admin %s deleted %d file(s) (%s)", usr.Username, n, m.Text)
				}
			}
			if opErr == nil {
				list, err := s.up.All(r)
				if opErr = err; err == nil {
					ev = &core.Event{Type: "admin_uploads", AdminUploads: list}
				}
			}
		case "export_start":
			opErr = us.PrepareExport(m.ID, m.Text) // 0 = every network; Text: time zone
		case "export_delete":
			opErr = us.DeleteExport(m.Text)
		case "export_info":
			us.SendExports()
		case "purge_preview", "purge": // delete old history: Limit days, Text db|text|both, Admin = every account
			if m.Admin {
				if a, err := s.st.UserByID(r.Context(), usr.ID); err != nil || !a.Admin { // fresh, like adminOp
					opErr = errors.New(i18n.T("admins only"))
					break
				}
			}
			// can take a while: don't hold up this connection's other messages,
			// and finish even if the tab is closed
			go func(m clientMsg) {
				pctx := context.WithoutCancel(ctx)
				if m.Type == "purge_preview" {
					pctx = ctx
				}
				ev := core.Event{Type: "purge"}
				p, err := us.Purge(pctx, m.Limit, m.Text, m.Admin, m.Type == "purge")
				if ev.Purge = p; err != nil {
					ev = core.Event{Type: "error", Error: err.Error(), Re: m.Type}
				}
				select {
				case send <- ev:
				case <-ctx.Done():
				}
			}(m)
		case "uploads", "upload_delete":
			if s.up == nil {
				opErr = errors.New(i18n.T("uploads are disabled"))
				break
			}
			if m.Type == "upload_delete" {
				opErr = s.up.DeleteMine(r, usr.ID, m.Text) // Text: token, or "*" for all
			}
			if opErr == nil {
				list, used, quota, err := s.up.Mine(r, usr.ID)
				if opErr = err; err == nil {
					ev = &core.Event{Type: "uploads", Uploads: list, UploadUsed: used, UploadQuota: quota}
				}
			}
		case "remote_uploads", "remote_upload_delete":
			if s.up == nil {
				opErr = errors.New(i18n.T("uploads are disabled"))
				break
			}
			if m.Type == "remote_upload_delete" {
				dctx, dc := context.WithTimeout(r.Context(), 20*time.Second)
				opErr = s.up.DeleteRemote(dctx, usr.ID, m.UploadID)
				dc()
			}
			if opErr == nil {
				list, err := s.st.RemoteUploads(r.Context(), usr.ID)
				if opErr = err; err == nil {
					ev = &core.Event{Type: "remote_uploads", RemoteUploads: list}
				}
			}
		case "plugin_list":
			ev = us.PluginList()
		case "plugin_set":
			vals := map[string]any{}
			json.Unmarshal(m.Settings, &vals)
			if opErr = us.SetPlugin(m.Plugin, m.Enabled, vals, m.Networks); opErr == nil {
				ev = us.PluginList()
			}
		case "ignore_list":
			ev, opErr = us.IgnoreList(m.ID)
		case "ignore_add", "ignore_remove":
			if m.Type == "ignore_add" {
				opErr = us.AddIgnore(m.ID, m.Mask, m.Duration, m.Channels, m.Note)
			} else {
				opErr = us.RemoveIgnore(m.ID, m.UserID, "")
			}
			if opErr == nil {
				ev, opErr = us.IgnoreList(m.ID)
			}
		case "pm_list":
			ev, opErr = us.PMList(m.ID)
		case "user_info":
			ev, opErr = us.UserInfo(m.ID, m.Username)
		case "pm_accept", "pm_allow", "pm_dismiss", "pm_revoke":
			switch m.Type {
			case "pm_accept":
				opErr = us.PMAccept(m.ID, m.Username)
			case "pm_allow":
				opErr = us.PMAllow(m.ID, m.Username, true)
			case "pm_revoke":
				opErr = us.PMAllow(m.ID, m.Username, false)
			case "pm_dismiss":
				opErr = us.PMDismiss(m.ID, m.Username)
			}
			if opErr == nil {
				ev, opErr = us.PMList(m.ID)
			}
		case "network_pmblock":
			opErr = us.SetPMBlock(m.ID, m.Muted)
		case "network_secret":
			ev, opErr = us.NetworkSecrets(m.ID)
		case "network_cert":
			opErr = us.SetClientCert(m.ID, m.PEM, m.Generate)
		case "account_register":
			opErr = us.Register(m.ID, m.Username, m.Text, m.Password)
		case "account_verify":
			opErr = us.Verify(m.ID, m.Text)
		case "account_cancel":
			us.RegisterCancel(m.ID)
		case "network_sts_clear":
			opErr = us.ClearSTS(m.ID)
		case "network_remove":
			opErr = us.RemoveNetwork(m.ID)
		case "network_order":
			opErr = us.SetNetworkOrder(m.Networks)
		case "raw":
			us.SetRaw(client, m.ID, m.Muted) // reuses the boolean field: on/off
		case "plugin_global":
			if actor, err := s.st.UserByID(r.Context(), usr.ID); err != nil || !actor.Admin {
				opErr = errors.New(i18n.T("admins only"))
			} else if opErr = s.mgr.SetPluginGlobal(m.Plugin, m.Enabled); opErr == nil {
				ev = us.PluginList()
			}
		case "requests", "request_decide", "request_allow":
			ev, opErr = s.requestOp(r.Context(), usr.ID, &m)
		case "admin_info", "admin_user_add", "admin_user_delete", "admin_set_admin", "admin_set_password", "admin_user_ip", "admin_network_ip", "admin_avatar_clear", "admin_avatar_lock", "admin_max_networks",
			"admin_invite_add", "admin_invite_revoke", "admin_note", "admin_address_ok", "admin_suspend", "admin_unsuspend", "admin_network_remove", "admin_network_allow":
			ev, opErr = s.adminOp(r.Context(), usr.ID, &m)
		default:
			opErr = errors.New("unknown message type " + m.Type)
		}
		if opErr != nil {
			ev = &core.Event{Type: "error", BufferID: m.BufferID, Error: opErr.Error(), Re: m.Type}
		}
		if ev != nil {
			select {
			case send <- *ev:
			case <-ctx.Done():
				return
			}
		}
	}
}

// sessionID is the public handle of a session (never expose the token).
func sessionID(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:6])
}

type sessionView struct {
	store.Session
	Current bool `json:"current"`
}

func (s *Server) sessionList(ctx context.Context, userID int64, current string) ([]sessionView, error) {
	list, err := s.st.Sessions(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]sessionView, 0, len(list))
	for _, x := range list {
		x.ID = sessionID(x.Token)
		out = append(out, sessionView{Session: x, Current: x.Token == current})
	}
	return out, nil
}

// revokeSession signs out one session by public id, or every other
// session when id is "others".
func (s *Server) revokeSession(ctx context.Context, userID int64, current, id string) error {
	if id == "others" {
		return s.endUserSessions(ctx, userID, current)
	}
	list, err := s.st.Sessions(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range list {
		if sessionID(x.Token) == id {
			if x.Token == current {
				return errors.New(i18n.T("use Sign out for the current session"))
			}
			s.endSession(ctx, x.Token)
			return nil
		}
	}
	return errors.New(i18n.T("no such session"))
}

// deleteAccount deletes the caller's own account, with their password.
func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	usr, err := s.sessionUser(r)
	if err != nil {
		fail(http.StatusUnauthorized, i18n.T("not logged in"))
		return
	}
	if !s.cfg.Now().Private.DeleteAccount {
		fail(http.StatusForbidden, i18n.T("admins only"))
		return
	}
	ip := s.clientIP(r)
	if s.throttled(ip) {
		fail(http.StatusTooManyRequests, i18n.T("Too many failed logins, try again later."))
		return
	}
	var req struct{ Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		fail(http.StatusBadRequest, i18n.T("bad request"))
		return
	}
	u, err := s.st.UserByID(r.Context(), usr.ID)
	if err != nil {
		fail(http.StatusUnauthorized, i18n.T("not logged in"))
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Password)) != nil {
		s.recordFail(ip)
		fail(http.StatusForbidden, i18n.T("The current password is not correct."))
		return
	}
	if err := s.mgr.DeleteUser(u.ID); err != nil {
		fail(http.StatusConflict, err.Error())
		return
	}
	log.Printf("user %s deleted their account", u.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) changePassword(ctx context.Context, usr *store.User, oldPw, newPw string) error {
	u, err := s.st.UserByName(ctx, usr.Username)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(oldPw)) != nil {
		return errors.New(i18n.T("The current password is not correct."))
	}
	if len(newPw) < 8 {
		return errors.New(i18n.T("The new password must be at least 8 characters."))
	}
	h, err := bcrypt.GenerateFromPassword([]byte(newPw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.st.SetPasswordByID(ctx, usr.ID, string(h)); err != nil {
		return err
	}
	// a new password signs out every other session (current one stays)
	cur := ""
	if tok, ok := ctx.Value(tokenKey{}).(string); ok {
		cur = tok
	}
	return s.endUserSessions(ctx, usr.ID, cur)
}

// gzCache holds compressed copies of embedded text assets (built once).
var gzCache sync.Map // path -> []byte (nil = not worth compressing)

// serveGzip answers with a pre-compressed embedded asset when the browser
// accepts gzip. Reports whether it handled the request.
func serveGzip(w http.ResponseWriter, r *http.Request, fsys fs.FS) bool {
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" {
		return false
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	ext := path.Ext(name)
	if ext != ".js" && ext != ".css" && ext != ".json" && ext != ".html" && ext != ".svg" {
		return false
	}
	v, ok := gzCache.Load(name)
	if !ok {
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			return false
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(raw)
		zw.Close()
		var out []byte
		if buf.Len() < len(raw) {
			out = buf.Bytes()
		}
		v, _ = gzCache.LoadOrStore(name, out)
	}
	gz := v.([]byte)
	if gz == nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Encoding", "gzip")
	h.Set("Vary", "Accept-Encoding")
	if ct := mime.TypeByExtension(ext); ct != "" {
		h.Set("Content-Type", ct)
	}
	h.Set("Content-Length", strconv.Itoa(len(gz)))
	if r.Method != http.MethodHead {
		w.Write(gz)
	}
	return true
}

// adminOp runs one admin operation and answers with the refreshed list.
// Admin status is re-read from the database every time, so a demoted
// admin loses access immediately.
func (s *Server) adminOp(ctx context.Context, actorID int64, m *clientMsg) (*core.Event, error) {
	actor, err := s.st.UserByID(ctx, actorID)
	if err != nil || !actor.Admin {
		return nil, errors.New(i18n.T("admins only"))
	}
	newInvite := ""
	switch m.Type {
	case "admin_user_add":
		if len(m.Password) < 8 {
			return nil, errors.New(i18n.T("passwords must be at least 8 characters"))
		}
		h, err := bcrypt.GenerateFromPassword([]byte(m.Password), bcrypt.DefaultCost)
		if err == nil {
			err = s.mgr.CreateUser(strings.TrimSpace(m.Username), string(h), m.Admin)
		}
		if err != nil {
			return nil, err
		}
	case "admin_user_delete":
		if m.UserID == actorID {
			return nil, errors.New(i18n.T("you can't delete your own account here"))
		}
		if err := s.mgr.DeleteUser(m.UserID); err != nil {
			return nil, err
		}
	case "admin_set_admin":
		if m.UserID == actorID && !m.Admin {
			return nil, errors.New(i18n.T("you can't remove your own admin rights"))
		}
		if err := s.mgr.SetAdmin(m.UserID, m.Admin); err != nil {
			return nil, err
		}
	case "admin_set_password":
		if len(m.Password) < 8 {
			return nil, errors.New(i18n.T("passwords must be at least 8 characters"))
		}
		h, err := bcrypt.GenerateFromPassword([]byte(m.Password), bcrypt.DefaultCost)
		if err == nil {
			if err = s.st.SetPasswordByID(ctx, m.UserID, string(h)); err == nil {
				err = s.endUserSessions(ctx, m.UserID, "")
			}
		}
		if err != nil {
			return nil, err
		}
	case "admin_avatar_clear": // e.g. an inappropriate picture
		target, err := s.st.UserByID(ctx, m.UserID)
		if err != nil {
			return nil, err
		}
		us, err := s.mgr.User(target)
		if err != nil {
			return nil, err
		}
		avatarMu.Lock()
		old := us.AvatarURLForWeb()
		err = us.SetAvatar("") // also unsets the metadata on every network
		if err == nil {
			s.removeAvatarFile(old)
		}
		avatarMu.Unlock()
		if err != nil {
			return nil, err
		}
	case "admin_avatar_lock":
		target, err := s.st.UserByID(ctx, m.UserID)
		if err != nil {
			return nil, err
		}
		us, err := s.mgr.User(target)
		if err != nil {
			return nil, err
		}
		if err := us.SetAvatarLocked(m.Enabled); err != nil {
			return nil, err
		}
	case "admin_user_ip":
		if err := s.mgr.SetUserBindIP(m.UserID, strings.TrimSpace(m.IP)); err != nil {
			return nil, err
		}
	case "admin_network_ip":
		if err := s.mgr.SetNetworkBindIP(m.ID, strings.TrimSpace(m.IP)); err != nil {
			return nil, err
		}
	case "admin_note":
		if err := s.mgr.SetNote(m.UserID, m.Note); err != nil {
			return nil, err
		}
	case "admin_address_ok": // enabled: no more warnings about these two
		if err := s.st.SetAddrOK(ctx, m.UserID, m.OtherID, m.Enabled); err != nil {
			return nil, err
		}
	case "admin_invite_revoke":
		if err := s.st.RevokeInvite(ctx, m.InviteID); err != nil {
			return nil, err
		}
	case "admin_invite_add":
		token, err := s.mgr.CreateInvite(m.Note, m.Max)
		if err != nil {
			return nil, err
		}
		log.Printf("invite link created by %s", actor.Username)
		newInvite = token
	case "admin_suspend":
		if m.UserID == actorID {
			return nil, errors.New(i18n.T("you can't suspend your own account"))
		}
		if err := s.mgr.Suspend(m.UserID, m.Note); err != nil {
			return nil, err
		}
		if err := s.endUserSessions(ctx, m.UserID, ""); err != nil {
			return nil, err
		}
	case "admin_unsuspend":
		if err := s.mgr.Unsuspend(m.UserID); err != nil {
			return nil, err
		}
	case "admin_network_remove": // enabled: they can't add it again
		if err := s.mgr.AdminRemoveNetwork(m.UserID, m.ID, m.Enabled); err != nil {
			return nil, err
		}
	case "admin_network_allow":
		if err := s.mgr.UnblockNetwork(m.UserID, m.ID); err != nil {
			return nil, err
		}
	case "admin_max_networks":
		if err := s.mgr.SetMaxNetworks(m.UserID, m.Max); err != nil {
			return nil, err
		}
	}
	info, err := s.mgr.AdminInfo()
	if err != nil {
		return nil, err
	}
	info.NewInvite = newInvite
	return &core.Event{Type: "admin", Admin: &info}, nil
}

// localPath accepts only same-site absolute paths ("/x"), refusing
// "//host", "/\\host", schemes and backslashes anywhere.
func localPath(loc string) bool {
	if !strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.ContainsAny(loc, "\\\r\n") {
		return false
	}
	u, err := url.Parse(loc)
	return err == nil && u.Scheme == "" && u.Host == ""
}

// ipBucket groups IPv6 addresses by /64 for throttling.
func ipBucket(ip string) string {
	if a, err := netip.ParseAddr(ip); err == nil && a.Is6() && !a.Is4In6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return ip
}

type tokenKey struct{}

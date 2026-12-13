// Package preview builds link previews on the server (so browsers never
// contact third-party sites) and proxies preview media. All outbound
// requests go through an SSRF-safe client that refuses non-public
// addresses, including after redirects and DNS tricks.
package preview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

type Preview struct {
	URL         string `json:"url"`
	Type        string `json:"type"` // image | video | audio | text | link
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Site        string `json:"site,omitempty"`
	Thumb       string `json:"thumb,omitempty"` // proxied image URL
	Media       string `json:"media,omitempty"` // proxied/own URL for image/video/audio
	MIME        string `json:"mime,omitempty"`  // media MIME
	Text        string `json:"text,omitempty"`  // first lines of a text file
	Lines       int    `json:"lines,omitempty"` // total lines of a text file (own uploads)
	Size        int64  `json:"size,omitempty"`
}

// ErrNoPreview means the URL has nothing worth previewing.
var ErrNoPreview = errors.New("no preview")

type cacheEntry struct {
	p   *Preview
	err error
	at  time.Time
}

type Fetcher struct {
	client *http.Client
	stream *http.Client // media proxy: no overall timeout (long videos)
	mu     sync.Mutex
	cache  map[string]cacheEntry
	// Local resolves URLs served by this LoungeChat (uploads) without HTTP.
	Local func(ctx context.Context, u *url.URL) (*Preview, bool)
}

// publicAddr rejects loopback, private, link-local, CGNAT, multicast, etc.
// PublicAddr reports whether an address is globally routable (not loopback,
// private, link-local, CGNAT, …).
func PublicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001:db8::/32", "fc00::/7"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func New() *Fetcher {
	dialer := &net.Dialer{
		Timeout: 6 * time.Second,
		// Control runs on the resolved address of every connection attempt,
		// so DNS rebinding and redirects to internal hosts are caught too.
		Control: func(network, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !PublicAddr(ap.Addr()) || !webPort(ap.Port()) {
				return fmt.Errorf("refusing to connect to %s", address)
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConns:          20,
		IdleConnTimeout:       30 * time.Second,
	}
	redirects := func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("bad redirect scheme")
		}
		return nil
	}
	return &Fetcher{
		stream: &http.Client{Transport: tr, CheckRedirect: redirects},
		cache:  map[string]cacheEntry{},
		client: &http.Client{
			Transport: tr,
			Timeout:   15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("bad redirect scheme")
				}
				return nil
			},
		},
	}
}

func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, ErrNoPreview
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, ErrNoPreview
		}
	}
	return u, nil
}

func (f *Fetcher) newRequest(ctx context.Context, method, raw string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; LoungeChat link preview)")
	req.Header.Set("Accept-Language", "en;q=0.9, *;q=0.5")
	return req, nil
}

// Get returns a (cached) preview for raw.
func (f *Fetcher) Get(ctx context.Context, raw string) (*Preview, error) {
	f.mu.Lock()
	if e, ok := f.cache[raw]; ok && time.Since(e.at) < time.Hour {
		f.mu.Unlock()
		return e.p, e.err
	}
	f.mu.Unlock()
	p, err := f.fetch(ctx, raw)
	if ctx.Err() == nil { // don't cache cancellations
		f.mu.Lock()
		if len(f.cache) > 5000 {
			for k, e := range f.cache {
				if time.Since(e.at) > time.Hour || len(f.cache) > 4000 {
					delete(f.cache, k)
				}
			}
		}
		f.cache[raw] = cacheEntry{p, err, time.Now()}
		f.mu.Unlock()
	}
	return p, err
}

func (f *Fetcher) fetch(ctx context.Context, raw string) (*Preview, error) {
	u, err := checkURL(raw)
	if err != nil {
		return nil, err
	}
	if f.Local != nil {
		if p, ok := f.Local(ctx, u); ok {
			if p == nil {
				return nil, ErrNoPreview
			}
			return p, nil
		}
	}
	req, err := f.newRequest(ctx, http.MethodGet, raw)
	if err != nil {
		return nil, ErrNoPreview
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,image/*,video/*,audio/*;q=0.9,*/*;q=0.5")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, ErrNoPreview
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, ErrNoPreview
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	p := &Preview{URL: raw, Site: resp.Request.URL.Hostname(), Size: resp.ContentLength}
	switch {
	case strings.HasPrefix(mt, "image/") && mt != "image/svg+xml":
		p.Type, p.MIME, p.Media = "image", mt, ProxyURL(raw)
		return p, nil
	case strings.HasPrefix(mt, "video/"):
		p.Type, p.MIME, p.Media = "video", mt, ProxyURL(raw)
		return p, nil
	case strings.HasPrefix(mt, "audio/"):
		p.Type, p.MIME, p.Media = "audio", mt, ProxyURL(raw)
		return p, nil
	case mt == "text/html" || mt == "application/xhtml+xml":
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		r, err := charset.NewReader(bytes.NewReader(body), resp.Header.Get("Content-Type"))
		if err != nil {
			r = bytes.NewReader(body)
		}
		parseHTML(r, p, resp.Request.URL)
		if p.Title == "" && p.Description == "" && p.Thumb == "" {
			return nil, ErrNoPreview
		}
		p.Type = "link"
		return p, nil
	}
	return nil, ErrNoPreview
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

func parseHTML(r io.Reader, p *Preview, base *url.URL) {
	z := html.NewTokenizer(r)
	meta := map[string]string{}
	var title string
	inTitle := false
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			goto done
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "meta":
				var key, content string
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					switch string(k) {
					case "property", "name":
						key = strings.ToLower(string(v))
					case "content":
						content = string(v)
					}
				}
				if key != "" && meta[key] == "" {
					meta[key] = content
				}
			case "title":
				inTitle = title == ""
			case "body":
				goto done // everything we need is in <head>
			}
		case html.TextToken:
			if inTitle {
				title += string(z.Text())
			}
		case html.EndTagToken:
			if n, _ := z.TagName(); string(n) == "title" {
				inTitle = false
			}
		}
	}
done:
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(meta[k]); v != "" {
				return v
			}
		}
		return ""
	}
	p.Title = clip(html.UnescapeString(first("og:title", "twitter:title")), 200)
	if p.Title == "" {
		p.Title = clip(html.UnescapeString(title), 200)
	}
	p.Description = clip(html.UnescapeString(first("og:description", "twitter:description", "description")), 300)
	if s := first("og:site_name"); s != "" {
		p.Site = clip(s, 80)
	}
	if img := first("og:image:secure_url", "og:image", "og:image:url", "twitter:image", "twitter:image:src"); img != "" {
		if iu, err := base.Parse(img); err == nil && (iu.Scheme == "http" || iu.Scheme == "https") {
			p.Thumb = ProxyURL(iu.String())
		}
	}
}

// ProxyURL is the path browsers use to load remote preview media.
func ProxyURL(raw string) string { return "/api/proxy?url=" + url.QueryEscape(raw) }

// Proxy streams remote image/video/audio for previews (images max 25 MB;
// video/audio in 8 MB ranges, any size).
func (f *Fetcher) Proxy(w http.ResponseWriter, r *http.Request) { f.proxy(w, r, false) }

// ProxyAvatar serves a remote avatar: images only, at most 2 MB, cached
// for a day. Viewers' addresses never reach the avatar's host.
func (f *Fetcher) ProxyAvatar(w http.ResponseWriter, r *http.Request) { f.proxy(w, r, true) }

func (f *Fetcher) proxy(w http.ResponseWriter, r *http.Request, avatar bool) {
	raw := r.URL.Query().Get("url")
	if _, err := checkURL(raw); err != nil {
		http.Error(w, "bad url", http.StatusBadRequest)
		return
	}
	req, err := f.newRequest(r.Context(), http.MethodGet, raw)
	if err != nil {
		http.Error(w, "bad url", http.StatusBadRequest)
		return
	}
	if rg := r.Header.Get("Range"); rg != "" && !avatar { // video/audio: lets it
		// seek; open ranges are cut into chunks so big videos stream (the
		// browser asks for the next one) instead of hitting the size limit
		req.Header.Set("Range", chunkRange(rg))
	}
	client := f.stream
	if avatar {
		client = f.client // 15 s overall: a slow host can't hold requests open
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "fetch failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !(strings.HasPrefix(mt, "image/") || strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/")) || mt == "image/svg+xml" {
		http.Error(w, "not media", http.StatusUnsupportedMediaType)
		return
	}
	max := int64(25 << 20)
	if avatar {
		max = 2 << 20
		if !strings.HasPrefix(mt, "image/") {
			http.Error(w, "not an image", http.StatusUnsupportedMediaType)
			return
		}
	}
	if resp.ContentLength > max && resp.StatusCode != http.StatusPartialContent {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mt)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, io.LimitReader(resp.Body, max))
}

const mediaChunk = 8 << 20

// chunkRange turns the browser's Range ("bytes=N-", or none) into a closed
// range of at most mediaChunk bytes. Closed ranges are kept, up to the chunk.
func chunkRange(rg string) string {
	start, end := int64(0), int64(-1)
	if v, ok := strings.CutPrefix(rg, "bytes="); ok && !strings.Contains(v, ",") {
		a, b, _ := strings.Cut(v, "-")
		if n, err := strconv.ParseInt(a, 10, 64); err == nil {
			start = n
		} else if a == "" { // suffix range (bytes=-500): pass it on
			return rg
		}
		if n, err := strconv.ParseInt(b, 10, 64); err == nil {
			end = n
		}
	}
	if end < 0 || end-start+1 > mediaChunk {
		end = start + mediaChunk - 1
	}
	return fmt.Sprintf("bytes=%d-%d", start, end)
}

// webPort limits previews to usual web ports, so links can't be used to
// probe other services from the server. 9000 is LoungeChat's own default,
// so avatars from other instances without a reverse proxy still load.
func webPort(p uint16) bool {
	switch p {
	case 80, 443, 8080, 8443, 9000:
		return true
	}
	return false
}

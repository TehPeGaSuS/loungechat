package uploads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"loungechat/internal/i18n"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"loungechat/internal/config"
)

// Third-party hosts. The admin defines them ([[uploads.provider]]); users
// pick one instead of the built-in storage. The browser uploads to
// LoungeChat as usual and LoungeChat forwards the file, so upload passwords
// never reach browsers and the host sees the server, not the user.

var providerIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Prefs is what a user chose (from their synced settings).
type Prefs struct {
	Provider string            // "" = built-in
	Expiry   string            // one of the provider's Expiry values
	Options  map[string]string // password, one_time, userhash
}

// ProviderInfo is what the settings UI needs.
type ProviderInfo struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Type      string   `json:"type"`
	MaxSizeMB int64    `json:"maxSizeMB"`
	Expiry    []string `json:"expiry"`
	Fields    []string `json:"fields"` // per-user options this provider allows
}

var defaultExpiry = map[string][]string{
	"litterbox": {"24h", "1h", "12h", "72h"},
	"jirafeau":  {"week", "minute", "hour", "day", "month", "quarter", "year"},
}

func (s *Service) providers() map[string]*config.UploadProvider {
	out := map[string]*config.UploadProvider{}
	for i := range s.cfg.Now().Uploads.Providers {
		p := &s.cfg.Now().Uploads.Providers[i]
		if !providerIDRe.MatchString(p.ID) || p.ID == "builtin" {
			continue
		}
		if len(p.Expiry) == 0 {
			p.Expiry = defaultExpiry[p.Type]
		}
		switch p.Type {
		case "litterbox":
			if p.URL == "" {
				p.URL = "https://litterbox.catbox.moe/resources/internals/api.php"
			}
			if p.MaxSizeMB == 0 {
				p.MaxSizeMB = 1000
			}
		case "catbox":
			if p.URL == "" {
				p.URL = "https://catbox.moe/user/api.php"
			}
			if p.MaxSizeMB == 0 {
				p.MaxSizeMB = 200
			}
		case "0x0", "jirafeau", "custom":
			if p.URL == "" {
				continue
			}
		default:
			continue
		}
		if p.Label == "" {
			p.Label = p.ID
		}
		out[p.ID] = p
	}
	return out
}

// Providers lists the hosts users can choose.
func (s *Service) Providers() []ProviderInfo {
	out := []ProviderInfo{}
	for _, c := range s.cfg.Now().Uploads.Providers {
		p := s.providers()[c.ID]
		if p == nil {
			continue
		}
		info := ProviderInfo{ID: p.ID, Label: p.Label, Type: p.Type, MaxSizeMB: p.MaxSizeMB, Expiry: p.Expiry, Fields: []string{}}
		if p.Type == "jirafeau" && p.AllowPassword {
			info.Fields = append(info.Fields, "password")
		}
		if p.Type == "jirafeau" && p.AllowOneTime {
			info.Fields = append(info.Fields, "one_time")
		}
		if p.Type == "catbox" && p.AllowUserhash {
			info.Fields = append(info.Fields, "userhash")
		}
		out = append(out, info)
	}
	return out
}

// A dead host fails fast; a slow but working one may take long to receive
// a big file.
var remoteClient = &http.Client{
	Timeout: 10 * time.Minute,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, // after the file is sent
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          10,
	},
}

// forward sends the file at path to the provider; returns the public URL,
// the info needed to delete it later ("" = can't), and the expiry time.
func (s *Service) forward(ctx context.Context, p *config.UploadProvider, path, name, mimeType string, pr Prefs) (string, string, int64, error) {
	expiry := p.Expiry
	choice := ""
	if len(expiry) > 0 {
		choice = expiry[0]
		for _, e := range expiry {
			if e == pr.Expiry {
				choice = e
			}
		}
	}
	fields := map[string]string{}
	fileField := "file"
	switch p.Type {
	case "0x0":
		if choice != "" {
			fields["expires"] = choice
		}
		if p.Secret {
			fields["secret"] = ""
		}
	case "litterbox":
		fileField = "fileToUpload"
		fields["reqtype"], fields["time"] = "fileupload", choice
	case "catbox":
		fileField = "fileToUpload"
		fields["reqtype"] = "fileupload"
		if h := pr.Options["userhash"]; h != "" && p.AllowUserhash {
			fields["userhash"] = h
		}
	case "jirafeau":
		if choice != "" {
			fields["time"] = choice // older instances require it
		}
		if p.UploadPassword != "" {
			fields["upload_password"] = p.UploadPassword
		}
		if k := pr.Options["password"]; k != "" && p.AllowPassword {
			fields["key"] = k
		}
		if pr.Options["one_time"] == "true" && p.AllowOneTime {
			fields["one_time_download"] = "1"
		}
	case "custom":
		if p.FileField != "" {
			fileField = p.FileField
		}
		for k, v := range p.Fields {
			fields[k] = v
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return "", "", 0, err
	}
	defer f.Close()
	body, ctype, length, err := streamMultipart(fields, fileField, name, mimeType, f)
	if err != nil {
		return "", "", 0, err
	}
	target := p.URL
	if p.Type == "jirafeau" {
		target = strings.TrimRight(p.URL, "/") + "/script.php"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return "", "", 0, err
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "LoungeChat")
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	resp, err := remoteClient.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop Go's `Post "https://…":` prefix
		}
		return "", "", 0, fmt.Errorf("%s: %w", p.Label, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	text := strings.TrimSpace(string(raw))
	if resp.StatusCode/100 != 2 {
		return "", "", 0, fmt.Errorf("%s answered %s: %s", p.Label, resp.Status, firstLine(text))
	}

	var link, del string
	var exp int64
	switch p.Type {
	case "0x0":
		link = firstLine(text)
		if tok := resp.Header.Get("X-Token"); tok != "" {
			del = "0x0:" + tok
		}
		if e := resp.Header.Get("X-Expires"); e != "" {
			if ms, err := strconv.ParseInt(e, 10, 64); err == nil {
				exp = ms
			}
		}
	case "litterbox", "catbox":
		link = firstLine(text)
		if p.Type == "litterbox" {
			if d, err := time.ParseDuration(choice); err == nil {
				exp = time.Now().Add(d).UnixMilli()
			}
		} else if fields["userhash"] != "" {
			del = "catbox:" + fields["userhash"]
		}
	case "jirafeau":
		lines := strings.Split(text, "\n")
		if strings.HasPrefix(lines[0], "Error") || len(lines) < 2 {
			return "", "", 0, fmt.Errorf("%s: %s", p.Label, firstLine(text))
		}
		base := strings.TrimRight(p.URL, "/")
		h := strings.TrimSpace(lines[0])
		link = base + "/f.php?h=" + url.QueryEscape(h)
		if len(lines) > 2 && strings.TrimSpace(lines[2]) != "" {
			link += "&k=" + strings.TrimSpace(lines[2]) // already urlencoded
		}
		del = "jirafeau:" + h + ":" + strings.TrimSpace(lines[1])
	case "custom":
		link, err = extractURL(p.Response, raw)
		if err != nil {
			return "", "", 0, fmt.Errorf("%s: %w", p.Label, err)
		}
	}
	if u, err := url.Parse(link); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", "", 0, fmt.Errorf("%s didn't return a link: %s", p.Label, firstLine(text))
	}
	return link, del, exp, nil
}

// streamMultipart builds the request body without loading the file in
// memory, with a known length (some hosts refuse chunked uploads).
func streamMultipart(fields map[string]string, fileField, name, mimeType string, f *os.File) (io.Reader, string, int64, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, "", 0, err
	}
	var head, tail bytes.Buffer
	mw := multipart.NewWriter(&head)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	h := map[string][]string{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="%s"; filename="%s"`, escQuote(fileField), escQuote(name))},
		"Content-Type":        {mimeType},
	}
	if _, err := mw.CreatePart(h); err != nil {
		return nil, "", 0, err
	}
	// the closing boundary, written by a writer sharing the boundary
	tw := multipart.NewWriter(&tail)
	tw.SetBoundary(mw.Boundary())
	tw.Close()
	tb := tail.Bytes()
	if i := bytes.Index(tb, []byte("--"+mw.Boundary()+"--")); i >= 0 {
		tb = append([]byte("\r\n"), tb[i:]...)
	}
	size := int64(head.Len()) + st.Size() + int64(len(tb))
	return io.MultiReader(&head, f, bytes.NewReader(tb)), mw.FormDataContentType(), size, nil
}

func escQuote(s string) string {
	return strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", "", "\n", "").Replace(s)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.TrimSpace(s)
}

func extractURL(rule string, body []byte) (string, error) {
	switch {
	case rule == "" || rule == "text":
		return firstLine(string(body)), nil
	case strings.HasPrefix(rule, "json:"):
		var v any
		if err := json.Unmarshal(body, &v); err != nil {
			return "", errors.New(i18n.T("reply isn't JSON"))
		}
		for _, k := range strings.Split(rule[5:], ".") {
			switch x := v.(type) {
			case map[string]any:
				v = x[k]
			case []any:
				i, err := strconv.Atoi(k)
				if err != nil || i < 0 || i >= len(x) {
					return "", errors.New("no " + rule[5:] + " in the reply")
				}
				v = x[i]
			default:
				return "", errors.New("no " + rule[5:] + " in the reply")
			}
		}
		s, _ := v.(string)
		return s, nil
	case strings.HasPrefix(rule, "regex:"):
		re, err := regexp.Compile(rule[6:])
		if err != nil {
			return "", err
		}
		m := re.FindSubmatch(body)
		if len(m) < 2 {
			return "", errors.New(i18n.T("link not found in the reply"))
		}
		return string(m[1]), nil
	}
	return "", errors.New(i18n.T("unknown response rule"))
}

// DeleteRemote removes a file from its host, then forgets it.
func (s *Service) DeleteRemote(ctx context.Context, userID, id int64) error {
	r, err := s.st.RemoteUpload(ctx, userID, id)
	if err != nil {
		return errors.New(i18n.T("no such upload"))
	}
	p := s.providers()[r.Provider]
	if p == nil || r.DeleteInfo == "" {
		return s.st.DeleteRemoteUpload(ctx, userID, id) // just forget it
	}
	kind, info, _ := strings.Cut(r.DeleteInfo, ":")
	var req *http.Request
	switch kind {
	case "0x0":
		fu, e1 := url.Parse(r.URL)
		pu, e2 := url.Parse(p.URL)
		if e1 != nil || e2 != nil || fu.Scheme != pu.Scheme || fu.Host != pu.Host {
			return s.st.DeleteRemoteUpload(ctx, userID, id) // link isn't on the host: just forget it
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, r.URL, strings.NewReader(url.Values{"token": {info}, "delete": {""}}.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	case "catbox":
		name := r.URL[strings.LastIndexByte(r.URL, '/')+1:]
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, p.URL, strings.NewReader(url.Values{"reqtype": {"deletefiles"}, "userhash": {info}, "files": {name}}.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	case "jirafeau":
		h, code, _ := strings.Cut(info, ":")
		q := url.Values{"h": {h}, "d": {code}}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.URL, "/")+"/script.php?"+q.Encode(), &bytes.Buffer{})
	default:
		return s.st.DeleteRemoteUpload(ctx, userID, id)
	}
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "LoungeChat")
	resp, err := remoteClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", p.Label, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 || (kind == "jirafeau" && !strings.HasPrefix(strings.TrimSpace(string(b)), "Ok") && !strings.HasPrefix(strings.TrimSpace(string(b)), "Error 8")) {
		return fmt.Errorf("%s refused: %s", p.Label, firstLine(string(b)))
	}
	return s.st.DeleteRemoteUpload(ctx, userID, id)
}

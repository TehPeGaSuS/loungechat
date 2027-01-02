// Package radio finds out what the [radio] stations are playing: AzuraCast,
// Icecast and Shoutcast, told apart by what they answer.
package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"loungechat/internal/config"
)

const (
	keep     = 15 * time.Second // one request per station in this time, however many people look
	maxBody  = 2 << 20
	maxTitle = 300
)

type entry struct {
	mu    sync.Mutex // held while asking the station: the others wait for that answer
	title string
	at    time.Time
}

// Titles asks the stations and remembers the answers for a moment.
type Titles struct {
	client *http.Client
	mu     sync.Mutex
	got    map[[2]string]*entry
}

func New() *Titles {
	return &Titles{client: &http.Client{Timeout: 8 * time.Second}, got: map[[2]string]*entry{}}
}

// Get returns the song st is playing, "" when it's not known.
func (t *Titles) Get(st config.Station) string {
	if st.NowPlaying == "" {
		return ""
	}
	key := [2]string{st.Stream, st.NowPlaying}
	t.mu.Lock()
	e := t.got[key]
	if e == nil {
		if len(t.got) >= 100 { // stations that reloads took away
			clear(t.got)
		}
		e = &entry{}
		t.got[key] = e
	}
	t.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.at.IsZero() || time.Since(e.at) >= keep {
		// not the visitor's context: the answer is for everyone
		e.title, _ = t.ask(context.Background(), st)
		e.at = time.Now()
	}
	return e.title
}

func (t *Titles) ask(ctx context.Context, st config.Station) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", st.NowPlaying, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; LoungeChat radio)") // Shoutcast v1 answers only "Mozilla"
	resp, err := t.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxBody {
		return "", errors.New("answer too long")
	}
	return Parse(b, st.Stream), nil
}

// shoutcast1 is /7.html: listeners, status, peak, max, unique, bitrate, song.
var shoutcast1 = regexp.MustCompile(`(?is)^\s*(?:<html>.*?<body[^>]*>)?\s*\d+,\d+,\d+,\d+,\d+,\d*,(.*?)\s*(?:</body>.*)?$`)

// Parse finds the song in a station's answer. stream picks the right one
// when a server has several.
func Parse(b []byte, stream string) string {
	s := strings.TrimSpace(strings.TrimPrefix(text(b), "\ufeff"))
	switch {
	case s == "":
		return ""
	case s[0] == '{' || s[0] == '[':
		var v any
		if json.Unmarshal([]byte(s), &v) != nil {
			return ""
		}
		return clean(fromJSON(v, stream))
	}
	if m := shoutcast1.FindStringSubmatch(s); m != nil {
		return clean(m[1])
	}
	if s[0] == '<' || strings.Contains(s, "\n") { // a web page, not a title
		return ""
	}
	return clean(s)
}

// text reads old servers' Latin-1 too.
func text(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func clean(s string) string {
	s = strings.Join(strings.FieldsFunc(html.UnescapeString(s), func(r rune) bool { return r <= ' ' || r == 0x7f }), " ")
	if r := []rune(s); len(r) > maxTitle {
		s = string(r[:maxTitle]) + "…"
	}
	if s == "-" { // no artist, no title
		return ""
	}
	return s
}

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

// str: titles that are only digits come as numbers from some servers.
func str(v any) string {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return fmt.Sprint(v)
	}
	return ""
}

func list(v any) []any {
	switch v := v.(type) {
	case []any:
		return v
	case map[string]any: // Icecast: a single source isn't in a list
		return []any{v}
	}
	return nil
}

func song(m map[string]any, title string) string {
	a, s := str(m["artist"]), str(m[title])
	if a == "" || s == "" || strings.HasPrefix(s, a+" - ") {
		return s
	}
	return a + " - " + s
}

func fromJSON(v any, stream string) string {
	if all, ok := v.([]any); ok { // AzuraCast, every station
		return azura(pick(all, stream, func(m map[string]any) []string {
			st := obj(m["station"])
			urls := []string{str(st["listen_url"])}
			for _, x := range list(st["mounts"]) {
				urls = append(urls, str(obj(x)["url"]))
			}
			return urls
		}))
	}
	m := obj(v)
	if ice := obj(m["icestats"]); ice != nil {
		return song(pick(list(ice["source"]), stream, func(m map[string]any) []string { return []string{str(m["listenurl"])} }), "title")
	}
	if obj(m["now_playing"]) != nil {
		return azura(m)
	}
	if s, ok := m["streams"]; ok { // Shoutcast v2 /statistics?json=1
		return str(pick(list(s), stream, func(m map[string]any) []string { return []string{str(m["streampath"])} })["songtitle"])
	}
	if s := str(m["songtitle"]); s != "" { // Shoutcast v2 /stats?json=1
		return s
	}
	if s := song(m, "title"); s != "" {
		return s
	}
	return str(m["now_playing"])
}

func azura(m map[string]any) string {
	s := obj(obj(m["now_playing"])["song"])
	if t := str(s["text"]); t != "" {
		return t
	}
	return song(s, "title")
}

// pick returns the entry whose address is the stream's; the only one there
// is when none matches (a proxy may have renamed it), but never a guess
// between several.
func pick(all []any, stream string, urls func(map[string]any) []string) map[string]any {
	want := path(stream)
	for _, v := range all {
		for _, u := range urls(obj(v)) {
			// a proxy often puts something before the mount: /radio/8000/live.mp3
			if p := path(u); p != "" && p != "/" && strings.HasSuffix(want, p) {
				return obj(v)
			}
		}
	}
	if len(all) == 1 {
		return obj(all[0])
	}
	return nil
}

func path(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(u.Path, ";") // Shoutcast's "/;"
}

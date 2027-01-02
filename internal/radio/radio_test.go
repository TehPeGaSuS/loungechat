package radio

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"loungechat/internal/config"
)

func TestParse(t *testing.T) {
	const stream = "https://radio.example.org/live.mp3"
	two := `{"icestats":{"source":[{"listenurl":"http://localhost:8000/other.mp3","title":"Wrong"},{"listenurl":"http://localhost:8000/live.mp3","title":"A - B","server_name":"OneFM"}]}}`
	for _, c := range []struct{ name, in, stream, want string }{
		{"icecast, one of two", two, stream, "A - B"},
		{"icecast behind a proxy path", two, "https://x.example/radio/8000/live.mp3", "A - B"},
		{"icecast, unknown mount: no guess", two, "https://x.example/new.mp3", ""},
		{"icecast, single source", `{"icestats":{"source":{"listenurl":"http://h:8000/a","title":"A - B"}}}`, stream, "A - B"},
		{"icecast, ogg", `{"icestats":{"source":{"listenurl":"http://h:8000/live.mp3","artist":"A","title":"B"}}}`, stream, "A - B"},
		{"icecast, no title", `{"icestats":{"source":{"listenurl":"http://h:8000/live.mp3","artist":"A","server_name":"OneFM"}}}`, stream, ""},
		{"icecast, off air", `{"icestats":{"admin":"a@b"}}`, stream, ""},
		{"icecast, number", `{"icestats":{"source":{"title":1979}}}`, stream, "1979"},
		{"azuracast", `{"station":{"name":"OneFM"},"now_playing":{"song":{"text":"A - B","artist":"A","title":"B"}}}`, stream, "A - B"},
		{"azuracast, all", `[{"station":{"listen_url":"https://h/listen/x/radio.mp3"},"now_playing":{"song":{"text":"Wrong"}}},{"station":{"listen_url":"https://h/listen/one/radio.mp3","mounts":[{"url":"https://h/listen/one/low.mp3"}]},"now_playing":{"song":{"text":"A - B"}}}]`, "https://h/listen/one/low.mp3", "A - B"},
		{"shoutcast 2", `{"currentlisteners":3,"servertitle":"OneFM","songtitle":"A - B"}`, stream, "A - B"},
		{"shoutcast 2, no song", `{"servertitle":"OneFM","songtitle":""}`, stream, ""},
		{"shoutcast 2, all", `{"streams":[{"streampath":"/a","songtitle":"Wrong"},{"streampath":"/live.mp3","songtitle":"A - B"}]}`, stream, "A - B"},
		{"shoutcast 1", "<HTML><meta http-equiv=\"Pragma\"></head><body>1,1,5,100,1,128,A, the - B &amp; C</body></html>", stream, "A, the - B & C"},
		{"shoutcast 1, latin-1", "<html><body>1,1,5,100,1,128,Caf\xe9</body></html>", stream, "Café"},
		{"plain text", "A - B\r\n", stream, "A - B"},
		{"plain json", `{"artist":"A","title":"B"}`, stream, "A - B"},
		{"web page", "<!DOCTYPE html><title>Hello</title>", stream, ""},
		{"broken json", `{"title":`, stream, ""},
		{"json null", `[null]`, stream, ""},
		{"nothing", "", stream, ""},
		{"only a dash", " - ", stream, ""},
	} {
		if got := Parse([]byte(c.in), c.stream); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGet(t *testing.T) {
	var hits atomic.Int32
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		w.Write([]byte("A - B"))
	}))
	defer srv.Close()
	ts, st := New(), config.Station{NowPlaying: srv.URL}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if got := ts.Get(st); got != "A - B" {
				t.Errorf("got %q", got)
			}
		})
	}
	wg.Wait()
	if n := hits.Load(); n != 1 {
		t.Errorf("%d requests for 20 people", n)
	}
	status = http.StatusNotFound // an error page is no title, and the old one goes
	for _, e := range ts.got {
		e.at = time.Now().Add(-keep)
	}
	if got := ts.Get(st); got != "" {
		t.Errorf("after an error: %q", got)
	}
}

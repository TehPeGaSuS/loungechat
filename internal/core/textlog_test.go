package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"loungechat/internal/store"
)

func TestTextLogBody(t *testing.T) {
	for _, c := range []struct {
		m    store.Message
		want string
	}{
		{store.Message{Type: "message", Nick: "alice", Text: "\x02hi\x02 \x0304there"}, "<alice> hi there"},
		{store.Message{Type: "action", Nick: "alice", Text: "waves"}, "* alice waves"},
		{store.Message{Type: "notice", Nick: "bob", Text: "psst"}, "-bob- psst"},
		{store.Message{Type: "notice", Nick: "bob", Target: "@#chan", Text: "ops"}, "-bob:@#chan- ops"},
		{store.Message{Type: "notice", Nick: "irc.example.org", Text: "*** Looking up"}, "-- irc.example.org: *** Looking up"},
		{store.Message{Type: "join", Nick: "carol", Text: "c@host"}, "*** carol (c@host) joined"},
		{store.Message{Type: "join", Nick: "carol", Text: joinText("c@host", "Caz", "Carol \x1fC")}, "*** carol [Caz] (Carol C) (c@host) joined"},
		{store.Message{Type: "join", Nick: "carol", Text: joinText("c@host", "*", "Carol")}, "*** carol (Carol) (c@host) joined"},
		{store.Message{Type: "join", Nick: "carol", Text: joinText("c@host", "0", "")}, "*** carol (c@host) joined"},
		{store.Message{Type: "part", Nick: "carol", Text: "c@host\x1fbye"}, "*** carol (c@host) left (bye)"},
		{store.Message{Type: "quit", Nick: "carol", Text: "c@host\x1f"}, "*** carol (c@host) quit"},
		{store.Message{Type: "kick", Nick: "op", Text: "carol go away"}, "*** op kicked carol (go away)"},
		{store.Message{Type: "nick", Nick: "carol", Text: "caz"}, "*** carol is now known as caz"},
		{store.Message{Type: "topic", Nick: "op", Text: "new topic"}, "*** op changed the topic to: new topic"},
		{store.Message{Type: "topic", Nick: "op"}, "*** op cleared the topic"},
		{store.Message{Type: "mode", Nick: "op", Text: "+o carol"}, "*** op sets mode +o carol"},
		{store.Message{Type: "status", Text: "Connecting to irc.example.org…"}, "-- Connecting to irc.example.org…"},
		{store.Message{Type: "chghost", Nick: "alice", Text: "~a@old.host ~a@new.cloak"}, "*** alice (~a@old.host) changed host to ~a@new.cloak"},
		{store.Message{Type: "account", Nick: "alice", Text: "Alice"}, "*** alice is now logged in as Alice"},
		{store.Message{Type: "account", Nick: "alice"}, "*** alice logged out of their account"},
		{store.Message{Type: "plugin", Nick: "x", Text: "y"}, ""},
		{store.Message{Type: "blocked", Nick: "x", Text: "y"}, ""},
	} {
		if got := textLogBody(&c.m, ""); got != c.want {
			t.Errorf("%s: got %q, want %q", c.m.Type, got, c.want)
		}
	}
}

func TestPathPart(t *testing.T) {
	for in, want := range map[string]string{"#Chan": "#chan", "../etc": ".._etc", "..": "_..", ".": "_.", "": "_", "a/b\\c\x00": "a_b_c_"} {
		if got := pathPart(in); got != want {
			t.Errorf("pathPart(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTextLogWrites(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{}
	m.textlog.Store(newTextLog(dir))
	u := &UserState{m: m, User: store.User{Username: "Alice"}}
	n := &NetConn{u: u, cfg: &store.Network{Name: "Libera"}}
	when := time.Date(2026, 12, 11, 22, 57, 25, 0, time.Local)
	ch := &bufState{Buffer: &store.Buffer{Name: "#LoungeChat", Kind: "channel"}}
	srv := &bufState{Buffer: &store.Buffer{Name: "Libera", Kind: "server"}}
	n.textLogLine(ch, &store.Message{Time: when.UnixMilli(), Type: "message", Nick: "bob", Text: "one\ntwo"})
	ch.Users = map[string]*chanUser{"carol": {Nick: "Carol", Prefix: "@+"}}
	n.textLogLine(ch, &store.Message{Time: when.UnixMilli(), Type: "message", Nick: "Carol", Text: "op here"})
	n.textLogLine(ch, &store.Message{Time: when.UnixMilli(), Type: "message", Nick: "eve", Text: "hidden", Ignored: "eve!*@*"})
	n.textLogLine(srv, &store.Message{Time: when.UnixMilli(), Type: "message", Nick: "Eve", Text: "psst", Ignored: "eve!*@*"})
	n.textLogLine(srv, &store.Message{Time: when.UnixMilli(), Type: "status", Text: "Connected"})
	chFile := filepath.Join(dir, "alice", "libera", "#loungechat", "2026-12-11.log")
	srvFile := filepath.Join(dir, "alice", "libera", "-server", "2026-12-11.log")
	deadline := time.Now().Add(2 * time.Second)
	for {
		a, _ := os.ReadFile(chFile)
		b, _ := os.ReadFile(srvFile)
		if len(a) > 0 && len(b) > 0 {
			want := "22:57:25 <bob> one\n22:57:25 | two\n22:57:25 <@Carol> op here\n22:57:25 <eve> hidden\n"
			if string(a) != want {
				t.Fatalf("channel log = %q, want %q", a, want)
			}
			if !strings.Contains(string(b), "-- Connected") {
				t.Fatalf("server log = %q", b)
			}
			if c, _ := os.ReadFile(filepath.Join(dir, "alice", "libera", "eve", "2026-12-11.log")); string(c) != "22:57:25 <Eve> psst\n" || strings.Contains(string(b), "psst") {
				t.Fatalf("ignored private message: %q, server log %q", c, b)
			}
			if fi, _ := os.Stat(chFile); fi.Mode().Perm() != 0o600 {
				t.Fatalf("log mode %v, want 0600", fi.Mode().Perm())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("logs not written: %q %q", a, b)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{180 * 24 * time.Hour: "180d", 12 * time.Hour: "12h", 90 * time.Minute: "90m", 36 * time.Hour: "36h", 1500 * time.Millisecond: "1.5s"} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTextLogCloseFlushes(t *testing.T) {
	dir := t.TempDir()
	tl := newTextLog(dir)
	m := &Manager{}
	m.textlog.Store(tl)
	n := &NetConn{u: &UserState{m: m, User: store.User{Username: "a"}}, cfg: &store.Network{Name: "n"}}
	b := &bufState{Buffer: &store.Buffer{Name: "#c", Kind: "channel"}}
	when := time.Date(2026, 12, 12, 1, 0, 0, 0, time.Local)
	for i := range 500 {
		n.textLogLine(b, &store.Message{Time: when.UnixMilli(), Type: "message", Nick: "x", Text: strings.Repeat("y", i%50)})
	}
	tl.close(5 * time.Second)
	data, err := os.ReadFile(filepath.Join(dir, "a", "n", "#c", "2026-12-12.log"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(data), "\n"); got != 500 {
		t.Fatalf("%d lines written before close returned, want 500", got)
	}
	n.textLogLine(b, &store.Message{Time: when.UnixMilli(), Type: "message", Nick: "x", Text: "late"}) // must not panic
	tl.close(time.Second)                                                                              // twice is fine
}

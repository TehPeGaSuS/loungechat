package core

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func multiRig(t *testing.T) (*NetConn, *bufState, chan string, func(...string), func() []store.Message) {
	t.Helper()
	ctx := context.Background()
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	uid, err := m.store.CreateUser(ctx, "tester", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	n := u.net(cfg.ID)
	q := make(chan string, 100)
	n.mu.Lock()
	n.nick, n.connected, n.outq = "me", true, q
	n.caps = map[string]bool{"draft/multiline": true, "batch": true, "message-tags": true, "echo-message": true}
	n.serverCaps = []string{"batch", "draft/multiline=max-bytes=1500,max-lines=7"}
	n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.getBuffer("*", "server")
	b := n.getBuffer("#c", "channel")
	n.mu.Unlock()
	feed := func(lines ...string) {
		t.Helper()
		for _, l := range lines {
			msg, err := irc.ParseMessage(l)
			if err != nil {
				t.Fatal(err)
			}
			n.handle(msg)
		}
	}
	msgs := func() []store.Message {
		l, err := m.store.History(ctx, b.ID, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	return n, b, q, feed, msgs
}

func TestMultilineIn(t *testing.T) {
	n, b, _, feed, msgs := multiRig(t)
	feed("@msgid=x1;time=2026-01-02T03:04:05.000Z;+draft/reply=r0 :bob!b@h BATCH +1 draft/multiline #c",
		"@batch=1 :bob!b@h PRIVMSG #c :hello me",
		"@msgid=other :eve!e@h PRIVMSG #c :in between",
		"@batch=1 :bob!b@h PRIVMSG #c :",
		"@batch=1 :bob!b@h PRIVMSG #c :how is ",
		"@batch=1;draft/multiline-concat :bob!b@h PRIVMSG #c :everyone?")
	if l := msgs(); len(l) != 1 || l[0].Nick != "eve" {
		t.Fatalf("before the end: %+v", l)
	}
	feed("BATCH -1")
	l := msgs()
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	var got store.Message
	for _, x := range l {
		if x.Nick == "bob" {
			got = x
		}
	}
	if got.Text != "hello me\n\nhow is everyone?" || got.MsgID != "x1" || !got.Highlight || got.Time != time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli() {
		t.Errorf("%+v", got)
	}
	if n.multiNow != nil || len(n.batches) != 0 {
		t.Error("left behind")
	}

	// nothing in it, or only blank lines: no message
	feed(":bob!b@h BATCH +2 draft/multiline #c", "BATCH -2", ":bob!b@h BATCH +3 draft/multiline #c", "@batch=3 :bob!b@h PRIVMSG #c :", "BATCH -3")
	// inside chathistory, and the same again (a duplicate)
	for range 2 {
		feed(":s BATCH +h chathistory #c",
			"@batch=h;msgid=old;time=2026-01-01T00:00:00.000Z :bob!b@h BATCH +4 draft/multiline #c",
			"@batch=4 :bob!b@h PRIVMSG #c :old 1", "@batch=4 :bob!b@h PRIVMSG #c :old 2", "BATCH -4", "BATCH -h")
	}
	l = msgs()
	if len(l) != 3 || l[0].Text != "old 1\nold 2" || l[0].MsgID != "old" {
		t.Errorf("history: %+v", l)
	}

	// attached clients get lines, never a line break inside one
	d := &Down{}
	n.mu.Lock()
	defer n.mu.Unlock()
	out := d.histLines(n, b, store.Message{Type: "action", Nick: "bob", Text: "a\n\n" + strings.Repeat("é ", 300), Time: 1}, "ref")
	if len(out) != 4 {
		t.Errorf("%d lines", len(out))
	}
	for _, x := range out {
		if strings.ContainsAny(x, "\r\n") || len(x) > 500 || !strings.Contains(x, "\x01ACTION ") {
			t.Errorf("%q", x)
		}
	}
}

func TestMultilineFallbackLines(t *testing.T) {
	n, _, _, _, _ := multiRig(t)
	n.mu.Lock()
	defer n.mu.Unlock()
	parse := func(l string) *irc.Message { m, _ := irc.ParseMessage(l); return m }
	n.multiline(parse("@msgid=x;account=bob;+draft/reply=r :bob!b@h BATCH +1 draft/multiline #c"))
	for _, l := range []string{"@batch=1 :bob!b@h PRIVMSG #c :one", "@batch=1 :bob!b@h PRIVMSG #c :", "@batch=1;draft/multiline-concat :bob!b@h PRIVMSG #c :two"} {
		n.multiline(parse(l))
	}
	m, _ := n.multiline(parse("BATCH -1"))
	l := n.singleLines(m)
	if len(l) != 2 || l[0].Trailing() != "one" || l[1].Trailing() != "two" || l[0].Tags["msgid"] != "x" || l[0].Tags["+draft/reply"] != "r" ||
		!reflect.DeepEqual(l[1].Tags, irc.Tags{"account": "bob"}) {
		t.Errorf("%v", l)
	}
	m.Params[1] = "changed\nby a plugin"
	if l = n.singleLines(m); len(l) != 2 || l[1].Trailing() != "by a plugin" || l[1].Tags["msgid"] != "" {
		t.Errorf("%v", l)
	}
}

func TestMultilineOut(t *testing.T) {
	n, b, q, feed, msgs := multiRig(t)
	next := func() []string {
		t.Helper()
		select {
		case l := <-q:
			return strings.Split(l, "\n")
		case <-time.After(5 * time.Second):
			t.Fatal("nothing sent")
			return nil
		}
	}
	if err := n.u.Input(b.ID, "one\n\nthree\n", "r1"); err != nil {
		t.Fatal(err)
	}
	if got, want := next(), []string{"@+draft/reply=r1 BATCH +lc1 draft/multiline #c", "@batch=lc1 PRIVMSG #c :one", "@batch=lc1 PRIVMSG #c :", "@batch=lc1 PRIVMSG #c :three", "BATCH -lc1", "PING :lcml-lc1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	n.u.Input(b.ID, "just one", "")
	if got := next(); !reflect.DeepEqual(got, []string{"PRIVMSG #c :just one"}) {
		t.Errorf("%q", got)
	}
	// too long for one line: joined again without a seam
	long := strings.Repeat("word ", 150) + "end"
	n.u.Input(b.ID, long, "")
	var sum string
	for i, l := range next() {
		if strings.Contains(l, " PRIVMSG ") {
			_, text, _ := strings.Cut(l, " :")
			sum += text
			if concat := strings.Contains(l, "draft/multiline-concat"); concat != (i > 1) {
				t.Errorf("%d: %q", i, l)
			}
		}
	}
	if sum != long {
		t.Errorf("%q", sum)
	}

	feed("@batch=x :me!m@h PRIVMSG #c :not a batch", "@msgid=e1 :me!m@h BATCH +1 draft/multiline #c", "@batch=1 :me!m@h PRIVMSG #c :one", "@batch=1 :me!m@h PRIVMSG #c :three", "BATCH -1",
		":me!m@h BATCH +2 draft/multiline #c", "@batch=2 :me!m@h PRIVMSG #c :"+long[:300], "BATCH -2")
	if len(n.multiOut) != 0 {
		t.Fatalf("pending: %+v", n.multiOut)
	}
	// refused (the channel's flood protection): said where it was typed, not sent again
	n.u.Input(b.ID, "1\n2\n3\n4\n5", "")
	next()
	feed(":s FAIL BATCH MULTILINE_MAX_LINES 3 :Too many lines in batch")
	errs := 0
	for _, l := range msgs() {
		if l.Type == "error" && strings.Contains(l.Text, "Too many lines") {
			errs++
		}
	}
	if errs != 1 || len(q) != 0 || len(n.multiOut) != 0 {
		t.Errorf("%d errors, %d sent", errs, len(q))
	}

	// dropped without a word (UnrealIRCd, +m): the PING after it tells
	n.u.Input(b.ID, "1\n2", "")
	var ping string
	for _, l := range next() {
		if tok, ok := strings.CutPrefix(l, "PING :"); ok {
			ping = tok
		}
	}
	feed(":s PONG s :" + ping)
	lost := 0
	for _, l := range msgs() {
		if strings.Contains(l.Text, "wasn't delivered") {
			lost++
		}
	}
	if ping == "" || lost != 1 || len(n.multiOut) != 0 {
		t.Errorf("ping %q, %d errors", ping, lost)
	}

	// no multiline on this server: one by one, without blank lines
	n.mu.Lock()
	delete(n.caps, "draft/multiline")
	n.mu.Unlock()
	n.u.Input(b.ID, "a\n\nb", "")
	if a, c := next(), next(); a[0] != "PRIVMSG #c :a" || c[0] != "PRIVMSG #c :b" {
		t.Errorf("%q %q", a, c)
	}
}

func TestMultiChunks(t *testing.T) {
	join := func(c []multiLine) string {
		s := ""
		for i, l := range c {
			if i > 0 && !l.concat {
				s += "\n"
			}
			s += l.text
		}
		return s
	}
	for _, c := range []struct {
		text         string
		lines, bytes int
		want         []string
	}{
		{"a\nb\nc\nd\ne", 2, 100, []string{"a\nb", "c\nd", "e"}},
		{"\n\na\n\n", 5, 100, []string{"a"}},
		{"\n \n", 5, 100, []string{" "}},
		{"\n\n", 5, 100, nil},
		{"a\n\nb", 2, 100, []string{"a", "b"}},
		{"aaaa\nbbbb", 9, 8, []string{"aaaa", "bbbb"}},
	} {
		var got []string
		for _, x := range multiChunks(c.text, 10, c.lines, c.bytes) {
			got = append(got, join(x))
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q", c.text, got)
		}
	}
	text := strings.Repeat("ação é ", 200) + "\n" + strings.Repeat("x", 500) + "\n\xff" + strings.Repeat("\x80", 50)
	var all strings.Builder
	for i, c := range multiChunks(text, 50, 7, 300) {
		size := -1
		for _, l := range c {
			size += len(l.text) + 1
			if len(l.text) > 50 {
				t.Errorf("%d bytes", len(l.text))
			}
		}
		if c[0].concat || len(c) > 7 || size > 300 {
			t.Errorf("chunk %d: %d lines, %d bytes", i, len(c), size)
		}
		all.WriteString(strings.ReplaceAll(join(c), "\n", ""))
	}
	if all.String() != strings.ReplaceAll(text, "\n", "") {
		t.Error("text lost")
	}
}

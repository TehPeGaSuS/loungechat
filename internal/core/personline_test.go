package core

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestHostAndAccountLines(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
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
	n.mu.Lock()
	n.nick = "me"
	// what a connection sets up (see connect)
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.getBuffer("*", "server")
	shared := n.getBuffer("#shared", "channel")
	other := n.getBuffer("#other", "channel")
	shared.Users[fold("alice")] = &chanUser{Nick: "alice"}
	n.mu.Unlock()

	for _, l := range []string{
		":alice!~a@old.host CHGHOST ~a new.cloak",
		":alice!~a@new.cloak ACCOUNT Alice",
		":alice!~a@new.cloak ACCOUNT *",
		":me!~m@h ACCOUNT Me", // ours, in no channel: server buffer
	} {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	texts := func(b *bufState) []string {
		msgs, err := m.store.History(ctx, b.ID, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range msgs {
			if x.Type == "chghost" || x.Type == "account" {
				out = append(out, x.Type+":"+x.Nick+":"+x.Text)
			}
		}
		return out
	}
	want := []string{"chghost:alice:~a@old.host ~a@new.cloak", "account:alice:Alice", "account:alice:"}
	if got := texts(shared); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("#shared = %q, want %q", got, want)
	}
	if got := texts(other); len(got) != 0 {
		t.Fatalf("#other = %q, want nothing", got)
	}
	if got := texts(n.buffers["*"]); len(got) != 1 || got[0] != "account:me:Me" {
		t.Fatalf("server buffer = %q", got)
	}
	if n.hosts[fold("alice")] != "~a@new.cloak" {
		t.Fatalf("alice's host = %q", n.hosts[fold("alice")])
	}
}

func TestSelfQuitLines(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	m.store.CreateNetwork(ctx, cfg)
	usr, _ := m.store.UserByID(ctx, uid)
	u, _ := m.User(usr)
	n := u.net(cfg.ID)
	n.mu.Lock()
	n.nick, n.connected = "me", true
	n.hosts = map[string]string{fold("me"): "~m@my.cloak"}
	in := n.getBuffer("#in", "channel")
	in.Joined = true
	in.Users[fold("me")] = &chanUser{Nick: "me"}
	parted := n.getBuffer("#parted", "channel")
	n.selfQuitLines("LoungeChat shutting down")
	n.mu.Unlock()
	last := func(b *bufState) string {
		msgs, _ := m.store.History(ctx, b.ID, 0, 5)
		if len(msgs) == 0 {
			return ""
		}
		x := msgs[len(msgs)-1]
		return x.Type + ":" + x.Nick + ":" + x.Text
	}
	if got := last(in); got != "quit:me:~m@my.cloak\x1fQuit: LoungeChat shutting down" {
		t.Fatalf("#in: %q", got)
	}
	if got := last(parted); got != "" {
		t.Fatalf("#parted got %q", got)
	}
	if !in.Joined {
		t.Fatal("#in must stay joined for the next connect")
	}
}

// Real names learnt from extended-join and SETNAME reach the network info
// browsers load, and follow a nick change.
func TestRealnamesInNetworkInfo(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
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
	n.mu.Lock()
	n.nick = "me"
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.getBuffer("*", "server")
	n.getBuffer("#c", "channel")
	n.mu.Unlock()
	n.whoQ = map[string]bool{"#c": true}
	cl := u.Attach("")
	for _, l := range []string{
		":alice!~a@h JOIN #c Alice :Alice Liddell",
		":bob!~b@h JOIN #c * :Bob",
		":bob!~b@h SETNAME :Robert",
		":alice!~a@h NICK :alicia",
		":carol!~c@h JOIN #c * :Carol",
		":carol!~c@h QUIT :bye",
		":srv 354 me 152 ~d h dave H * :Dave One",
		":srv 354 me 152 ~e h erin H * :Erin Two",
		":srv 315 me #c :End of WHO",
	} {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	n.mu.Lock()
	for _, k := range []string{"alicia", "bob", "dave", "erin"} {
		n.buffers["#c"].Users[k] = &chanUser{Nick: k}
	}
	n.mu.Unlock()
	got := n.info().Realnames
	if got["alicia"] != "Alice Liddell" || got["bob"] != "Robert" || got["alice"] != "" || got["carol"] != "" || got["dave"] != "Dave One" {
		t.Fatalf("realnames = %q", got)
	}
	// events: alice's name dropped on NICK, carol's on QUIT, the WHO in one batch
	var single, batches int
	var dropped []string
	for len(cl.C) > 0 {
		ev := <-cl.C
		switch {
		case ev.Type == "realname" && ev.Realname == "":
			dropped = append(dropped, ev.Nick)
		case ev.Type == "realname":
			single++
		case ev.Type == "realnames":
			batches++
			if ev.Realnames["dave"] != "Dave One" || ev.Realnames["erin"] != "Erin Two" {
				t.Fatalf("WHO batch = %q", ev.Realnames)
			}
		}
	}
	if batches != 1 || len(dropped) != 2 || dropped[0] != "alice" || dropped[1] != "carol" {
		t.Fatalf("batches=%d dropped=%q single=%d", batches, dropped, single)
	}
}

// Two stops at once (Disconnect, then Remove or shutdown within the QUIT
// wait) must not panic, and a start afterwards runs again.
func TestStopTwiceAtOnce(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, err := m.store.CreateUser(ctx, "tester", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "127.0.0.1", Port: 1, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	n := u.net(cfg.ID)
	n.start()
	done := make(chan bool)
	for i := 0; i < 2; i++ {
		go func() { n.stop("bye"); done <- true }()
	}
	<-done
	<-done
	if n.running() {
		t.Fatal("still running after stop")
	}
	n.start()
	if !n.running() {
		t.Fatal("start after stop didn't run")
	}
	n.stop("bye")
}

func TestISupportIcon(t *testing.T) {
	if got := isupportValue(`https://x.org/i.png?a\x3Db\x20c`); got != "https://x.org/i.png?a=b c" {
		t.Fatalf("isupportValue = %q", got)
	}
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, _ := m.User(usr)
	n := u.net(cfg.ID)
	n.mu.Lock()
	n.nick = "me"
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.getBuffer("*", "server")
	n.mu.Unlock()
	for _, l := range []string{
		":srv 005 me CHANTYPES=# draft/ICON=https://irc.example.org/icon.png?v\\x3D2 :are supported",
	} {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	if got := n.info().Icon; got != "https://irc.example.org/icon.png?v=2" {
		t.Fatalf("icon = %q", got)
	}
	n.mu.Lock()
	n.setIcon("javascript:alert(1)")
	n.mu.Unlock()
	if got := n.info().Icon; got != "" {
		t.Fatalf("bad icon kept: %q", got)
	}
}

func TestOpers(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, _ := m.User(usr)
	n := u.net(cfg.ID)
	n.mu.Lock()
	n.nick = "me"
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.whoQ = map[string]bool{"#c": true}
	n.getBuffer("*", "server")
	n.getBuffer("#c", "channel")
	n.mu.Unlock()
	for _, l := range []string{
		":srv 354 me 152 ~a h alice H*@ * :Alice",
		":srv 354 me 152 ~b h bob H * :Bob",
		":srv 315 me #c :End of WHO",
		":alice!~a@h NICK :alicia",
		":srv 354 me 152 ~c h carol G* * :Carol",
		":carol!~c@h QUIT :bye",
		"@draft/oper :dave!~d@h PRIVMSG #c :hi", // IRCv3 oper-tag
	} {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	got := n.info().Opers
	sort.Strings(got)
	if len(got) != 2 || got[0] != "alicia" || got[1] != "dave" {
		t.Fatalf("opers = %q, want [alicia dave]", got)
	}
}

func TestSelfUserModes(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, _ := m.User(usr)
	n := u.net(cfg.ID)
	n.mu.Lock()
	n.nick = "me"
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.getBuffer("*", "server")
	n.mu.Unlock()
	step := func(l string) {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	step(":srv 005 me BOT=B CHANTYPES=# :are supported by this server")
	step(":me MODE me :+iB")
	if b := n.info().Bots; len(b) != 1 || b[0] != "me" {
		t.Fatalf("after +B bots = %q, want [me]", b)
	}
	step(":srv 381 me :You are now an IRC Operator")
	if o := n.info().Opers; len(o) != 1 || o[0] != "me" {
		t.Fatalf("after 381 opers = %q, want [me]", o)
	}
	step(":me MODE me :-Bo")
	if b, o := n.info().Bots, n.info().Opers; len(b) != 0 || len(o) != 0 {
		t.Fatalf("after -Bo bots = %q opers = %q, want none", b, o)
	}
}

func TestChannelURLNumeric(t *testing.T) {
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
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
	n.mu.Lock()
	n.nick = "me"
	n.caps, n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]bool{}, map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	srv := n.getBuffer("*", "server")
	ch := n.getBuffer("#c", "channel")
	n.mu.Unlock()
	for _, l := range []string{
		":irc.test 328 me #c :https://example.org/chan",
		":irc.test 328 me #gone :https://example.org/gone", // not joined: server buffer
		":bob!~b@h PRIVMSG @#c :ops only",                  // STATUSMSG
	} {
		msg, err := irc.ParseMessage(l)
		if err != nil {
			t.Fatal(err)
		}
		n.handle(msg)
	}
	has := func(b *bufState, s string) bool {
		msgs, _ := m.store.History(ctx, b.ID, 0, 50)
		for _, x := range msgs {
			if strings.Contains(x.Text, s) {
				return true
			}
		}
		return false
	}
	if !has(ch, "https://example.org/chan") || has(srv, "example.org/chan") {
		t.Fatal("328 for a joined channel must go to that channel, not the server buffer")
	}
	if !has(srv, "https://example.org/gone") {
		t.Fatal("328 for an unknown channel must stay in the server buffer")
	}
	msgs, _ := m.store.History(ctx, ch.ID, 0, 50)
	found := false
	for _, x := range msgs {
		if x.Text == "ops only" {
			found = x.Target == "@#c"
		}
	}
	if !found {
		t.Fatal("PRIVMSG @#c must go to #c, marked with its @#c target")
	}
}

func TestAutoAwayGrace(t *testing.T) {
	old := awayGrace
	awayGrace = 80 * time.Millisecond
	defer func() { awayGrace = old }()
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	ctx := context.Background()
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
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
	q := make(chan string, 20)
	n.mu.Lock()
	n.connected, n.outq = true, q
	n.mu.Unlock()
	on := true
	c := u.Attach("1.2.3.4") // a browser is here before auto-away is switched on
	u.applySettings(ServerSettings{AutoAway: &on})
	sent := func(wait time.Duration) []string {
		var out []string
		deadline := time.After(wait)
		for {
			select {
			case l := <-q:
				out = append(out, l)
			case <-deadline:
				return out
			}
		}
	}
	if got := sent(50 * time.Millisecond); len(got) != 0 {
		t.Fatalf("attached: sent %q, want nothing", got)
	}
	// a reload: the tab goes and comes back within the grace period
	u.Detach(c)
	c = u.Attach("1.2.3.4")
	if got := sent(200 * time.Millisecond); len(got) != 0 {
		t.Fatalf("reload: sent %q, want nothing (no away/back flicker)", got)
	}
	// really gone: away after the grace period, not before
	u.Detach(c)
	if got := sent(30 * time.Millisecond); len(got) != 0 {
		t.Fatalf("within the grace period: sent %q", got)
	}
	if got := sent(200 * time.Millisecond); len(got) != 1 || got[0] != "AWAY :Away" {
		t.Fatalf("after the grace period: sent %q, want [AWAY :Away]", got)
	}
	// back: unaway once
	c = u.Attach("1.2.3.4")
	if got := sent(50 * time.Millisecond); len(got) != 1 || got[0] != "AWAY" {
		t.Fatalf("back: sent %q, want [AWAY]", got)
	}
	u.Detach(c)
}

func TestReactTags(t *testing.T) {
	for _, c := range []struct {
		tags   irc.Tags
		emoji  string
		remove bool
	}{
		{irc.Tags{"+draft/react": "👍", "+draft/reply": "m1"}, "👍", false},
		{irc.Tags{"+react": "👍", "+draft/reply": "m1"}, "👍", false},
		{irc.Tags{"+draft/unreact": "👍", "+draft/reply": "m1"}, "👍", true},
		{irc.Tags{"+unreact": "👍", "+draft/reply": "m1"}, "👍", true},
	} {
		e, ref, rm := reactTags(c.tags)
		if e != c.emoji || ref != "m1" || rm != c.remove {
			t.Errorf("reactTags(%v) = %q %q %v", c.tags, e, ref, rm)
		}
	}
}

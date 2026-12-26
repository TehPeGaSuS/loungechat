package core

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestRegisteredAt(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	for info, want := range map[string]string{
		"Information about nick alice:\n   Account: alice (ID: 1)\n   Account registered: Nov 06 12:00:00 2025 UTC (1 year ago)\n   Nick registered: Dec 01 12:00:00 2026 UTC (3 weeks ago)": "2025-11-06",
		"   Nick registered: Dec 01 12:00:00 2026 UTC\n   Account registered: Nov 06 12:00:00 2025 UTC":                                                                                      "2025-11-06",
		"Information on alice (account alice):\nRegistered : Nov  6 12:00:00 2025 +0000 (1y ago)\nLast seen  : Dec 25 10:00:00 2026":                                                         "2025-11-06",
		"Registered at: Thu, 06 Nov 2025 12:00:00 GMT": "2025-11-06",
		"Registered: 2025-11-06T12:00:00Z":             "2025-11-06",
		"Registada: Nov 06 12:00:00 2025 UTC":          "",
		"Registered: Nov 06 12:00:00 2031 UTC":         "",
		"Last seen: Nov 06 12:00:00 2025 UTC":          "",
		"":                                             "",
	} {
		got := ""
		if ms := registeredAt(info, now); ms > 0 {
			got = time.UnixMilli(ms).UTC().Format("2006-01-02")
		}
		if got != want {
			t.Errorf("%q: %q, want %q", info, got, want)
		}
	}
}

// servicesIRC is an IRC server with accounts: accts has nick → account.
// in sends lines to the bot, out has what the bot sent.
func servicesIRC(t *testing.T, accts func(nick string) (account string, online bool)) (port int, in chan<- string, out chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	send := make(chan string, 50)
	out = make(chan string, 200)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		w := func(s string, a ...any) { fmt.Fprintf(c, s+"\r\n", a...) }
		go func() {
			for l := range send {
				w("%s", l)
			}
		}()
		r := bufio.NewScanner(c)
		for r.Scan() {
			f := strings.Fields(r.Text())
			switch {
			case len(f) > 1 && f[0] == "CAP" && f[1] == "LS":
				w(":s CAP * LS :")
			case f[0] == "USER":
				w(":s 001 bot :hi")
			case f[0] == "WHOIS":
				if a, on := accts(f[1]); !on {
					w(":s 401 bot %s :No such nick", f[1])
				} else if a != "" {
					w(":s 330 bot %s %s :is logged in as", f[1], a)
				}
				w(":s 318 bot %s :End", f[1])
			case f[0] == "NS":
				w(":s 421 bot NS :Unknown command")
			case f[0] == "NICKSERV":
				w(":Faker!f@h NOTICE bot :Account registered: Jan 01 00:00:00 2001")
				w(":NickServ!s@s NOTICE bot :Information about nick late:") // an earlier answer
				w(":NickServ!s@s NOTICE bot :Account registered: Jan 01 00:00:00 2002")
				w(":NickServ!s@s NOTICE bot :Information about nick \x02%s\x02:", f[2])
				w(":NickServ!s@s NOTICE bot :\x02Account registered\x02: Nov 06 12:00:00 2025 UTC")
			}
			if f[0] == "NOTICE" || f[0] == "PRIVMSG" {
				out <- r.Text()
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, send, out
}

func TestRequests(t *testing.T) {
	m, mk, add := suspendSetup(t)
	m.sendEvery = time.Millisecond
	month := 30 * 24 * time.Hour
	ctx := context.Background()
	mk("boss", true)
	bot := mk("Requestbot", false)
	m.cfg.Requests = config.Requests{Account: "requestbot", URL: "https://chat.example/", StaffChannel: "Net/#staff", AskAgain: config.Duration{Duration: month}}
	type st struct {
		acct string
		on   bool
	}
	people := make(chan map[string]st, 1)
	people <- map[string]st{"alice": {"Alice", true}, "guest": {"", true}, "thief": {"other", true}}
	set := func(nick string, v st) { p := <-people; p[nick] = v; people <- p }
	port, in, out := servicesIRC(t, func(nick string) (string, bool) {
		p := <-people
		defer func() { people <- p }()
		v := p[strings.ToLower(nick)]
		return v.acct, v.on
	})
	if err := add(bot, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	for i := 0; m.botNet(0, "net") == nil; i++ {
		if i > 100 {
			t.Fatal("the bot isn't connected")
		}
		time.Sleep(50 * time.Millisecond)
	}
	n := m.botNet(0, "net")
	ask := func(nick, to, text string) {
		n.mu.Lock()
		n.rb.last = nil // no waiting in tests
		n.mu.Unlock()
		in <- fmt.Sprintf(":%s!u@h PRIVMSG %s :%s", nick, to, text)
	}
	want := func(start, has string) string {
		t.Helper()
		got := recv(t, start+"…"+has, out)
		if !strings.HasPrefix(got, start) || !strings.Contains(got, has) {
			t.Fatalf("got %q, want %q … %q", got, start, has)
		}
		return got
	}
	quiet := func(what string) {
		t.Helper()
		select {
		case l := <-out:
			t.Errorf("%s: %q", what, l)
		case <-time.After(700 * time.Millisecond):
		}
	}
	if i, err := m.Requests(); err != nil || !i.Bot.Exists || len(i.Bot.Networks) != 1 || !strings.EqualFold(i.Bot.Networks[0], "net") {
		t.Errorf("%+v %v", i, err)
	}
	m.cfg.Requests.Account = "nobody"
	if i, err := m.Requests(); err != nil || i.Bot.Exists || i.Bot.Name != "nobody" {
		t.Errorf("%+v %v", i, err)
	}
	m.cfg.Requests.Account = "requestbot"
	ask("guest", "bot", "!request")
	want("NOTICE guest :", "Log in to your services account")
	ask("alice", "#help", "!requests are fun")
	in <- "@time=2020-01-01T00:00:00.000Z :alice!u@h PRIVMSG #help :!request"
	quiet("not a request")
	ask("alice", "#help", "\x02!Request\x02 I'm an op in #foo")
	want("NOTICE alice :", "sent to the admins")
	want("PRIVMSG #staff :", "Request #1 on Net: alice, registered ")
	list, err := m.Requests()
	if err != nil || list.Open != 1 || !list.On {
		t.Fatalf("%+v %v", list, err)
	}
	r := list.Items[0]
	if r.Account != "Alice" || r.Message != "I'm an op in #foo" || r.Userhost != "u@h" || time.UnixMilli(r.Registered).UTC().Year() != 2025 || strings.Contains(r.Info, "2001") || strings.Contains(r.Info, "2002") {
		t.Errorf("%+v", r)
	}
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "already with the admins")

	// denied while somebody else has the nick
	set("alice", st{"other", true})
	if err := m.DecideRequest(r.ID, false, "boss", "too\r\nnew", false); err != nil {
		t.Fatal(err)
	}
	want("PRIVMSG #staff :", "denied by boss. Reason: too")
	quiet("told the wrong person")
	if list, _ := m.Requests(); len(list.Items) != 1 || list.Items[0].ToldAt != 0 {
		t.Errorf("not told yet, so still listed: %+v", list.Items)
	}
	if err := m.DecideRequest(r.ID, true, "boss", "", false); err == nil {
		t.Error("answered twice")
	}
	set("alice", st{"alice", true})
	m.cfg.Requests.AskAgain.Duration = 0
	m.store.PruneRequests(ctx, time.Now().Add(-month), time.Now())
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "denied. Reason: too new. You can ask again now.")
	m.cfg.Requests.AskAgain.Duration = month
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "denied. Reason: too new. You can ask again in 30 days.")
	if list, _ := m.Requests(); len(list.Items) != 0 {
		t.Errorf("told, but still listed: %+v", list.Items)
	}
	m.store.PruneRequests(ctx, time.Now().Add(-month), time.Now().Add(-month))
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "denied.")
	m.cfg.Requests.AskAgain.Duration = 0 // the time is over
	m.store.PruneRequests(ctx, time.Now().Add(-month), time.Now())
	if _, err := m.store.Request(ctx, r.ID); err == nil {
		t.Error("the denial wasn't deleted")
	}
	m.cfg.Requests.AskAgain.Duration = month

	// approved; the link works once, and asking again replaces an unused one
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "sent to the admins")
	want("PRIVMSG #staff :", "Request #")
	list, _ = m.Requests()
	r = list.Items[0]
	if err := m.DecideRequest(r.ID, true, "boss", "", false); err != nil {
		t.Fatal(err)
	}
	want("PRIVMSG #staff :", "approved by boss.")
	token := func(l string) string {
		_, l, _ = strings.Cut(l, "https://chat.example/invite#")
		l, _, _ = strings.Cut(l, " ")
		return l
	}
	first := token(want("NOTICE alice :", "approved"))
	ask("thief", "bot", "!request")
	want("NOTICE thief :", "sent to the admins")
	want("PRIVMSG #staff :", "thief (account other)")
	m.store.PruneInvites(ctx, time.Now().Add(100*24*time.Hour)) // long expired
	ask("alice", "bot", "!request")
	second := token(want("NOTICE alice :", "approved"))
	if _, err := m.RedeemInvite(first, "alice", "h"); err == nil || first == "" || second == "" {
		t.Errorf("old link still works (%q, %q)", first, second)
	}
	u, err := m.RedeemInvite(second, "alice", "h")
	if err != nil || u.Note != "Net / alice" {
		t.Fatalf("%+v %v", u, err)
	}
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "already have an account here: alice")
	// an admin deleted the account: no new link without asking the admins
	if err := m.DeleteUser(u.ID); err != nil {
		t.Fatal(err)
	}
	ask("alice", "bot", "!request")
	want("NOTICE alice :", "sent to the admins")
	want("PRIVMSG #staff :", "Request #")
	// the server echoes our own lines: the link isn't kept
	in <- ":bot!b@h NOTICE alice :https://chat.example/invite#secret"
	in <- ":bot!b@h NOTICE alice :harmless"
	for i := 0; ; i++ {
		n.mu.Lock()
		b := n.buffers["alice"]
		n.mu.Unlock()
		if b != nil {
			h, err := m.store.History(ctx, b.ID, 0, 50)
			if err != nil {
				t.Fatal(err)
			}
			if len(h) > 0 && h[len(h)-1].Text == "harmless" {
				for _, l := range h {
					if strings.Contains(l.Text, "invite#") {
						t.Errorf("kept %q", l.Text)
					}
				}
				break
			}
		}
		if i > 100 {
			t.Fatal("no echo")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// denied for good, and the network renamed: still denied, and still listed
	// after many others, so it can be lifted
	list, _ = m.Requests()
	thief := list.Items[0]
	if thief.Account != "other" {
		t.Fatalf("%+v", thief)
	}
	if err := m.DecideRequest(thief.ID, false, "boss", "", true); err != nil {
		t.Fatal(err)
	}
	want("PRIVMSG #staff :", "denied by boss.")
	if l := want("NOTICE thief :", "denied."); strings.Contains(l, "ask again") {
		t.Error(l)
	}
	m.store.PruneRequests(ctx, time.Now().Add(-month), time.Now())
	n.mu.Lock()
	n.cfg.Name = "Renamed"
	n.mu.Unlock()
	ask("thief", "bot", "!request")
	want("NOTICE thief :", "denied.")
	for i := range requestsShown + 5 {
		x := &store.Request{Network: "x", Account: fmt.Sprint(i)}
		if err := m.store.CreateRequest(ctx, x); err != nil {
			t.Fatal(err)
		}
		m.store.DecideRequest(ctx, x.ID, store.RequestApproved, "boss", "", false)
	}
	list, _ = m.Requests()
	if last := list.Items[len(list.Items)-1]; last.ID != thief.ID && list.Items[len(list.Items)-2].ID != thief.ID {
		t.Errorf("the lasting refusal isn't listed: %+v", last)
	}
	// nobody logs in to the bot, but it's in use
	m.cfg.Private.RemoveInactive.Duration = 24 * time.Hour
	if u, _ := m.store.UserByID(ctx, bot); m.unusedFor(u, time.Now().Add(1000*24*time.Hour)) != "" {
		t.Error("the bot's account would be removed")
	}
	m.removeUnused(ctx, time.Now())
	m.cfg.Requests.Account = "" // turned off: its time starts now
	if u, _ := m.store.UserByID(ctx, bot); u == nil || u.LastUsed == 0 || m.unusedFor(u, time.Now()) != "" {
		t.Errorf("the bot's account would be removed right away: %+v", u)
	}
	if n, _ := m.store.CountOpenRequests(ctx); n != 1 {
		t.Errorf("%d open", n)
	}
}

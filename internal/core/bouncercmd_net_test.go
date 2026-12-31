package core

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/config"
)

// bouncerRig is an app talking to *bouncer: ask returns its answers.
func bouncerRig(d *Down) (ask func(string) string) {
	return func(cmd string) string {
		d.handle(&irc.Message{Command: "PRIVMSG", Params: []string{"*bouncer", cmd}})
		var out []string
		for len(d.out) > 0 {
			_, text, _ := strings.Cut(<-d.out, "PRIVMSG nick :")
			out = append(out, text)
		}
		return strings.Join(out, "\n")
	}
}

func TestBouncerNetworks(t *testing.T) {
	m, mk, add := suspendSetup(t)
	port, joined, quits := fakeIRC(t)
	alice := mk("alice", false)
	if err := add(alice, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	u := m.loaded(alice)
	one := u.findNet("Net")
	d := &Down{m: m, u: u, registered: true, nick: "nick", ip: "127.0.0.1", out: make(chan string, 100), closed: make(chan struct{}),
		caps: map[string]bool{}, pending: map[string]int{}}
	ask := bouncerRig(d)
	want := func(cmd, re string) {
		t.Helper()
		if got := ask(cmd); !regexp.MustCompile(`^(?s:` + re + `)$`).MatchString(got) {
			t.Errorf("%s: %q, want %s", cmd, got, re)
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("not ", what)
			}
		}
	}
	connected := func(n *NetConn) func() bool {
		return func() bool { n.mu.Lock(); defer n.mu.Unlock(); return n.connected }
	}
	until("connected", connected(one))

	want("network", regexp.QuoteMeta(strings.Join(networkHelp, "\n")))
	want("network list", `Net: connected as nick \(127\.0\.0\.1/\d+, no TLS\)`)
	want("network connect net", "Already connected to Net")
	want("network connect nope", "No network called nope")

	// off, and on again
	want("network disconnect net", "Disconnecting from Net.*")
	recv(t, "QUIT", quits)
	until("stopped", func() bool { return !one.running() })
	if nets, _ := m.store.Networks(t.Context(), alice); nets[0].Enabled {
		t.Error("would connect again at the next start")
	}
	want("network list", `Net: disconnected .*`)
	want("network disconnect net", "Net isn't connected")
	want("network connect net", "Connecting to Net")
	recv(t, "connection", joined)
	until("connected", connected(one))

	want("network disconnect net", "Disconnecting from Net.*") // and at once on again
	want("network connect net", "Connecting to Net")
	recv(t, "connection", joined)
	until("connected", connected(one))
	if nets, _ := m.store.Networks(t.Context(), alice); !nets[0].Enabled {
		t.Error("off after the next start")
	}
	one.stopIfOff("late") // a disconnect that only gets its turn now
	if !one.running() || !connected(one)() {
		t.Error("a late disconnect closed the new connection")
	}
	for range 20 { // /disconnect and /connect in the browser
		_ = one.command(nil, "disconnect", "")
		_ = one.command(nil, "connect", "")
	}
	time.Sleep(50 * time.Millisecond)
	until("connected", connected(one))
	for len(joined) > 0 {
		<-joined
	}

	// add
	host := "127.0.0.1/" + itoa(port)
	want("network add", "Usage: network add.*")
	want("network add Two", "Usage: network add.*")
	want("network add net "+host, "You already have a network called net")
	want("network add Two 127.0.0.1/70000", "The port is a number.*")
	want("network add Two http://x", "Server must be.*|WebSocket.*")
	want("network add Two "+host+" al -notls", "Added Two, connecting to 127.0.0.1")
	recv(t, "connection", joined)
	two := u.findNet("Two")
	two.mu.Lock()
	c := *two.cfg
	two.mu.Unlock()
	if c.Nick != "al" || c.TLS || c.Port != port || !c.Enabled {
		t.Errorf("added %+v", c)
	}
	want("network add Three 192.0.2.1", "Added Three.*")
	three := u.findNet("Three")
	three.mu.Lock()
	c = *three.cfg
	three.mu.Unlock()
	if c.Nick != "alice" || !c.TLS || c.Port != 6697 {
		t.Errorf("defaults %+v", c)
	}

	// another server or name
	want("network set", "Usage.*")
	want("network set two", "Usage.*")
	want("network set two tls maybe", "Say on or off after tls")
	want("network set two port 0", "The port is a number.*")
	want("network set two name net", "You already have a network called net")
	want("network set three tls off", `Three is now at 192\.0\.2\.1/6667, no TLS\. Reconnecting to use it\.`)
	want("network set three host 192.0.2.2/7000", `Three is now at 192\.0\.2\.2/7000, no TLS\..*`)
	want("network set three port 6667", `Three is now at 192\.0\.2\.2/6667, no TLS\..*`)
	want("network set three tls on", `Three is now at 192\.0\.2\.2/6697\..*`)
	want("network set three name My Three", `Three is now called My Three\.`)
	want("network set my_three name Three", `My Three is now called Three\.`)

	// WebSocket servers have a usual port of their own
	want("network set three host wss://192.0.2.4", `Three is now at wss://192\.0\.2\.4\. .*`)
	want("network set three port 8097", `Three is now at wss://192\.0\.2\.4:8097\. .*`)
	want("network set three tls off", "Wss:// has TLS.*")
	want("network set three host 192.0.2.1", `Three is now at 192\.0\.2\.1/6697\. .*`)

	// names in any script, and numbers
	if err := u.RemoveNetwork(u.findNet("Three").cfg.ID); err != nil {
		t.Fatal(err)
	}
	want("network add Дом 192.0.2.1", "Added Дом.*")
	want("network add Чат 192.0.2.1", "Added Чат.*")
	want("network add дом 192.0.2.1", "You already have.*")
	want("identity sasl Чат acct pass", "SASL account and password saved for Чат.*")
	num := itoa(int(one.cfg.ID))
	want("network add "+num+" 192.0.2.1", "Added "+num+".*")
	if u.findNet(num) == one || u.findNet("___") == nil || u.findNet("ЧАТ").name() != "Чат" {
		t.Error("wrong network")
	}
	if b := (&Down{u: u, netName: num, bindID: true}); b.wantedNet() != one {
		t.Error("BIND takes an id")
	}
	for _, name := range []string{"Дом", "Чат", num} {
		if name == "Чат" && u.findNet(name).cfg.SASLUser != "acct" || name == "Дом" && u.findNet(name).cfg.SASLUser != "" {
			t.Error("login saved on the wrong network")
		}
		if err := u.RemoveNetwork(u.netNamed(name).cfg.ID); err != nil {
			t.Fatal(err)
		}
	}
	want("network add Three 192.0.2.1", "Added Three.*")

	// deleting takes the code, once, for that network
	code := func(name string) string {
		t.Helper()
		got := ask("network del " + name)
		x := regexp.MustCompile(`: network del ` + name + ` (\d{4})$`).FindStringSubmatch(got)
		if x == nil {
			t.Fatalf("no code in %q", got)
		}
		return x[1]
	}
	bad := "That code isn't valid; nothing was deleted.*"
	want("network del two 1234", bad)
	k := code("two")
	want("network del net "+k, bad)
	want("network del two "+k, bad) // used up
	k = code("two")
	d.delUntil = time.Now().Add(-time.Second)
	want("network del two "+k, bad)
	if u.findNet("Two") == nil {
		t.Fatal("deleted without a valid code")
	}
	want("network del two "+code("two"), "Deleting Two\nDeleted Two")
	if nets, _ := m.store.Networks(t.Context(), alice); u.findNet("Two") != nil || len(nets) != 2 {
		t.Error("still there")
	}

	// the admin's rules
	m.cfg.Now().Networks.MaxPerUser = 2
	want("network add Four 192.0.2.1", "Your account has all the networks.*")
	m.cfg.Now().Networks.MaxPerUser = 0
	m.cfg.Now().Networks.Lock = true
	m.cfg.Now().Networks.Allowed = []config.LockedNetwork{{Name: "Only", Host: "127.0.0.1", Port: port}}
	want("network add Four 192.0.2.1", "This server only allows.*Only")
	want("network set three host 192.0.2.3", "The admin decides.*")
	want("network add Only", "Added Only, connecting to 127.0.0.1")
}

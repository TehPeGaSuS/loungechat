package core

import (
	"strings"
	"testing"

	"gopkg.in/irc.v4"
)

func TestNetsplit(t *testing.T) {
	n, b, _, feed, msgs := multiRig(t)
	n.caps["extended-join"] = true
	join := func() {
		feed(":a!a@h JOIN #c", ":b!b@h JOIN #c", ":c!c@h JOIN #c")
	}
	targets := func(skip int) string {
		var s []string
		l := msgs()
		for _, m := range l[skip:] {
			s = append(s, m.Type+" "+m.Nick+" "+m.Target)
		}
		return strings.Join(s, "|")
	}
	join()
	// by batch, whatever the message says
	feed(":s BATCH +1 netsplit hub.x leaf.x", "@batch=1 :a!a@h QUIT :bye", "@batch=1 :b!b@h QUIT :bye", "BATCH -1", ":c!c@h QUIT :Quit: hub.x leaf.x",
		":s BATCH +2 netjoin hub.x leaf.x", "@batch=2 :a!a@h JOIN #c", "@batch=2 :b!b@h JOIN #c", "BATCH -2", ":c!c@h JOIN #c")
	if got, want := targets(3), "quit a hub.x leaf.x|quit b hub.x leaf.x|quit c |join a hub.x leaf.x|join b hub.x leaf.x|join c "; got != want {
		t.Errorf("batches:\n%s\n%s", got, want)
	}
	if len(b.Users) != 3 || len(n.batches) != 0 || len(n.splitOut) != 0 {
		t.Errorf("%d users, %d batches, %v", len(b.Users), len(n.batches), n.splitOut)
	}
	// by the message (UnrealIRCd with hidden servers); a second join is an ordinary one
	feed(":a!a@h QUIT :*.net *.split", ":b!b@h QUIT :see you.later", ":a!a@h JOIN #c", ":a!a@h PART #c", ":a!a@h JOIN #c", ":b!b@h JOIN #c")
	if got, want := targets(9), "quit a *.net *.split|quit b |join a *.net *.split|part a |join a |join b "; got != want {
		t.Errorf("messages:\n%s\n%s", got, want)
	}
	for q, want := range map[string]bool{"a.b c.d": true, "irc1.x.org services.x.org": true, "Quit: a.b c.d": false, "hello world": false, "a.b": false, "a.b c.d e.f": false, "a..b c.d": false, "Ping timeout: 2.5 s.": false} {
		if splitQuit.MatchString(q) != want {
			t.Errorf("%q: not %v", q, want)
		}
	}
}

func TestNetsplitDown(t *testing.T) {
	mk := func(caps ...string) *Down {
		d := &Down{out: make(chan string, 20), closed: make(chan struct{}), caps: map[string]bool{}}
		for _, c := range caps {
			d.caps[c] = true
		}
		return d
	}
	with, without := mk("batch"), mk()
	n := &NetConn{downs: map[*Down]bool{with: true, without: true}, batches: map[string]*batchInfo{}}
	send := func(l string) { n.forwardDown(irc.MustParseMessage(l)) }
	send(":s BATCH +1 netsplit hub.x leaf.x")
	send("@batch=1 :a!a@h QUIT :hub.x leaf.x")
	late := mk("batch") // attached in the middle: hasn't seen the start
	n.downs[late] = true
	send("@batch=1 :b!b@h QUIT :hub.x leaf.x")
	send(":s BATCH -1")
	send(":s BATCH +2 labeled-response")
	send(":s BATCH -2")
	read := func(d *Down) string {
		var s []string
		for len(d.out) > 0 {
			s = append(s, strings.TrimSpace(<-d.out))
		}
		return strings.Join(s, "\n")
	}
	a, b := ":a!a@h QUIT :hub.x leaf.x", ":b!b@h QUIT :hub.x leaf.x"
	for d, want := range map[*Down]string{with: ":s BATCH +up1 netsplit hub.x leaf.x\n@batch=up1 " + a + "\n@batch=up1 " + b + "\n:s BATCH -up1", without: a + "\n" + b, late: b} {
		if got := read(d); got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	}
}

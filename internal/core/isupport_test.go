package core

import (
	"strings"
	"testing"
)

func TestISupportChanges(t *testing.T) {
	n, _, _, feed, _ := multiRig(t)
	n.servName = "s"
	mk := func(caps ...string) *Down {
		d := &Down{out: make(chan string, 50), closed: make(chan struct{}), caps: map[string]bool{}, nick: "me"}
		for _, c := range caps {
			d.caps[c] = true
		}
		return d
	}
	plain, ext := mk("batch"), mk("batch", extISupport)
	read := func(d *Down) string {
		var s []string
		for len(d.out) > 0 {
			s = append(s, strings.TrimSpace(<-d.out))
		}
		return strings.Join(s, "|")
	}
	feed(":s 005 me NICKLEN=30 WHOX CHATHISTORY=50 CLIENTTAGDENY=* :are supported by this server")
	n.downs = map[*Down]bool{plain: true, ext: true}
	feed(":s BATCH +x draft/isupport", "@batch=x :s 005 me NICKLEN=40 -WHOX -CLIENTTAGDENY CHATHISTORY=20 :are supported by this server", "BATCH -x")
	if got := strings.Join(n.isupport, " "); got != "NICKLEN=40 CHATHISTORY=20" || n.whox || n.tagDeny != "" {
		t.Errorf("%q %v %q", got, n.whox, n.tagDeny)
	}
	const l = ":s 005 me NICKLEN=40 -WHOX -CLIENTTAGDENY :are supported by this server"
	if got := read(plain); got != l {
		t.Errorf("plain: %q", got)
	}
	if got := read(ext); got != ":s BATCH +is1 draft/isupport|@batch=is1 "+l+"|:s BATCH -is1" {
		t.Errorf("extended: %q", got)
	}
	// asked for, before registration and on a network
	early := mk("batch", extISupport)
	early.nick = ""
	early.isupportCmd()
	if got := read(early); !strings.Contains(got, "@batch=is1 :loungechat 005 * CASEMAPPING=ascii BOUNCER_NETID= UTF8ONLY :are") {
		t.Errorf("before: %q", got)
	}
	plain.n = n
	plain.isupportCmd()
	if got := read(plain); !strings.HasPrefix(got, ":s 005 me NICKLEN=40 BOUNCER_NETID=") || strings.Count(got, "CHATHISTORY") != 1 {
		t.Errorf("after: %q", got)
	}
}

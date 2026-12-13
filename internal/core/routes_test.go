package core

import (
	"testing"

	"gopkg.in/irc.v4"
)

func TestRouteReplies(t *testing.T) {
	n := &NetConn{chanTypes: "#&"}
	a := &Down{closed: make(chan struct{})}
	ask := func(line string) {
		r := n.newRoute(irc.MustParseMessage(line))
		if r == nil {
			t.Fatalf("%q: not routed", line)
		}
		r.d = a
		n.routes = append(n.routes, r)
	}
	got := func(line string) bool { return n.routeReply(irc.MustParseMessage(line)) == a }

	ask("WHOIS nosuch")
	if !got(":srv 401 me nosuch :No such nick") || !got(":srv 318 me nosuch :End of /WHOIS list.") {
		t.Error("WHOIS: 401 and 318 should both go to the client")
	}
	ask("MODE #c")
	if !got(":srv 324 me #c +nt") || !got(":srv 329 me #c 1700000000") {
		t.Error("MODE #c: 324 and the 329 after it should go to the client")
	}
	ask("WHO #c")
	if got(":srv 352 me #other u h s n H :0 r") {
		t.Error("WHO #c must not take replies about another channel")
	}
	if !got(":srv 352 me #c u h s n H :0 r") || !got(":srv 315 me #c :End of /WHO list.") {
		t.Error("WHO #c replies should go to the client")
	}
	if got(":srv 315 me #c :End of /WHO list.") {
		t.Error("finished queries must not take more replies")
	}
	if n.newRoute(irc.MustParseMessage("MODE #c +o bob")) != nil || n.newRoute(irc.MustParseMessage("PRIVMSG #c :hi")) != nil {
		t.Error("mode changes and messages are not queries")
	}
	if len(n.routes) != 0 {
		t.Errorf("%d routes left over", len(n.routes))
	}

	// LoungeChat's own WHOX on join is answered first: its 315 is ours, and
	// the client's WHO #c keeps going until its own 315
	n.whoQ = map[string]bool{"#c": true}
	ask("WHO #c")
	if got(":srv 354 me "+whoToken+" u h n H 0 :r") || got(":srv 315 me #c :End of /WHO list.") {
		t.Error("LoungeChat's own WHOX replies went to the client")
	}
	delete(n.whoQ, "#c") // handle() does this on our 315
	if !got(":srv 352 me #c u h s n H :0 r") || !got(":srv 315 me #c :End of /WHO list.") {
		t.Error("the client's own WHO #c replies were lost")
	}
}

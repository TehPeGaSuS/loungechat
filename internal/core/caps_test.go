package core

import (
	"strings"
	"testing"
)

func TestSyncCapsRelaysNetworkCaps(t *testing.T) {
	d := &Down{out: make(chan string, 8), closed: make(chan struct{}), caps: map[string]bool{"cap-notify": true, "setname": true}, nick: "me"}
	d.offered = capSet(nil) // CAP LS before binding: everything

	// bound to a network with only away-notify
	d.syncCaps(map[string]bool{"away-notify": true}, "srv")
	del := <-d.out
	if !strings.HasPrefix(del, ":srv CAP me DEL :") || !strings.Contains(del, "setname") || strings.Contains(del, "away-notify") || strings.Contains(del, "server-time") {
		t.Fatalf("DEL = %q", del)
	}
	if d.caps["setname"] {
		t.Fatal("setname still enabled after DEL")
	}

	// the network gains setname
	d.syncCaps(map[string]bool{"away-notify": true, "setname": true}, "srv")
	if got := <-d.out; got != ":srv CAP me NEW :setname" {
		t.Fatalf("NEW = %q", got)
	}

	// nothing changes: nothing sent
	d.syncCaps(map[string]bool{"away-notify": true, "setname": true}, "srv")
	select {
	case l := <-d.out:
		t.Fatalf("unexpected %q", l)
	default:
	}
}

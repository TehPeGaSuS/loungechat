package core

import (
	"testing"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/store"
)

func TestModesLine(t *testing.T) {
	n := &NetConn{u: &UserState{}, cfg: &store.Network{}, buffers: map[string]*bufState{"#a": {Buffer: &store.Buffer{ID: 1}}}}
	line := func(s string) bool { return n.modesLine(irc.MustParseMessage(s)) }
	if line(":s 324 me #a +nt") {
		t.Fatal("took a reply nobody asked for")
	}
	n.modesTo = map[string]time.Time{"#a": time.Now()}
	if line(":s 324 me #b +nt") {
		t.Error("took another channel's modes")
	}
	if !line(":s 324 me #A +ntl 20") {
		t.Error("reply not taken")
	}
	if line(":s 324 me #a +nt") {
		t.Error("took a second reply")
	}
	n.modesTo["#a"] = time.Now().Add(-2 * time.Minute)
	if line(":s 324 me #a +nt") {
		t.Error("took a reply to an old request")
	}
}

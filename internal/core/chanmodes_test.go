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

func TestModeTab(t *testing.T) {
	other := &bufState{Buffer: &store.Buffer{ID: 2}}
	n := &NetConn{chanTypes: "#", buffers: map[string]*bufState{"#a": {Buffer: &store.Buffer{ID: 1, Joined: true}}, "#out": {Buffer: &store.Buffer{ID: 3}}}, byID: map[int64]*bufState{2: other}}
	n.modeAsk("#A", other)
	if n.modeTab("#a") != other || n.modeTab("#a") != nil {
		t.Error("the reply should go to the asking tab, once")
	}
	for _, args := range []string{"#out", "#a +m", "me"} {
		if n.modeAsk(args, other); len(n.modeTo) != 0 {
			t.Errorf("%q is not for the asking tab", args)
		}
	}
	n.modeAsk("#a", other)
	delete(n.byID, 2)
	if n.modeTab("#a") != nil {
		t.Error("the asking tab was closed")
	}
}

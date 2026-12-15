package core

import (
	"testing"

	"gopkg.in/irc.v4"

	"loungechat/internal/store"
)

func TestBanLine(t *testing.T) {
	n := &NetConn{u: &UserState{}, cfg: &store.Network{}}
	line := func(s string) bool { return n.banLine(irc.MustParseMessage(s)) }
	if line(":s 367 me #a *!*@x op 5") || line(":s 368 me #a :End of Channel Ban List") {
		t.Fatal("took a list nobody asked for")
	}
	n.askBans("#A", 7)
	req := n.bansTo["#a"]
	if !line(":s 367 me #a *!*@x op!u@h 1700000000") || !line(":s 367 me #a ~account:foo") {
		t.Fatal("ban not taken")
	}
	if line(":s 367 me #b *!*@x op 5") {
		t.Error("took another channel's ban")
	}
	if !line(":s 368 me #a :End of Channel Ban List") {
		t.Fatal("end not taken")
	}
	b := req.list.Bans
	if len(b) != 2 || b[0] != (Ban{"*!*@x", "op!u@h", 1700000000}) || b[1] != (Ban{Mask: "~account:foo"}) {
		t.Errorf("bans: %+v", b)
	}
	if len(n.bansTo) != 0 {
		t.Error("request not finished")
	}
	n.askBans("#a", 7)
	req = n.bansTo["#a"]
	if !line(":s 482 me #a :You're not channel operator") || req.list.Error != "You're not channel operator" {
		t.Errorf("refusal: %+v", req.list)
	}
	if line(":s 482 me #a :You're not channel operator") {
		t.Error("took an unrelated error")
	}
}

package core

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/store"
)

func TestReplyTab(t *testing.T) {
	srv := &bufState{Buffer: &store.Buffer{}}
	srv.ID, srv.Kind = 1, "server"
	ch := &bufState{Buffer: &store.Buffer{}}
	ch.ID, ch.Kind, ch.Name, ch.Joined = 2, "channel", "#a", true
	n := &NetConn{caps: map[string]bool{"labeled-response": true, "batch": true, "message-tags": true}, chanTypes: "#",
		buffers: map[string]*bufState{"*": srv, "#a": ch}, byID: map[int64]*bufState{1: srv, 2: ch}, batches: map[string]*batchInfo{}}
	if n.newLabel(srv, "MODE") != "" || n.newLabel(ch, "whois") != "" || n.newLabel(nil, "MODE") != "" {
		t.Error("label where none is wanted")
	}
	for line, want := range map[string]*bufState{
		":s 367 me #a *!*@x by 1":          ch,
		":s 324 me #other +n":              nil, // not in it
		":s 403 me #other :No such":        ch,
		":s 404 me #a :Cannot send":        ch,
		":s 221 me +i":                     nil,
		":s FAIL X CODE :no":               ch,
		":me!u@h PRIVMSG #a :echo":         nil,
		":ChanServ!s@s NOTICE me :Syntax:": nil,
	} {
		l := n.newLabel(ch, "MODE")
		if l == "" {
			t.Fatal("no label")
		}
		m := irc.MustParseMessage("@label=" + l + " " + line)
		if got := n.replyTab(m, n.asked(m)); got != want {
			t.Errorf("%s: %v", line, got)
		}
		if n.asked(m) != nil {
			t.Errorf("%s: label used twice", line)
		}
		n.batches["b"] = &batchInfo{asked: &labelReq{buf: 2, at: time.Now()}}
		m = irc.MustParseMessage("@batch=b " + line)
		if got := n.replyTab(m, n.asked(m)); got != want {
			t.Errorf("%s in a batch: %v", line, got)
		}
	}
	for range 2000 {
		n.newLabel(ch, "MODE")
	}
	if len(n.labels) > 1000 {
		t.Error("labels pile up:", len(n.labels))
	}
	if got := n.labelTags(srv, "PRIVMSG", []string{"+draft/reply=x"}); got != "@+draft/reply=x " {
		t.Error(got)
	}
	if got := n.labelTags(ch, "PRIVMSG", []string{"+draft/reply=x"}); !strings.HasPrefix(got, "@label=lc") || !strings.HasSuffix(got, ";+draft/reply=x ") {
		t.Error(got)
	}
	n.caps["labeled-response"] = false
	if n.labelTags(ch, "PRIVMSG", nil) != "" {
		t.Error("label without the cap")
	}
}

// Answers about the server go to the server tab, errors to where it was typed.
func TestReplyTabAboutServer(t *testing.T) {
	ch := &bufState{Buffer: &store.Buffer{}}
	ch.ID, ch.Kind, ch.Name, ch.Joined = 2, "channel", "#a", true
	n := &NetConn{caps: map[string]bool{"labeled-response": true, "batch": true, "message-tags": true}, chanTypes: "#",
		buffers: map[string]*bufState{"#a": ch}, byID: map[int64]*bufState{2: ch}, batches: map[string]*batchInfo{}}
	for line, want := range map[string]*bufState{
		"705 me x :help text":     nil,
		"372 me :- motd":          nil,
		"351 me Unreal":           nil,
		"481 me :Not an operator": ch,
		"524 me x :No such help":  ch,
		"723 me x :No privilege":  ch,
		"FAIL HELPOP X :no":       ch,
	} {
		m := irc.MustParseMessage("@label=" + n.newLabel(ch, "helpop") + " :s " + line)
		if got := n.replyTab(m, n.asked(m)); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
}

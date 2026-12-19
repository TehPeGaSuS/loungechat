package core

import "testing"

func TestChannelContext(t *testing.T) {
	n, b, _, feed, msgs := multiRig(t)
	feed(":me!m@h JOIN #c", ":bot!b@h JOIN #c", ":x!x@h JOIN #c")
	skip := len(msgs())
	feed("@+channel-context=#c :bot!b@h NOTICE me :one",
		"@+draft/channel-context=#C :bot!b@h PRIVMSG me :two",
		"@+draft/channel-context=#c :me!m@h PRIVMSG x :three")
	// not in the channel, not a channel, a channel we're not in, STATUSMSG
	feed("@+channel-context=#c :out!o@h NOTICE me :no1", "@+channel-context=c :bot!b@h NOTICE me :no2", "@+channel-context=#d :bot!b@h NOTICE me :no3")
	l := msgs()[skip:]
	if len(l) != 3 || l[0].Text != "one" || l[0].Target != "me" || l[0].Highlight || !l[1].Highlight || l[1].Target != "me" || l[2].Target != "x" || !l[2].Self {
		t.Errorf("%+v", l)
	}
	if len(n.buffers) != 2 {
		t.Errorf("opened a conversation: %d", len(n.buffers))
	}
	n.cfg.PMBlock = true // held back as any private message
	feed("@+channel-context=#c :bot!b@h PRIVMSG me :blocked")
	if len(msgs()) != skip+3 {
		t.Error("got past the PM blocker")
	}
	n.cfg.PMBlock = false
	feed(":me!m@h PART #c", "@+channel-context=#c :bot!b@h NOTICE me :left")
	if got := msgs(); got[len(got)-1].Text == "left" || b.In {
		t.Error("shown in a channel we left")
	}
}

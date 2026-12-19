package core

import (
	"regexp"
	"time"

	"gopkg.in/irc.v4"
)

// Netsplits: the quits of a split and the joins when it's over get the two
// servers' names in their Target, so the client can show each as one line.
// They're known from IRCv3 netsplit/netjoin batches, or without those
// (UnrealIRCd, for one) from the quit message.

// splitQuit is the quit message of a split: the two servers' names, or
// "*.net *.split" where they're hidden.
var splitQuit = regexp.MustCompile(`^[\w*-]+(\.[\w*-]+)+ [\w*-]+(\.[\w*-]+)+$`)

const splitMemory = time.Hour // joins after this are ordinary ones

type splitGone struct {
	servers string
	at      time.Time
}

// splitBatch is the netsplit or netjoin batch a line is in, or nil. Caller holds n.mu.
func (n *NetConn) splitBatch(m *irc.Message) *batchInfo {
	if bi := n.batches[m.Tags["batch"]]; bi != nil && (bi.typ == "netsplit" || bi.typ == "netjoin") {
		return bi
	}
	return nil
}

// splitServers says between which servers the split of a QUIT was ("" = an
// ordinary quit). Caller holds n.mu.
func (n *NetConn) splitServers(m *irc.Message) string {
	if bi := n.splitBatch(m); bi != nil && bi.typ == "netsplit" && bi.servers != "" {
		return bi.servers
	}
	if splitQuit.MatchString(m.Trailing()) {
		return m.Trailing()
	}
	return ""
}

func splitKey(b *bufState, nick string) string { return fold(b.Name) + " " + fold(nick) }

// splitLeft remembers who a split took from b. Caller holds n.mu.
func (n *NetConn) splitLeft(b *bufState, nick, servers string) {
	if n.splitOut == nil {
		n.splitOut = map[string]splitGone{}
	}
	if len(n.splitOut) >= 20000 {
		for k, s := range n.splitOut {
			if time.Since(s.at) > splitMemory {
				delete(n.splitOut, k)
			}
		}
		if len(n.splitOut) >= 20000 {
			clear(n.splitOut)
		}
	}
	n.splitOut[splitKey(b, nick)] = splitGone{servers, time.Now()}
}

// splitBack returns the servers when a JOIN to b is the end of a split, or
// "". Caller holds n.mu.
func (n *NetConn) splitBack(m *irc.Message, b *bufState, nick string) string {
	k := splitKey(b, nick)
	s, ok := n.splitOut[k]
	delete(n.splitOut, k)
	if bi := n.splitBatch(m); bi != nil && bi.typ == "netjoin" && bi.servers != "" {
		return bi.servers
	}
	if ok && time.Since(s.at) < splitMemory {
		return s.servers
	}
	return ""
}

// usersChanged sends b's user list, once at the end for a split's lines.
// Caller holds n.mu.
func (n *NetConn) usersChanged(m *irc.Message, b *bufState) {
	if bi := n.splitBatch(m); bi != nil {
		bi.touched[b]++
		return
	}
	n.sendUsers(b)
}

// forwardSplit passes the start and end of a netsplit/netjoin batch on to
// the attached clients that know batches; adapt tags the lines in it.
// Caller holds n.mu.
func (n *NetConn) forwardSplit(m *irc.Message) {
	ref := m.Param(0)
	if len(ref) < 2 {
		return
	}
	start := ref[0] == '+'
	if start && m.Param(1) != "netsplit" && m.Param(1) != "netjoin" {
		return
	}
	for d := range n.downs {
		if start {
			if !d.hasCap("batch") || len(d.splits) >= 64 {
				continue
			}
			if d.splits == nil {
				d.splits = map[string]bool{}
			}
			d.splits[ref[1:]] = true
		} else if !d.splits[ref[1:]] {
			continue
		} else {
			delete(d.splits, ref[1:])
		}
		out := irc.Message{Prefix: m.Prefix, Command: "BATCH", Params: append([]string{ref[:1] + splitRef + ref[1:]}, m.Params[1:]...)}
		d.sendRaw(out.String())
	}
}

// splitRef keeps the network's batch references apart from LoungeChat's own.
const splitRef = "up"

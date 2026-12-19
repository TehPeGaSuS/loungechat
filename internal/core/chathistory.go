package core

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/store"
)

// IRCv3 draft/chathistory: fill gaps after (re)connecting, discover missed
// private conversations, and fetch older lines when local scrollback ends.

type batchInfo struct {
	typ     string
	target  string
	touched map[*bufState]int // new lines stored per buffer
	multi   *multiIn          // draft/multiline: what came so far
	asked   *labelReq         // labeled-response: what it answers
	servers string            // netsplit, netjoin: "hub.example leaf.example"
}

func (n *NetConn) hasChathistory() bool {
	return n.caps["draft/chathistory"] && n.caps["batch"]
}

func (n *NetConn) historyLimit() int {
	if n.chLimit > 0 {
		return min(n.chLimit, 200)
	}
	return 200
}

func ircTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
}

// requestGap asks for everything after the newest stored line (or the
// latest page for an empty buffer). Once per buffer per connection.
// Caller holds n.mu.
func (n *NetConn) requestGap(b *bufState) {
	if !n.hasChathistory() || b.Kind == "server" || n.gapAsked[b] {
		return
	}
	n.gapAsked[b] = true
	last, err := n.u.m.store.LastChatTime(context.Background(), b.ID)
	if err != nil {
		return
	}
	if last > 0 {
		n.conn.Writef("CHATHISTORY AFTER %s timestamp=%s %d", b.Name, ircTime(last), n.historyLimit())
	} else {
		n.conn.Writef("CHATHISTORY LATEST %s * %d", b.Name, n.historyLimit())
	}
}

// requestTargets lists conversations active since the newest line we have
// on this network, so missed private messages get their own buffers.
func (n *NetConn) requestTargets() {
	if !n.hasChathistory() {
		return
	}
	var since int64
	for _, b := range n.buffers {
		if t, _ := n.u.m.store.LastChatTime(context.Background(), b.ID); t > since {
			since = t
		}
	}
	if since == 0 {
		since = time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	}
	n.conn.Writef("CHATHISTORY TARGETS timestamp=%s timestamp=%s %d", ircTime(since), ircTime(time.Now().Add(time.Minute).UnixMilli()), 50)
}

// RequestOlder asks the server for lines before the oldest stored one.
// Reports whether a request was sent.
func (n *NetConn) RequestOlder(b *bufState) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.connected || !n.hasChathistory() || b.Kind == "server" || n.remoteDone[b] || n.olderPending[fold(b.Name)] {
		return false
	}
	if b.Kind == "channel" && len(b.Users) == 0 {
		return false // not joined: most servers refuse
	}
	oldest, err := n.u.m.store.OldestChatTime(context.Background(), b.ID)
	if err != nil || oldest == 0 {
		return false
	}
	n.olderPending[fold(b.Name)] = true
	n.conn.Writef("CHATHISTORY BEFORE %s timestamp=%s %d", b.Name, ircTime(oldest), n.historyLimit())
	return true
}

// handleBatch processes BATCH +ref/-ref. Caller holds n.mu.
func (n *NetConn) handleBatch(m *irc.Message, ask *labelReq) {
	ref := m.Param(0)
	if strings.HasPrefix(ref, "+") {
		bi := &batchInfo{typ: m.Param(1), touched: map[*bufState]int{}, asked: ask}
		if len(m.Params) > 2 {
			bi.target = m.Params[2]
			bi.servers = strings.Join(m.Params[2:], " ")
		}
		if len(n.batches) >= 64 {
			return // a server opening batches forever
		}
		n.batches[ref[1:]] = bi
		return
	}
	bi := n.batches[strings.TrimPrefix(ref, "-")]
	delete(n.batches, strings.TrimPrefix(ref, "-"))
	if bi != nil && (bi.typ == "netsplit" || bi.typ == "netjoin") {
		for b := range bi.touched {
			n.sendUsers(b)
		}
		return
	}
	if bi == nil || bi.typ != "chathistory" {
		return
	}
	key := fold(bi.target)
	if n.olderPending[key] {
		delete(n.olderPending, key)
		if b := n.buffers[key]; b != nil {
			if bi.touched[b] == 0 {
				n.remoteDone[b] = true // server has nothing older
			}
			n.u.broadcast(Event{Type: "history_more", NetworkID: n.cfg.ID, BufferID: b.ID, More: bi.touched[b] > 0, Buffer: n.bufferInfo(b)})
		}
		return
	}
	for b, added := range bi.touched {
		if added > 0 {
			n.u.broadcast(Event{Type: "buffer_reload", NetworkID: n.cfg.ID, BufferID: b.ID, Buffer: n.bufferInfo(b)})
		}
	}
}

// handleHistoryLine stores one line from a chathistory batch, skipping
// duplicates. Caller holds n.mu.
func (n *NetConn) handleHistoryLine(m *irc.Message, bi *batchInfo) {
	if m.Command != "PRIVMSG" && m.Command != "NOTICE" {
		return // event-playback not requested; ignore anything else
	}
	from := ""
	if m.Prefix != nil {
		from = m.Prefix.Name
	}
	self := fold(from) == fold(n.nick)
	text := m.Trailing()
	typ := "message"
	if m.Command == "NOTICE" {
		typ = "notice"
	}
	if strings.HasPrefix(text, "\x01") {
		cmd, arg, _ := strings.Cut(strings.Trim(text, "\x01"), " ")
		if cmd != "ACTION" {
			return
		}
		typ, text = "action", arg
	}
	target := bi.target
	if target == "" {
		target = m.Param(0)
		if !n.isChannel(target) && !self {
			target = from
		}
	}
	kind := "query"
	if n.isChannel(target) {
		kind = "channel"
	}
	if bi.target != "" && fold(target) != fold(bi.target) {
		return // only the target we asked for
	}
	if kind == "query" && n.buffers[fold(target)] == nil && !n.pmAllowed(target) {
		return // history must not open (and so allow) a blocked conversation
	}
	if r := n.u.m.cfg.Now().Retention; r.Messages.Duration > 0 && msgTime(m) < time.Now().Add(-r.Messages.Duration).UnixMilli() {
		// Already past retention: it would be stored only to be pruned again,
		// and fetched again on the next connect. Keep it only while the
		// buffer has fewer than keep_lines lines (they'd survive pruning).
		if bb := n.buffers[fold(target)]; bb == nil || n.u.m.store.HasLines(context.Background(), bb.ID, max(r.KeepLines, 0)) {
			return
		}
	}
	b := n.getBuffer(target, kind)
	msg := &store.Message{BufferID: b.ID, Time: msgTime(m), Type: typ, Nick: from, Text: text, Self: self, MsgID: m.Tags["msgid"], ReplyTo: replyTag(m.Tags),
		Highlight: !self && !b.Muted && (kind == "query" || n.isHighlight(from, text))}
	if !self && m.Prefix != nil {
		if ig := n.ignoredBy(from, m.Prefix.User+"@"+m.Prefix.Host, target); ig != "" {
			msg.Ignored, msg.Highlight = ig, false
		}
	}
	ctx := context.Background()
	if dup, err := n.u.m.store.HasMessage(ctx, msg); err != nil || dup {
		return
	}
	if err := n.u.m.store.AddMessage(ctx, msg); err != nil {
		log.Printf("store history: %v", err)
		return
	}
	n.textLogLine(b, msg)
	bi.touched[b]++
}

// handleTargets handles "CHATHISTORY TARGETS <target> <time>" replies.
// Caller holds n.mu.
func (n *NetConn) handleTargets(m *irc.Message) {
	target := m.Param(1)
	if target == "" || n.isChannel(target) {
		return // channels are handled on join
	}
	if !n.pmAllowed(target) {
		return // the PM blocker holds these back; don't open conversations for them
	}
	b := n.getBuffer(target, "query")
	n.requestGap(b)
}

func parseChathistoryISupport(v string) int {
	i, _ := strconv.Atoi(v)
	return i
}

package core

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/store"
)

// Listener history: draft/chathistory served from LoungeChat's database,
// draft/read-marker (MARKREAD) shared with the web UI, and a replay of
// unread lines on attach for clients without chathistory (irssi & co).

const downHistoryMax = 100

func fmtTS(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z") }

// parseRef turns "timestamp=…" / "msgid=…" / "*" into a time (ms).
// ok=false: malformed or unknown msgid.
func (d *Down) parseRef(b *bufState, ref string) (int64, bool) {
	switch {
	case ref == "*":
		return 0, true
	case strings.HasPrefix(ref, "timestamp="):
		t, err := time.Parse(time.RFC3339Nano, ref[len("timestamp="):])
		if err != nil {
			return 0, false
		}
		return t.UnixMilli(), true
	case strings.HasPrefix(ref, "msgid=") && b != nil:
		t, err := d.m.store.MessageTimeByRef(context.Background(), b.ID, ref[len("msgid="):])
		return t, err == nil
	}
	return 0, false
}

// histLines renders a stored message as IRC for this client: one line, or
// more for a multiline one.
func (d *Down) histLines(n *NetConn, b *bufState, m store.Message, batch string) []string {
	nick := n.nick
	if !m.Self {
		nick = m.Nick
	}
	if nick == "" {
		return nil
	}
	target := b.Name
	if b.Kind == "query" && !m.Self {
		target = n.nick
	}
	cmd := "PRIVMSG"
	if m.Type == "notice" {
		cmd = "NOTICE"
	}
	prefix := nick
	if uh := n.hosts[fold(nick)]; uh != "" {
		prefix += "!" + uh
	}
	tags := irc.Tags{}
	if d.hasCap("server-time") || batch != "" {
		tags["time"] = fmtTS(m.Time)
	}
	if d.hasCap("message-tags") {
		id := m.MsgID
		if id == "" {
			id = "lc-" + strconv.FormatInt(m.ID, 10)
		}
		tags["msgid"] = id
	}
	if batch != "" {
		tags["batch"] = batch
	}
	texts := []string{m.Text}
	if strings.Contains(m.Text, "\n") || len(m.Text) > 450 {
		texts = plainLines(m.Text)
	}
	var out []string
	for i, text := range texts {
		if m.Type == "action" {
			text = "\x01ACTION " + text + "\x01"
		}
		msg := &irc.Message{Tags: partTags(tags, i == 0), Prefix: irc.ParsePrefix(prefix), Command: cmd, Params: []string{target, text}}
		out = append(out, msg.String())
	}
	return out
}

func (d *Down) fail(cmd, code, ctx, text string) {
	d.send(":%s FAIL %s %s %s :%s", d.servName(), cmd, code, ctx, text)
}

func (d *Down) chathistory(m *irc.Message) {
	n := d.n
	sub := strings.ToUpper(m.Param(0))
	lim := func(s string) int {
		v, err := strconv.Atoi(s)
		if err != nil || v <= 0 || v > downHistoryMax {
			return downHistoryMax
		}
		return v
	}
	ctx := context.Background()
	if sub == "TARGETS" {
		a, ok1 := d.parseRef(nil, m.Param(1))
		z, ok2 := d.parseRef(nil, m.Param(2))
		if !ok1 || !ok2 {
			d.fail("CHATHISTORY", "INVALID_PARAMS", "TARGETS", "Bad timestamp")
			return
		}
		if a > z {
			a, z = z, a
		}
		type tgt struct {
			name string
			t    int64
		}
		var list []tgt
		n.mu.Lock()
		bufs := make([]*bufState, 0, len(n.buffers))
		for _, b := range n.buffers {
			if b.Kind == "channel" || b.Kind == "query" {
				bufs = append(bufs, b)
			}
		}
		n.mu.Unlock()
		for _, b := range bufs {
			if t, _ := d.m.store.LastChatTime(ctx, b.ID); t > a && t < z {
				list = append(list, tgt{b.Name, t})
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].t < list[j].t })
		if l := lim(m.Param(3)); len(list) > l {
			list = list[:l]
		}
		ref := strconv.FormatInt(time.Now().UnixNano(), 36)
		d.send(":%s BATCH +%s draft/chathistory-targets", d.servName(), ref)
		for _, t := range list {
			d.send("@batch=%s :%s CHATHISTORY TARGETS %s timestamp=%s", ref, d.servName(), t.name, fmtTS(t.t))
		}
		d.send(":%s BATCH -%s", d.servName(), ref)
		return
	}
	target := m.Param(1)
	n.mu.Lock()
	b := n.buffers[fold(target)]
	n.mu.Unlock()
	var msgs []store.Message
	var err error
	if b != nil {
		r1, ok := d.parseRef(b, m.Param(2))
		if !ok {
			d.fail("CHATHISTORY", "INVALID_MSGREFTYPE", sub, "Unknown message reference")
			return
		}
		switch sub {
		case "LATEST":
			msgs, err = d.m.store.ChatRange(ctx, b.ID, r1, 0, lim(m.Param(3)), true)
		case "BEFORE":
			if r1 == 0 {
				r1 = 1 << 62
			}
			msgs, err = d.m.store.ChatRange(ctx, b.ID, 0, r1, lim(m.Param(3)), true)
		case "AFTER":
			msgs, err = d.m.store.ChatRange(ctx, b.ID, r1, 0, lim(m.Param(3)), false)
		case "AROUND":
			l := lim(m.Param(3))
			before, _ := d.m.store.ChatRange(ctx, b.ID, 0, r1, l/2, true)
			after, _ := d.m.store.ChatRange(ctx, b.ID, r1-1, 0, l-len(before), false)
			msgs = append(before, after...)
		case "BETWEEN":
			r2, ok := d.parseRef(b, m.Param(3))
			if !ok {
				d.fail("CHATHISTORY", "INVALID_MSGREFTYPE", sub, "Unknown message reference")
				return
			}
			if r1 <= r2 {
				msgs, err = d.m.store.ChatRange(ctx, b.ID, r1, r2, lim(m.Param(4)), false)
			} else {
				msgs, err = d.m.store.ChatRange(ctx, b.ID, r2, r1, lim(m.Param(4)), true)
			}
		default:
			d.fail("CHATHISTORY", "INVALID_PARAMS", sub, "Unknown subcommand")
			return
		}
	}
	if err != nil {
		d.fail("CHATHISTORY", "MESSAGE_ERROR", sub, "Couldn't read history")
		return
	}
	ref := strconv.FormatInt(time.Now().UnixNano(), 36)
	d.send(":%s BATCH +%s chathistory %s", d.servName(), ref, target)
	n.mu.Lock()
	for _, msg := range msgs {
		for _, l := range d.histLines(n, b, msg, ref) {
			d.sendRaw(l)
		}
	}
	n.mu.Unlock()
	d.send(":%s BATCH -%s", d.servName(), ref)
}

// ---------- read markers ----------

func (d *Down) markread(m *irc.Message) {
	n := d.n
	target := m.Param(0)
	n.mu.Lock()
	b := n.buffers[fold(target)]
	n.mu.Unlock()
	if b == nil {
		d.fail("MARKREAD", "INVALID_PARAMS", target, "No such buffer")
		return
	}
	if ts := m.Param(1); ts != "" {
		t, ok := d.parseRef(b, ts)
		if !ok || t == 0 {
			d.fail("MARKREAD", "INVALID_PARAMS", target, "Bad timestamp")
			return
		}
		if id := d.m.store.MessageAtOrBefore(context.Background(), b.ID, t); id > 0 {
			d.u.MarkRead(b.ID, id) // notifies every client, this one included
			return
		}
	}
	n.mu.Lock()
	l := d.markLine(n, b)
	n.mu.Unlock()
	d.sendRaw(l)
}

// markLine renders MARKREAD for a buffer. Caller holds n.mu.
func (d *Down) markLine(n *NetConn, b *bufState) string {
	ts := "*"
	if b.LastRead > 0 {
		if t := d.m.store.MessageTime(context.Background(), b.LastRead); t > 0 {
			ts = "timestamp=" + fmtTS(t)
		}
	}
	srv := n.servName
	if srv == "" {
		srv = listenerName
	}
	return ":" + srv + " MARKREAD " + b.Name + " " + ts
}

// notifyRead tells attached clients that a buffer's read marker moved.
func (n *NetConn) notifyRead(b *bufState) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for d := range n.downs {
		if d.hasCap("draft/read-marker") {
			d.sendRaw(d.markLine(n, b))
		}
	}
}

// replayUnread sends a buffer's unread lines to a client without
// chathistory (at most downHistoryMax). Caller holds n.mu.
func (d *Down) replayUnread(n *NetConn, b *bufState) {
	var since int64
	if b.LastRead > 0 {
		since = d.m.store.MessageTime(context.Background(), b.LastRead)
	}
	msgs, err := d.m.store.ChatRange(context.Background(), b.ID, since, 0, downHistoryMax, true)
	if err != nil || since == 0 && b.LastRead == 0 && len(msgs) > 20 {
		// never read anywhere: a short tail is enough
		if len(msgs) > 20 {
			msgs = msgs[len(msgs)-20:]
		}
	}
	for _, msg := range msgs {
		for _, l := range d.histLines(n, b, msg, "") {
			d.sendRaw(l)
		}
	}
}

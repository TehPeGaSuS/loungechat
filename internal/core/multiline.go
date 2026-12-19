package core

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/irc.v4"
)

// IRCv3 draft/multiline: a message of several lines (or one too long for a
// single IRC line) travels as a batch. Incoming ones are put together before
// anything else sees them, so they're one message everywhere, with "\n" in
// its text. Attached IRC clients get the separate lines.

const (
	multiMaxLines = 1000 // kept of one incoming message, whatever the server allows
	multiMaxBytes = 128 << 10
)

// multiIn is an incoming multiline batch.
type multiIn struct {
	open  *irc.Message // its BATCH line: the tags are there
	lines []*irc.Message
	bytes int
}

// multiMsg is the message being handled: its text and the lines it came as.
type multiMsg struct {
	text  string
	parts []*irc.Message
}

// multiSent is a batch we sent that the server hasn't echoed yet.
type multiSent struct {
	target string
	lines  int
	at     time.Time
	ref    string
	label  string // "" = the server has no labeled-response
}

// multiline collects multiline batches. done = m was part of one; whole is
// the complete message once it ended. Caller holds n.mu.
func (n *NetConn) multiline(m *irc.Message) (whole *irc.Message, done bool) {
	if m.Command == "BATCH" {
		ref := m.Param(0)
		if strings.HasPrefix(ref, "+") {
			if m.Param(1) != "draft/multiline" {
				return nil, false
			}
			if len(n.batches) < 64 {
				n.batches[ref[1:]] = &batchInfo{typ: "draft/multiline", target: m.Param(2), multi: &multiIn{open: m}}
			}
			return nil, true
		}
		ref = strings.TrimPrefix(ref, "-")
		bi := n.batches[ref]
		if bi == nil || bi.multi == nil {
			return nil, false
		}
		delete(n.batches, ref)
		return n.joinMulti(bi.multi), true
	}
	bi := n.batches[m.Tags["batch"]]
	if bi == nil || bi.multi == nil {
		return nil, false
	}
	in := bi.multi
	if m.Command != "PRIVMSG" && m.Command != "NOTICE" || len(m.Params) < 2 || len(in.lines) >= multiMaxLines || in.bytes+len(m.Trailing()) > multiMaxBytes {
		return nil, true
	}
	if len(in.lines) > 0 && (in.lines[0].Command != m.Command || fold(in.lines[0].Param(0)) != fold(m.Param(0))) {
		return nil, true
	}
	in.lines = append(in.lines, m)
	in.bytes += len(m.Trailing()) + 1
	return nil, true
}

// joinMulti makes one message of a batch (nil = nothing in it) and keeps the
// lines in n.multiNow.
func (n *NetConn) joinMulti(in *multiIn) *irc.Message {
	if len(in.lines) == 0 {
		return nil
	}
	first := in.lines[0]
	tags := irc.Tags{}
	for k, v := range first.Tags {
		if k != "batch" && k != "draft/multiline-concat" {
			tags[k] = v
		}
	}
	for k, v := range in.open.Tags { // with "batch" if it's inside another one (chathistory)
		tags[k] = v
	}
	prefix := first.Prefix
	if prefix == nil || prefix.Name == "" {
		prefix = in.open.Prefix
	}
	now := &multiMsg{}
	var text strings.Builder
	for i, l := range in.lines {
		if _, concat := l.Tags["draft/multiline-concat"]; i > 0 && !concat {
			text.WriteByte('\n')
		}
		text.WriteString(l.Trailing())
		if l.Trailing() == "" { // not for clients without multiline
			continue
		}
		now.parts = append(now.parts, &irc.Message{Tags: partTags(tags, len(now.parts) == 0), Prefix: prefix, Command: first.Command, Params: []string{first.Param(0), l.Trailing()}})
	}
	if len(now.parts) == 0 {
		return nil
	}
	now.text = text.String()
	n.multiNow = now
	return &irc.Message{Tags: tags, Prefix: prefix, Command: first.Command, Params: []string{first.Param(0), now.text}}
}

// partTags: only the first line of a message has its ID and what it answers.
func partTags(tags irc.Tags, first bool) irc.Tags {
	out := irc.Tags{}
	for k, v := range tags {
		if first || k != "msgid" && k != "label" && !strings.HasPrefix(k, "+") {
			out[k] = v
		}
	}
	return out
}

// singleLines is a message as plain IRC lines, for those that don't know
// multiline: as they came, unless a plugin changed the text since.
func (n *NetConn) singleLines(m *irc.Message) []*irc.Message {
	if m.Command != "PRIVMSG" && m.Command != "NOTICE" || n.multiNow == nil && !strings.Contains(m.Trailing(), "\n") {
		return []*irc.Message{m}
	}
	if n.multiNow != nil && m.Trailing() == n.multiNow.text {
		return n.multiNow.parts
	}
	var out []*irc.Message
	for _, l := range plainLines(m.Trailing()) {
		c := m.Copy()
		c.Tags = partTags(m.Tags, len(out) == 0)
		c.Params[len(c.Params)-1] = l
		out = append(out, c)
	}
	return out
}

// plainLines cuts text into lines that fit in an IRC message, without the
// blank ones.
func plainLines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l != "" {
			out = append(out, splitText(l, 350)...)
		}
	}
	return out
}

// ---------- sending ----------

type multiLine struct {
	text   string
	concat bool // continues the line before
}

// multiLimits is what the server takes in one message; lines 0 =
// it doesn't do multiline. Caller holds n.mu.
func (n *NetConn) multiLimits() (lines, bytes int) {
	if !n.caps["draft/multiline"] || !n.caps["batch"] || !n.caps["message-tags"] {
		return 0, 0
	}
	lines = 100 // not announced
	for _, c := range n.serverCaps {
		val, ok := strings.CutPrefix(c, "draft/multiline=")
		if !ok {
			continue
		}
		for _, kv := range strings.Split(val, ",") {
			k, v, _ := strings.Cut(kv, "=")
			x, err := strconv.Atoi(v)
			if err != nil || x < 1 {
				continue
			}
			switch k {
			case "max-lines":
				lines = x
			case "max-bytes":
				bytes = x
			}
		}
	}
	if bytes < 1 || lines < 2 {
		return 0, 0
	}
	return min(lines, 500), min(bytes, 40000)
}

// splitKeep cuts a line into pieces of at most limit bytes, after a space
// when possible. Unlike splitText it keeps the space, so the pieces put
// together are the same line again.
func splitKeep(text string, limit int) []string {
	var out []string
	for len(text) > limit {
		cut := limit
		for cut > 0 && (text[cut]&0xC0) == 0x80 {
			cut--
		}
		if cut == 0 { // not UTF-8
			cut = limit
		}
		if sp := strings.LastIndexByte(text[:cut], ' ') + 1; sp > limit/2 {
			cut = sp
		}
		out = append(out, text[:cut])
		text = text[cut:]
	}
	return append(out, text)
}

// multiChunks splits text into messages within the server's limits, between
// lines when possible, and without blank lines at their ends.
func multiChunks(text string, limit, maxLines, maxBytes int) [][]multiLine {
	var out [][]multiLine
	var cur []multiLine
	size := 0
	flush := func() {
		for len(cur) > 0 && cur[0].text == "" {
			cur = cur[1:]
		}
		for len(cur) > 0 && cur[len(cur)-1].text == "" {
			cur = cur[:len(cur)-1]
		}
		if len(cur) > 0 {
			out = append(out, cur)
		}
		cur, size = nil, 0
	}
	limit = min(limit, maxBytes)
	for _, line := range strings.Split(text, "\n") {
		parts := splitKeep(line, limit)
		if len(cur)+len(parts) > maxLines || size+len(line)+1 > maxBytes {
			flush()
		}
		for i, p := range parts {
			if len(cur) >= maxLines || size+len(p)+1 > maxBytes {
				flush()
			}
			cur = append(cur, multiLine{p, i > 0 && len(cur) > 0})
			size += len(p) + 1
		}
	}
	flush()
	return out
}

// sendMulti sends text as multiline messages within these limits. shown is
// called with the text of each one (to show it when the server doesn't echo).
func (n *NetConn) sendMulti(from *bufState, target, verb, text string, tags []string, limit, maxLines, maxBytes int, shown func(string)) error {
	safe := strings.NewReplacer("\r", "", "\n", " ", "\x00", "")
	target = safe.Replace(target)
	for _, chunk := range multiChunks(text, limit, maxLines, maxBytes) {
		tag := n.labelTags(from, verb, tags)
		var whole strings.Builder
		for i, l := range chunk {
			if i > 0 && !l.concat {
				whole.WriteByte('\n')
			}
			whole.WriteString(l.text)
		}
		var lines []string
		if len(chunk) == 1 {
			lines = []string{tag + verb + " " + target + " :" + safe.Replace(chunk[0].text)}
		} else {
			n.mu.Lock()
			n.multiSeq++
			ref := "lc" + strconv.Itoa(n.multiSeq)
			echo := n.caps["echo-message"]
			if echo {
				if len(n.multiOut) >= 50 {
					n.multiOut = n.multiOut[1:]
				}
				n.multiOut = append(n.multiOut, multiSent{target, len(chunk), time.Now(), ref, labelOf(tag)})
			}
			n.mu.Unlock()
			lines = append(lines, tag+"BATCH +"+ref+" draft/multiline "+target)
			for _, l := range chunk {
				c := ""
				if l.concat {
					c = ";draft/multiline-concat"
				}
				lines = append(lines, "@batch="+ref+c+" "+verb+" "+target+" :"+safe.Replace(l.text))
			}
			lines = append(lines, "BATCH -"+ref)
			if echo { // see multiLost
				lines = append(lines, "PING :"+multiPing+ref)
			}
		}
		if err := n.queue(strings.Join(lines, "\n")); err != nil {
			return err
		}
		shown(whole.String())
	}
	return nil
}

// multiEchoed: one of our multiline messages to target arrived. Caller holds n.mu.
func (n *NetConn) multiEchoed(target string) {
	for i, s := range n.multiOut {
		if fold(s.target) == fold(target) {
			n.multiOut = append(n.multiOut[:i:i], n.multiOut[i+1:]...)
			return
		}
	}
}

// multiRefused: an error numeric came. It's about the message with its label,
// or without labels, one to the same target. Caller holds n.mu.
func (n *NetConn) multiRefused(m *irc.Message) {
	for i, s := range n.multiOut {
		if s.label != "" && s.label == m.Tags["label"] || s.label == "" && fold(s.target) == fold(m.Param(1)) {
			n.multiOut = append(n.multiOut[:i:i], n.multiOut[i+1:]...)
			return
		}
	}
}

// labelOf finds the label in what labelTags returned.
func labelOf(tags string) string {
	_, l, _ := strings.Cut(tags, "label=")
	if i := strings.IndexAny(l, "; "); i >= 0 {
		l = l[:i]
	}
	return l
}

// multiPing starts the PING sent after each multiline message.
const multiPing = "lcml-"

// multiLost handles the answer to that PING. Servers handle our lines in
// order, so a message that was neither echoed nor refused by then is lost:
// UnrealIRCd says nothing when the channel's modes or bans refuse it.
// Caller holds n.mu.
func (n *NetConn) multiLost(token string) {
	ref, ok := strings.CutPrefix(token, multiPing)
	if !ok {
		return
	}
	for i, s := range n.multiOut {
		if s.ref == ref {
			n.multiOut = append(n.multiOut[:i:i], n.multiOut[i+1:]...)
			b := n.buffers[fold(strings.TrimLeft(s.target, n.prefixSym))]
			if b == nil {
				b = n.buffers["*"]
			}
			n.addMsg(b, msgL("error", "Your message to {target} wasn't delivered: the server refused it without giving a reason.", "target", s.target))
			return
		}
	}
}

// multiFailed handles FAIL BATCH MULTILINE_*: the server took nothing of the
// message. Returns where it was typed, if known. Not sent again in smaller
// pieces: fewer lines than announced are allowed only where a channel has
// flood protection (UnrealIRCd +f), which the pieces would then trip.
// Caller holds n.mu.
func (n *NetConn) multiFailed(m *irc.Message) *bufState {
	for len(n.multiOut) > 0 && time.Since(n.multiOut[0].at) > 5*time.Minute {
		n.multiOut = n.multiOut[1:]
	}
	limit := 0
	if m.Param(1) == "MULTILINE_MAX_LINES" {
		limit, _ = strconv.Atoi(m.Param(2))
	}
	for i, s := range n.multiOut {
		if s.lines > limit {
			n.multiOut = append(n.multiOut[:i:i], n.multiOut[i+1:]...)
			return n.buffers[fold(strings.TrimLeft(s.target, n.prefixSym))]
		}
	}
	return nil
}

// queue hands lines (separated by "\n") to the send loop, to go out together.
func (n *NetConn) queue(lines string) error {
	n.mu.Lock()
	q := n.outq
	n.mu.Unlock()
	if q == nil {
		return fmt.Errorf("not connected")
	}
	select {
	case q <- lines:
		return nil
	default:
		return fmt.Errorf("send queue full, slow down")
	}
}

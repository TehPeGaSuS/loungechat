package core

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/store"
)

var afterComma = regexp.MustCompile(`,\s+`)

// Input handles a line typed into a buffer: plain text or a /command.
// Input runs a line typed in a buffer. replyTo is the msgid it answers
// (IRCv3 +draft/reply), "" for none.
func (u *UserState) Input(bufferID int64, text, replyTo string) error {
	n, b := u.findBuffer(bufferID)
	if b == nil {
		return fmt.Errorf("no such buffer")
	}
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return nil
	}
	if strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "//") {
		cmd, args, _ := strings.Cut(text[1:], " ")
		return n.command(b, strings.ToLower(cmd), strings.TrimSpace(args))
	}
	if strings.HasPrefix(text, "//") {
		text = text[1:]
	}
	if b.Kind == "server" {
		return fmt.Errorf("can't send messages to the server buffer; use /quote for raw commands")
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line, drop := u.filterOut(n, b.Name, line); !drop {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return n.sayReply(b, b.Name, "PRIVMSG", "message", strings.Join(lines, "\n"), replyTo)
}

// maxPayload leaves room for ":nick!user@host PRIVMSG target :" within 512 bytes.
func (n *NetConn) maxPayload(target string) int {
	return max(512-2-len(target)-len("PRIVMSG  :")-len(n.nick)-1-10-1-63-1, 100)
}

// splitText cuts text into pieces of at most limit bytes, on spaces when possible
// and never inside a UTF-8 sequence.
func splitText(text string, limit int) []string {
	var out []string
	for len(text) > limit {
		cut := limit
		for cut > 0 && (text[cut]&0xC0) == 0x80 {
			cut--
		}
		if sp := strings.LastIndexByte(text[:cut], ' '); sp > limit/2 {
			cut = sp
		}
		out = append(out, text[:cut])
		text = strings.TrimLeft(text[cut:], " ")
	}
	return append(out, text)
}

// say sends PRIVMSG/NOTICE (type "action" wraps CTCP ACTION) and records it
// locally unless the server echoes it back. from is the tab it was typed in.
func (n *NetConn) say(from *bufState, target, verb, typ, text string) error {
	return n.sayReply(from, target, verb, typ, text, "")
}

// replyTag is the msgid a message answers (+draft/reply or +reply), or "".
func replyTag(tags irc.Tags) string {
	if v := tags["+draft/reply"]; v != "" {
		return v
	}
	return tags["+reply"]
}

func (n *NetConn) sayReply(from *bufState, target, verb, typ, text, replyTo string) error {
	limit := n.maxPayload(target)
	var tags []string
	n.mu.Lock()
	if replyTo != "" && n.caps["message-tags"] && !strings.ContainsAny(replyTo, " ;\\\r\n") {
		tags = append(tags, "+draft/reply="+replyTo)
	} else {
		replyTo = ""
	}
	if c := n.buffers[fold(strings.TrimLeft(target, n.prefixSym))]; c != nil {
		from = c // errors are shown where it was meant to go
	}
	maxLines, maxBytes := n.multiLimits()
	n.mu.Unlock()
	text = strings.ReplaceAll(text, "\r", "")
	if typ == "action" {
		limit -= 9
		text = strings.ReplaceAll(text, "\n", " ")
	} else if maxLines > 0 && (len(text) > limit || strings.Contains(text, "\n")) && !strings.Contains("\n"+text, "\n\x01") {
		return n.sendMulti(from, target, verb, text, tags, limit, maxLines, maxBytes, func(s string) { n.showSent(target, typ, s, replyTo) })
	}
	var parts []string
	for _, line := range strings.Split(text, "\n") {
		if line != "" {
			parts = append(parts, splitText(line, limit)...)
		}
	}
	for _, part := range parts {
		payload := part
		if typ == "action" {
			payload = "\x01ACTION " + part + "\x01"
		}
		if err := n.send(n.labelTags(from, verb, tags) + verb + " " + target + " :" + payload); err != nil {
			return err
		}
		n.showSent(target, typ, part, replyTo)
	}
	return nil
}

// showSent records what we said to target, unless the server echoes it back.
func (n *NetConn) showSent(target, typ, text, replyTo string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.caps["echo-message"] {
		return
	}
	kind, name, tgt := "query", target, ""
	if ch := strings.TrimLeft(target, n.prefixSym); ch != target && n.isChannel(ch) {
		kind, name, tgt = "channel", ch, target // @#chan (STATUSMSG): its channel, marked
	} else if n.isChannel(target) {
		kind = "channel"
	}
	var b *bufState
	if kind == "query" && strings.ContainsAny(target, ".*") { // e.g. a server mask; show in server buffer
		b = n.buffers["*"]
	} else {
		b = n.getBuffer(name, kind)
	}
	n.addMsg(b, &store.Message{Type: typ, Nick: n.nick, Text: text, Self: true, ReplyTo: replyTo, Target: tgt})
}

func (n *NetConn) command(b *bufState, cmd, args string) error {
	first, rest, _ := strings.Cut(args, " ")
	needArgs := func(usage string) error {
		if args == "" {
			return fmt.Errorf("usage: /%s %s", cmd, usage)
		}
		return nil
	}
	switch cmd {
	case "me":
		if b.Kind == "server" {
			return fmt.Errorf("/me needs a channel or query")
		}
		return n.say(b, b.Name, "PRIVMSG", "action", args)
	case "ignore":
		return n.ignoreCmd(true, args)
	case "unignore":
		return n.ignoreCmd(false, args)
	case "allow":
		return n.allowCmd(true, args)
	case "unallow":
		return n.allowCmd(false, args)
	case "msg", "query", "q":
		if err := needArgs("<nick|#channel> [message]"); err != nil {
			return err
		}
		if cmd != "msg" && !n.isChannel(first) {
			n.mu.Lock()
			n.getBuffer(first, "query")
			n.mu.Unlock()
		}
		if rest == "" {
			return nil
		}
		return n.say(b, first, "PRIVMSG", "message", rest)
	case "notice":
		if err := needArgs("<target> <message>"); err != nil {
			return err
		}
		return n.say(b, first, "NOTICE", "notice", rest)
	case "join", "j":
		if args == "" && b.Kind == "channel" {
			first, rest = b.Name, b.ChanKey
			args = first
		}
		if err := needArgs("<#channel> [key]"); err != nil {
			return err
		}
		first, rest, _ = strings.Cut(afterComma.ReplaceAllString(first+" "+rest, ","), " ") // "#a, #b" too
		var chans []string
		for _, c := range strings.Split(first, ",") {
			if c == "" {
				continue
			}
			if !n.isChannel(c) {
				c = "#" + c
			}
			chans = append(chans, c)
		}
		if len(chans) == 0 {
			return fmt.Errorf("usage: /%s <#channel> [key]", cmd)
		}
		first = strings.Join(chans, ",")
		rest = strings.TrimSpace(rest)
		if rest != "" { // remember the keys for rejoin
			n.mu.Lock()
			for i, key := range strings.Split(rest, ",") {
				if i >= len(chans) || key == "" {
					continue
				}
				ch := n.getBuffer(chans[i], "channel")
				ch.ChanKey = key
				n.u.m.store.SetBufferJoined(bgCtx, ch.ID, ch.Joined, key)
			}
			n.mu.Unlock()
			return n.ask(b, "JOIN "+first+" "+rest)
		}
		return n.ask(b, "JOIN "+first)
	case "part", "leave":
		target, msg := b.Name, args
		if n.isChannel(first) {
			target, msg = first, rest
		}
		if !n.isChannel(target) {
			return fmt.Errorf("not a channel")
		}
		return n.ask(b, n.u.partCmd(target, msg))
	case "close":
		return n.u.CloseBuffer(b.ID)
	case "topic":
		name := b.Name
		if n.isChannel(first) { // /topic #chan [text], as in WeeChat
			name, args = first, rest
		} else if b.Kind != "channel" {
			return fmt.Errorf("/topic needs a channel")
		}
		if args == "" {
			n.mu.Lock()
			n.topicAsk(name, b)
			n.mu.Unlock()
			return n.ask(b, "TOPIC "+name)
		}
		if args == "-clear" { // WeeChat's /topic -clear
			args = ""
		}
		return n.ask(b, "TOPIC "+name+" :"+args)
	case "nick":
		if err := needArgs("<newnick>"); err != nil {
			return err
		}
		n.mu.Lock()
		n.keepOff = true // the user picks their nick now; keepnick stands down
		n.wantNick = first
		n.mu.Unlock()
		return n.ask(b, "NICK "+first)
	case "kick":
		if err := needArgs("<nick> [reason]"); err != nil {
			return err
		}
		if b.Kind != "channel" {
			return fmt.Errorf("/kick needs a channel")
		}
		return n.ask(b, "KICK "+b.Name+" "+first+" :"+rest)
	case "ban", "unban", "kickban", "kb":
		ch := b.Name
		if n.isChannel(first) { // /ban #chan nick
			ch = first
			first, rest, _ = strings.Cut(rest, " ")
		} else if b.Kind != "channel" {
			return fmt.Errorf("/%s needs a channel", cmd)
		}
		if first == "" {
			if cmd == "ban" { // the ban list window, like /banlist
				n.askBans(ch, b.ID)
				return n.ask(b, "MODE "+ch+" +b")
			}
			return fmt.Errorf("usage: /%s [#channel] <nick|mask>", cmd)
		}
		mask := first
		if !strings.ContainsAny(first, "!@*?:~$") { // a nick: *!*@host when known
			mask = n.suggestMask(first)
		}
		switch cmd {
		case "unban":
			return n.ask(b, "MODE "+ch+" -b "+mask)
		case "ban":
			return n.ask(b, "MODE "+ch+" +b "+mask)
		}
		if err := n.ask(b, "MODE "+ch+" +b "+mask); err != nil {
			return err
		}
		return n.ask(b, "KICK "+ch+" "+first+" :"+rest)
	case "cycle":
		ch, msg := b.Name, args
		if n.isChannel(first) {
			ch, msg = first, rest
		} else if b.Kind != "channel" {
			return fmt.Errorf("/cycle needs a channel")
		}
		key := ""
		n.mu.Lock()
		if c := n.buffers[fold(ch)]; c != nil && c.ChanKey != "" {
			key = " " + c.ChanKey
		}
		n.mu.Unlock()
		if err := n.ask(b, n.u.partCmd(ch, msg)); err != nil {
			return err
		}
		return n.ask(b, "JOIN "+ch+key)
	case "names":
		ch := b.Name
		if n.isChannel(first) {
			ch = first
		} else if b.Kind != "channel" {
			return fmt.Errorf("usage: /names <#channel>")
		}
		n.mu.Lock()
		to := b
		if c := n.buffers[fold(ch)]; c == nil || !c.Joined { // not in it: the server tab
			to = n.buffers["*"]
		}
		n.namesTo[fold(ch)] = to
		delete(n.namesList, fold(ch))
		n.mu.Unlock()
		return n.ask(b, "NAMES "+ch)
	case "mode":
		if args == "" || (!n.isChannel(first) && first != n.nick && b.Kind == "channel") {
			args = strings.TrimSpace(b.Name + " " + args)
		}
		n.modeAsk(args, b)
		return n.ask(b, "MODE "+args)
	case "cap": // WeeChat-style: /cap = enabled list; /cap ls|list|req <caps>|ack|end
		f := strings.Fields(args)
		if len(f) == 0 { // like WeeChat: what we know, no server round trip
			n.mu.Lock()
			offered := strings.Join(n.serverCaps, " ")
			var on []string
			for c := range n.caps {
				on = append(on, c)
			}
			n.mu.Unlock()
			sort.Strings(on)
			n.statusL("Client capabilities the server supports: {caps}", "caps", offered)
			n.statusL("Client capabilities currently enabled: {caps}", "caps", strings.Join(on, " "))
			return nil
		}
		sub := strings.ToUpper(f[0])
		switch sub {
		case "LS":
			return n.ask(b, "CAP LS 302")
		case "LIST", "END":
			return n.ask(b, "CAP "+sub)
		case "REQ", "ACK":
			if len(f) < 2 {
				return fmt.Errorf("usage: /cap %s <capability…>", strings.ToLower(sub))
			}
			return n.ask(b, "CAP "+sub+" :"+strings.Join(f[1:], " "))
		}
		return fmt.Errorf("usage: /cap [ls|list|req <capability…>|end]")
	case "umode": // your own user modes: /mode <your nick> …
		n.mu.Lock()
		me := n.nick
		n.mu.Unlock()
		return n.ask(b, strings.TrimSpace("MODE "+me+" "+args))
	case "op", "deop", "voice", "devoice":
		if err := needArgs("<nick> [nick…]"); err != nil {
			return err
		}
		if b.Kind != "channel" {
			return fmt.Errorf("/%s needs a channel", cmd)
		}
		nicks := strings.Fields(args)
		sign, letter := "+", "o"
		if strings.HasPrefix(cmd, "de") {
			sign = "-"
		}
		if strings.HasSuffix(cmd, "voice") {
			letter = "v"
		}
		return n.ask(b, "MODE "+b.Name+" "+sign+strings.Repeat(letter, len(nicks))+" "+strings.Join(nicks, " "))
	case "banlist":
		if b.Kind != "channel" {
			return fmt.Errorf("/banlist needs a channel")
		}
		n.askBans(b.Name, b.ID)
		return n.ask(b, "MODE "+b.Name+" +b")
	case "list":
		return n.ask(b, strings.TrimSpace("LIST "+args))
	case "invite":
		if err := needArgs("<nick> [#channel]"); err != nil {
			return err
		}
		ch := rest
		if ch == "" {
			ch = b.Name
		}
		if !n.isChannel(ch) {
			return fmt.Errorf("/invite needs a channel")
		}
		return n.ask(b, "INVITE "+first+" "+ch)
	case "whois", "wi", "wii":
		if first == "" && b.Kind == "query" {
			first = b.Name // in a query: the other person
		}
		if first == "" {
			return fmt.Errorf("usage: /%s <nick>", cmd)
		}
		if !strings.Contains(first, ",") {
			n.mu.Lock()
			if n.whoisTo == nil || len(n.whoisTo) >= 64 {
				n.whoisTo = map[string]whoisReq{}
			}
			req := whoisReq{buf: b.ID, at: time.Now()}
			switch n.u.highlightRules().whois {
			case "query":
				req.buf = n.getBuffer(first, "query").ID
			case "server": // popup + the lines in the server buffer
				req.buf, req.info = 0, &WhoisInfo{Nick: first}
			default: // popup only, like IRCCloud
				req.buf, req.info, req.only = 0, &WhoisInfo{Nick: first}, true
			}
			n.whoisTo[fold(first)] = req
			n.mu.Unlock()
		}
		if cmd == "wii" {
			return n.ask(b, "WHOIS "+first+" "+first) // asks their server: idle and sign-on time
		}
		return n.ask(b, "WHOIS "+first)
	case "away", "back":
		n.mu.Lock()
		n.awayAsked = labelReq{buf: b.ID, at: time.Now()}
		n.mu.Unlock()
		if args == "" || cmd == "back" { // /back: HexChat's
			return n.ask(b, "AWAY")
		}
		return n.ask(b, "AWAY :"+args)
	case "ctcp":
		if rest == "" {
			return fmt.Errorf("usage: /ctcp <nick> <command> [args]")
		}
		return n.ask(b, "PRIVMSG "+first+" :\x01"+strings.ToUpper(rest)+"\x01")
	case "quote", "raw":
		if err := needArgs("<raw IRC line>"); err != nil {
			return err
		}
		if f := strings.Fields(args); len(f) == 2 && strings.EqualFold(f[0], "TOPIC") { // a topic query: show the reply
			n.mu.Lock()
			n.topicAsk(f[1], b)
			n.mu.Unlock()
		} else if len(f) == 2 && strings.EqualFold(f[0], "MODE") {
			n.modeAsk(f[1], b)
		}
		return n.ask(b, args)
	case "connect":
		n.setEnabled(true) // first: a /disconnect that hasn't started yet then does nothing (stopIfOff)
		if !n.running() {
			if ip := n.u.LastIP(); ip != "" { // refresh the WEBIRC address
				n.mu.Lock()
				n.cfg.ClientIP, n.cfg.ClientHost = ip, ""
				n.mu.Unlock()
			}
			n.start()
		}
		return nil
	case "disconnect", "quit":
		if args == "" {
			args = n.u.quitReason("{name}")
		}
		n.setEnabled(false) // stays disconnected after a restart, until /connect
		go n.stopIfOff(args)
		return nil
	default:
		if ok, err := n.pluginCommand(b, cmd, args); ok {
			return err
		}
		// Unknown command: pass through as raw IRC (e.g. /ns, /cs aliases on many ircds).
		if args == "" {
			return n.ask(b, strings.ToUpper(cmd))
		}
		return n.ask(b, strings.ToUpper(cmd)+" "+args)
	}
}

var bgCtx = context.Background()

// setEnabled records whether the network connects when LoungeChat starts.
func (n *NetConn) setEnabled(on bool) {
	n.mu.Lock()
	changed := n.cfg.Enabled != on
	n.cfg.Enabled = on
	id := n.cfg.ID
	n.mu.Unlock()
	if changed {
		_ = n.u.m.store.SetNetworkEnabled(context.Background(), id, on)
	}
}

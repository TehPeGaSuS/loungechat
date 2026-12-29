package core

import (
	"strconv"
	"strings"
	"time"

	"gopkg.in/irc.v4"
)

// IRCv3 labeled-response: what's typed is sent with a label the server
// repeats in its reply, so the reply (and errors) can be shown in the tab
// where it was typed instead of the server tab.

type labelReq struct {
	buf   int64 // the tab
	at    time.Time
	about bool // about the server (aboutServer): only errors are shown in the tab
	quiet bool // sent by itself (typing notifications): errors aren't shown
}

// noLabel: commands whose replies have a place of their own (whois popup,
// away state), are far too long for a channel (LIST), or have none.
var noLabel = map[string]bool{"WHOIS": true, "WHOWAS": true, "LIST": true, "AWAY": true, "CAP": true, "AUTHENTICATE": true,
	"PING": true, "PONG": true, "QUIT": true, "BATCH": true, "TAGMSG": true, "CHATHISTORY": true}

// aboutServer: commands that ask about the server, not the conversation they
// were typed in. The answers, often long, go to the server tab; an error stays
// where it was typed.
var aboutServer = map[string]bool{
	"HELP": true, "HELPOP": true, "HELPSYS": true, "MOTD": true, "OPERMOTD": true, "BOTMOTD": true, "RULES": true, "INFO": true,
	"VERSION": true, "ADMIN": true, "LUSERS": true, "MAP": true, "LINKS": true, "TIME": true, "STATS": true, "TRACE": true,
	"MODULE": true, "MODULES": true, "MODLIST": true, "LICENSE": true, "CREDITS": true, "DALINFO": true, "STAFF": true, "IRCOPS": true,
	"OPER": true, "REHASH": true, "NETINFO": true, "DCCALLOW": true,
	"COMMANDS": true, "SERVLIST": true, "ISUPPORT": true, "USERS": true, "ETRACE": true, "PRIVS": true,
}

// serverTab: replies about the connection or ourselves, always in the server
// tab: welcome and ISUPPORT, user modes, server notice mask, away, LIST.
var serverTab = map[string]bool{"001": true, "002": true, "003": true, "004": true, "005": true, "008": true, "221": true,
	"305": true, "306": true, "321": true, "322": true, "323": true}

// quietTag labels a typing notification, so that a channel refusing it (+m)
// doesn't show an error each time. "" = no labels here.
func (n *NetConn) quietTag(b *bufState) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	l := n.newLabel(b, "")
	if l == "" {
		return ""
	}
	n.labels[l].quiet = true
	return ";label=" + l
}

// newLabel returns a label ("" = none) for a command typed in b. Caller holds n.mu.
func (n *NetConn) newLabel(b *bufState, command string) string {
	if b == nil || b.Kind == "server" || noLabel[strings.ToUpper(command)] || !n.caps["labeled-response"] || !n.caps["batch"] || !n.caps["message-tags"] {
		return ""
	}
	if len(n.labels) >= 200 { // no answer ever came for most of these
		for k, r := range n.labels {
			if time.Since(r.at) > time.Minute || len(n.labels) >= 1000 {
				delete(n.labels, k)
			}
		}
	}
	if n.labels == nil {
		n.labels = map[string]*labelReq{}
	}
	n.labelSeq++
	l := "lc" + strconv.Itoa(n.labelSeq)
	n.labels[l] = &labelReq{buf: b.ID, at: time.Now(), about: aboutServer[strings.ToUpper(command)]}
	return l
}

// ask sends a command typed in b.
func (n *NetConn) ask(b *bufState, line string) error {
	if line != "" && line[0] != '@' && line[0] != ':' {
		cmd, _, _ := strings.Cut(line, " ")
		n.mu.Lock()
		l := n.newLabel(b, cmd)
		n.mu.Unlock()
		if l != "" {
			line = "@label=" + l + " " + line
		}
	}
	return n.send(line)
}

// asked finds what a line answers, by its label or the batch it's in (nil =
// nothing typed). Caller holds n.mu.
func (n *NetConn) asked(m *irc.Message) *labelReq {
	if l := m.Tags["label"]; l != "" {
		r := n.labels[l]
		delete(n.labels, l)
		return r
	}
	if bi := n.batches[m.Tags["batch"]]; bi != nil {
		return bi.asked
	}
	return nil
}

// replyTab is the tab to show a reply in instead of the server tab, or nil.
// Caller holds n.mu.
func (n *NetConn) replyTab(m *irc.Message, r *labelReq) *bufState {
	if r == nil {
		return nil
	}
	numeric := len(m.Command) == 3 && m.Command[0] >= '0' && m.Command[0] <= '9'
	if !numeric && m.Command != "FAIL" && m.Command != "WARN" && m.Command != "NOTE" || serverTab[m.Command] {
		return nil
	}
	if r.about && numeric && m.Command[0] != '4' && m.Command[0] != '5' && m.Command != "723" { // 723: missing privilege (Ergo, Solanum)
		return nil
	}
	// about a channel we're not in: the server tab, unless it's an error
	if numeric && m.Command[0] < '4' && n.isChannel(m.Param(1)) {
		if c := n.buffers[fold(m.Param(1))]; c == nil || !c.Joined {
			return nil
		}
	}
	return n.byID[r.buf] // nil if closed meanwhile
}

// labelTags is the "@tag;tag " part of a message typed in b.
func (n *NetConn) labelTags(b *bufState, command string, tags []string) string {
	n.mu.Lock()
	l := n.newLabel(b, command)
	n.mu.Unlock()
	if l != "" {
		tags = append([]string{"label=" + l}, tags...)
	}
	if len(tags) == 0 {
		return ""
	}
	return "@" + strings.Join(tags, ";") + " "
}

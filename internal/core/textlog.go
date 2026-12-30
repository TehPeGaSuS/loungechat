package core

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"loungechat/internal/store"
)

// Plain-text logs ([logs] text): every account's channels, queries and
// server buffers are also appended to
//
//	<dir>/<account>/<network>/<channel or nick>/YYYY-MM-DD.log
//
// one file per day (server's local time), like TheLounge's text storage.
// Write-only: scrollback and search still come from the database. Lines go
// through a queue to one writer, so a slow disk never holds up IRC.

type textEntry struct {
	path string
	line string
	mark chan struct{} // instead of a line: closed when reached, see flush
}

type textLog struct {
	dir     string
	q       chan textEntry
	dropped atomic.Int64
	done    chan struct{} // closed when run has written everything queued
	mu      sync.RWMutex  // senders hold it shared; close takes it alone
	closed  bool
}

func newTextLog(dir string) *textLog {
	t := &textLog{dir: dir, q: make(chan textEntry, 4096), done: make(chan struct{})}
	go t.run()
	return t
}

// close writes out what is still queued, waiting at most until timeout.
// Call it after every network has stopped (nothing writes any more).
func (t *textLog) close(timeout time.Duration) {
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		close(t.q)
	}
	t.mu.Unlock()
	select {
	case <-t.done:
	case <-time.After(timeout):
		log.Printf("text log: shutting down before every line was written")
	}
}

// flush waits until the lines queued so far are written (at most timeout).
func (t *textLog) flush(timeout time.Duration) {
	late := time.After(timeout)
	mark := make(chan struct{})
	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		return
	}
	select {
	case t.q <- textEntry{mark: mark}:
	case <-late:
		mark = nil
	}
	t.mu.RUnlock()
	if mark != nil {
		select {
		case <-mark:
		case <-late:
		}
	}
}

func (t *textLog) run() {
	defer close(t.done)
	lastErr := ""
	for e := range t.q {
		if e.mark != nil {
			close(e.mark)
			continue
		}
		err := appendLine(e.path, e.line)
		if err != nil && err.Error() != lastErr {
			log.Printf("text log: %v", err)
		}
		if err != nil {
			lastErr = err.Error()
		} else {
			lastErr = ""
		}
		if d := t.dropped.Swap(0); d > 0 {
			log.Printf("text log: disk too slow, %d lines not written", d)
		}
	}
}

func appendLine(path, line string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// textLogLine writes one stored message to the text log, if it's on. Lines
// from ignored people too: ignoring hides them, it doesn't lose them.
// Caller holds n.mu.
func (n *NetConn) textLogLine(b *bufState, m *store.Message) {
	t := n.u.m.textlog.Load()
	if t == nil {
		return
	}
	rank := ""
	if cu := b.Users[fold(m.Nick)]; cu != nil && cu.Prefix != "" {
		rank = cu.Prefix[:1] // "<@nick>", as IRCCloud copies lines
	}
	body := textLogBody(m, rank)
	if body == "" {
		return
	}
	name := b.Name
	if b.Kind == "server" {
		name = "-server" // no channel or nick starts with "-"
		if m.Ignored != "" && (m.Type == "message" || m.Type == "action") {
			name = m.Nick // an ignored private message without a conversation
		}
	}
	when := time.UnixMilli(m.Time)
	path := filepath.Join(t.dir, pathPart(n.u.User.Username), pathPart(n.cfg.Name), pathPart(name), when.Format("2006-01-02")+".log")
	stamp := when.Format("15:04:05 ") // IRCCloud style; the date is the file's name
	line := stamp + strings.ReplaceAll(body, "\n", "\n"+stamp+"| ") + "\n"
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed { // shutting down; a network that outlived the wait
		return
	}
	select {
	case t.q <- textEntry{path: path, line: line}:
	default:
		t.dropped.Add(1)
	}
}

// textLogBody is a message in WeeChat/irssi-style plain text ("" = not
// logged: lines only LoungeChat shows, like plugin output).
func textLogBody(m *store.Message, rank string) string {
	text := stripFormatting(strings.ReplaceAll(m.Text, "\r", ""))
	nick := m.Nick
	hostReason := func() (string, string) { // part/quit: "host\x1freason" (\x1f is also underline: cut first)
		h, r, ok := strings.Cut(strings.ReplaceAll(m.Text, "\r", ""), "\x1f")
		if !ok {
			return "", text
		}
		return stripFormatting(h), stripFormatting(r)
	}
	paren := func(s string) string {
		if s == "" {
			return ""
		}
		return " (" + s + ")"
	}
	switch m.Type {
	case "message":
		return "<" + rank + nick + "> " + text
	case "action":
		return "* " + nick + " " + text
	case "notice":
		if nick == "" || strings.Contains(nick, ".") {
			if nick == "" {
				return "-- " + text
			}
			return "-- " + nick + ": " + text
		}
		if m.Target != "" {
			return "-" + nick + ":" + m.Target + "- " + text
		}
		return "-" + nick + "- " + text
	case "join":
		f := strings.SplitN(strings.ReplaceAll(m.Text, "\r", ""), "\x1f", 3) // see joinText
		if len(f) == 3 {
			acct := ""
			if f[1] != "" {
				acct = " [" + stripFormatting(f[1]) + "]"
			}
			return "*** " + nick + acct + paren(stripFormatting(f[2])) + paren(stripFormatting(f[0])) + " joined"
		}
		return "*** " + nick + paren(text) + " joined"
	case "part", "quit":
		h, r := hostReason()
		verb := " left"
		if m.Type == "quit" {
			verb = " quit"
		}
		return "*** " + nick + paren(h) + verb + paren(r)
	case "kick":
		victim, reason, _ := strings.Cut(text, " ")
		return "*** " + nick + " kicked " + victim + paren(reason)
	case "nick":
		return "*** " + nick + " is now known as " + text
	case "topic":
		if text == "" {
			return "*** " + nick + " cleared the topic"
		}
		return "*** " + nick + " changed the topic to: " + text
	case "mode":
		return "*** " + nick + " sets mode " + text
	case "chghost":
		old, uh, _ := strings.Cut(text, " ")
		return "*** " + nick + paren(old) + " changed host to " + uh
	case "account":
		if text == "" {
			return "*** " + nick + " logged out of their account"
		}
		return "*** " + nick + " is now logged in as " + text
	case "ctcp":
		return "-- CTCP from " + nick + ": " + text
	case "whois":
		return "-- [" + nick + "] " + text
	case "blocked", "plugin":
		return ""
	}
	if text == "" {
		return ""
	}
	if nick != "" && m.Type != "motd" && m.Type != "status" && m.Type != "error" {
		return "-- " + nick + " " + text
	}
	return "-- " + text
}

// pathPart makes a name safe as one path element: lower case (so #Chan and
// #chan share a file), no separators or control characters, never "." or
// "..".
func pathPart(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, strings.ToLower(s))
	if s == "" || s == "." || s == ".." {
		return "_" + s
	}
	return s
}

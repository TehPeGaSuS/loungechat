package core

import (
	"context"
	"strings"
	"time"

	"loungechat/internal/store"
)

// What's known about people (user@host, real name, account, away) is kept only
// while they share a channel or a private conversation with us, or are
// monitored. For someone who left, their last join, part or quit line in the
// database has the host (lastHost).

// keeps reports whether what's known about a (folded) nick is still needed.
// Caller holds n.mu.
func (n *NetConn) keeps(k string) bool {
	if _, ok := n.monitoring[k]; ok {
		return true
	}
	return k == fold(n.nick) || n.shares(k)
}

// forget drops what's known about someone who quit. Caller holds n.mu.
func (n *NetConn) forget(nick string) {
	k := fold(nick)
	delete(n.hosts, k)
	delete(n.away, k)
	delete(n.cloud, k)
	n.avatarSet(nick, "")
	n.setOper(nick, false)
	if p := n.people[k]; p != nil {
		delete(n.people, k)
		if p.Realname != "" {
			n.u.broadcast(Event{Type: "realname", NetworkID: n.cfg.ID, Nick: nick})
		}
	}
}

// left is for someone who parted or was kicked: forgotten when that was the
// last place shared with them. Caller holds n.mu.
func (n *NetConn) left(nick string) {
	if !n.keeps(fold(nick)) {
		n.forget(nick)
	}
}

// sweep forgets everyone who isn't around any more: after leaving a channel or
// closing a conversation, and now and then for people who only wrote to us
// from outside (notices, invites). Browsers get one event for all of them.
// Caller holds n.mu.
func (n *NetConn) sweep() {
	n.swept = time.Now()
	if len(n.namesTo) > 0 || n.rnWho != nil {
		return // a user list is being rebuilt; the next one does it
	}
	here := map[string]bool{fold(n.nick): true}
	for k := range n.monitoring {
		here[k] = true
	}
	for k, b := range n.buffers {
		if b.Kind == "query" {
			here[k] = true
		}
		for u := range b.Users {
			here[u] = true
		}
	}
	// new maps: a Go map keeps its size after deletes
	hosts, people, gone := map[string]string{}, map[string]*person{}, map[string]string{}
	for k, v := range n.hosts {
		if here[k] {
			hosts[k] = v
		}
	}
	for k, p := range n.people {
		if here[k] {
			people[k] = p
		} else if p.Realname != "" {
			gone[k] = ""
		}
	}
	n.hosts, n.people = hosts, people
	for k := range n.away {
		if !here[k] {
			delete(n.away, k)
		}
	}
	for k := range n.cloud {
		if !here[k] {
			delete(n.cloud, k)
		}
	}
	if len(gone) > 0 {
		n.u.broadcast(Event{Type: "realnames", NetworkID: n.cfg.ID, Realnames: gone})
	}
}

// knownHost is someone's user@host: from memory, or for someone who left from
// the history. "" when neither has it. Takes n.mu.
func (n *NetConn) knownHost(nick string) string {
	n.mu.Lock()
	uh := n.hosts[fold(nick)]
	var bufs []int64
	for _, b := range n.buffers {
		if b.Kind != "server" {
			bufs = append(bufs, b.ID)
		}
	}
	n.mu.Unlock()
	if uh != "" {
		return uh
	}
	return n.u.m.lastHost(bufs, nick)
}

// lastHost is the user@host in the newest join, part, quit or host change line
// of nick in these buffers. It reads at most about 20,000 lines in all, newest
// first: there's no index by nick, and a history can be millions of lines.
func (m *Manager) lastHost(bufs []int64, nick string) string {
	var last store.Message
	limit := min(2000, 20000/max(1, len(bufs)))
	for _, id := range bufs {
		for _, l := range m.store.HostLines(context.Background(), id, nick, limit) {
			if l.ID > last.ID && lineHost(&l) != "" {
				last = l
			}
		}
	}
	return lineHost(&last)
}

// lineHost takes the user@host out of a line, see joinText and withHost.
func lineHost(m *store.Message) string {
	uh, _, cut := strings.Cut(m.Text, "\x1f")
	switch m.Type {
	case "join":
	case "part", "quit": // without the \x1f it's only the reason
		if !cut {
			return ""
		}
	case "chghost": // "old new"
		_, uh, _ = strings.Cut(m.Text, " ")
	default:
		return ""
	}
	if !strings.Contains(uh, "@") || strings.ContainsAny(uh, " \t") {
		return ""
	}
	return uh
}

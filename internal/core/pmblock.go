package core

import (
	"context"
	"errors"
	"loungechat/internal/i18n"
	"sort"
	"strings"
	"time"

	"loungechat/internal/store"
)

// PM blocker, after WeeChat's query_blocker.pl.

const pmReplyGap = 10 * time.Second

const DefaultPMReply = "[Auto message] I'm using a PM blocker, {nick}. Please ask me on a channel to whitelist you"

func normAllow(list string) string {
	seen := map[string]bool{}
	var out []string
	for _, f := range strings.Fields(strings.ReplaceAll(list, ",", " ")) {
		if !seen[fold(f)] {
			seen[fold(f)] = true
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return fold(out[i]) < fold(out[j]) })
	return strings.Join(out, "\n")
}

// pmAllowed: an open conversation or the allow list. Caller holds n.mu.
func (n *NetConn) pmAllowed(nick string) bool {
	if !n.cfg.PMBlock {
		return true
	}
	if b := n.buffers[fold(nick)]; b != nil && b.Kind == "query" {
		return true
	}
	for _, a := range strings.Split(n.cfg.PMAllow, "\n") {
		if a != "" && fold(a) == fold(nick) {
			return true
		}
	}
	return false
}

// blockPM records a held-back message in the server buffer and sends the
// optional reply once per nick and connection. Caller holds n.mu.
func (n *NetConn) blockPM(from, typ, text string, t int64) {
	n.dropDown = true
	// Like query_blocker.pl, only the first message of a sender is held and
	// shown; the rest are dropped until they're accepted or dismissed.
	srv := n.buffers["*"]
	if held, _ := n.u.m.store.HasBlocked(context.Background(), srv.ID, from); !held {
		if typ == "action" {
			text = "\x01ACTION " + text
		}
		n.addMsg(srv, &store.Message{Time: t, Type: "blocked", Nick: from, Text: text})
	}
	if !n.cfg.PMReplyOff && !n.pmReplied[fold(from)] && time.Since(n.pmLastReply) >= pmReplyGap {
		// once per nick and connection, and never more than one per
		// pmReplyGap overall, so a botnet of nicks can't make us flood off
		if len(n.pmReplied) > 5000 {
			clear(n.pmReplied)
		}
		n.pmReplied[fold(from)] = true
		n.pmLastReply = time.Now()
		r := strings.TrimSpace(n.cfg.PMReply)
		if r == "" {
			r = DefaultPMReply
		}
		n.conn.Writef("NOTICE %s :%s", from, strings.ReplaceAll(r, "{nick}", from))
	}
}

func (n *NetConn) savePM(update func(cfg *store.Network)) error {
	n.mu.Lock()
	cfg := *n.cfg
	update(&cfg)
	cfg.PMAllow = normAllow(cfg.PMAllow)
	n.mu.Unlock()
	if err := n.u.m.store.UpdateNetwork(context.Background(), &cfg); err != nil {
		return err
	}
	n.mu.Lock()
	n.cfg.PMBlock, n.cfg.PMAllow, n.cfg.PMReply, n.cfg.PMReplyOff = cfg.PMBlock, cfg.PMAllow, cfg.PMReply, cfg.PMReplyOff
	n.mu.Unlock()
	info := n.info()
	n.u.broadcast(Event{Type: "network_update", Network: &info})
	return nil
}

// SetPMBlock switches the blocker for a network (network context menu).
func (u *UserState) SetPMBlock(networkID int64, on bool) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	if err := n.savePM(func(c *store.Network) { c.PMBlock = on }); err != nil {
		return err
	}
	if on {
		n.statusL("Private messages from nicks without an open conversation are now blocked (/allow <nick> to let someone through)")
	} else {
		n.statusL("Private messages are no longer blocked")
	}
	return nil
}

// allowCmd implements /allow [nick...] and /unallow <nick...>.
func (n *NetConn) allowCmd(add bool, args string) error {
	nicks := strings.Fields(args)
	if len(nicks) == 0 {
		if !add {
			return errors.New(i18n.T("usage: /unallow <nick>"))
		}
		n.mu.Lock()
		list, on := n.cfg.PMAllow, n.cfg.PMBlock
		n.mu.Unlock()
		allowed := strings.ReplaceAll(list, "\n", ", ")
		switch {
		case on && list == "":
			n.statusL("PM blocker is on; nobody is on the allow list")
		case list == "":
			n.statusL("PM blocker is off; nobody is on the allow list")
		case on:
			n.statusL("PM blocker is on; allowed: {nicks}", "nicks", allowed)
		default:
			n.statusL("PM blocker is off; allowed: {nicks}", "nicks", allowed)
		}
		return nil
	}
	err := n.savePM(func(c *store.Network) {
		if add {
			c.PMAllow += "\n" + strings.Join(nicks, "\n")
			return
		}
		var keep []string
		for _, a := range strings.Split(c.PMAllow, "\n") {
			drop := false
			for _, x := range nicks {
				if fold(a) == fold(x) {
					drop = true
				}
			}
			if !drop {
				keep = append(keep, a)
			}
		}
		c.PMAllow = strings.Join(keep, "\n")
	})
	if err == nil {
		if add {
			n.statusL("Allowed {nicks}", "nicks", strings.Join(nicks, ", "))
		} else {
			n.statusL("Removed from the allow list: {nicks}", "nicks", strings.Join(nicks, ", "))
		}
	}
	return err
}

// PMList returns held-back senders for the "Private messages" window.
func (u *UserState) PMList(networkID int64) (*Event, error) {
	n := u.net(networkID)
	if n == nil {
		return nil, errors.New(i18n.T("no such network"))
	}
	n.mu.Lock()
	srv := n.buffers["*"]
	n.mu.Unlock()
	list, err := u.m.store.BlockedSenders(context.Background(), srv.ID)
	if err != nil {
		return nil, err
	}
	return &Event{Type: "pm_list", NetworkID: networkID, PMBlocked: list}, nil
}

// PMAccept allows a nick and moves their held messages into a conversation.
func (u *UserState) PMAccept(networkID int64, nick string) error {
	n := u.net(networkID)
	if n == nil || nick == "" {
		return errors.New(i18n.T("no such network"))
	}
	if err := n.allowCmd(true, nick); err != nil {
		return err
	}
	n.mu.Lock()
	srv := n.buffers["*"]
	q := n.getBuffer(nick, "query")
	n.mu.Unlock()
	if err := u.m.store.MoveBlocked(context.Background(), srv.ID, nick, q.ID); err != nil {
		return err
	}
	n.reload(srv)
	n.reload(q)
	return nil
}

// PMDismiss deletes held messages of one nick ("" = all).
func (u *UserState) PMDismiss(networkID int64, nick string) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	n.mu.Lock()
	srv := n.buffers["*"]
	n.mu.Unlock()
	if err := u.m.store.DeleteBlocked(context.Background(), srv.ID, nick); err != nil {
		return err
	}
	n.reload(srv)
	return nil
}

// reload tells clients to refetch a buffer whose stored lines changed.
func (n *NetConn) reload(b *bufState) {
	n.mu.Lock()
	info := n.bufferInfo(b)
	n.mu.Unlock()
	n.u.broadcast(Event{Type: "buffer_reload", NetworkID: n.cfg.ID, BufferID: b.ID, Buffer: info})
}

// PMAllow adds or removes one nick from the allow list.
func (u *UserState) PMAllow(networkID int64, nick string, allow bool) error {
	n := u.net(networkID)
	if n == nil || strings.TrimSpace(nick) == "" {
		return errors.New(i18n.T("no such network or nick"))
	}
	return n.allowCmd(allow, nick)
}

package core

import (
	"time"

	"gopkg.in/irc.v4"
)

// IRCv3 draft/pre-away: AWAY before registration is done, and "AWAY *" from
// an app that's connected without anyone looking at it (fetching history in
// the background). Towards the network it keeps us from looking present for
// a minute after a reconnect; attached apps in the background don't count
// as someone being here.

const preAway = "draft/pre-away"

// passive is pounce's capability for apps that never mean someone is here:
// loggers, notifiers, bots.
const passive = "causal.agency/passive"

// awayAlready is the auto-away message when it's due right at the start of a
// connection: nobody has been attached for awayGrace. Safe with n.mu held.
func (u *UserState) awayAlready() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.clients)+u.ircN > 0 || time.Since(u.alone) < awayGrace {
		return ""
	}
	return u.rules.away
}

// capEnd finishes registration. Caller holds n.mu.
func (n *NetConn) capEnd() {
	if n.caps[preAway] {
		if msg := n.u.awayAlready(); msg != "" {
			n.preAwaySent = true
			n.conn.Write("AWAY :" + msg)
		}
	}
	n.conn.Write("CAP END")
}

// awayFromStart: a network welcomed us already marked away by capEnd.
func (u *UserState) awayFromStart(n *NetConn) {
	u.awayMu.Lock()
	if u.awaySet == nil {
		u.awaySet = map[*NetConn]bool{}
	}
	u.awaySet[n] = true
	u.awayMu.Unlock()
	u.updateAway() // someone came back meanwhile
}

// present: the client counts as the user being here.
func (d *Down) present() bool { return !d.absent && !d.hasCap(passive) }

// recount applies a change of present to an attached client.
func (d *Down) recount() {
	n := d.net()
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	select {
	case <-d.closed: // close() has counted it out
	default:
		d.count(d.present())
	}
}

// count adds or removes the client from those that keep the user from being
// auto-away. Caller holds d.n.mu.
func (d *Down) count(here bool) {
	if here == d.away {
		return
	}
	d.away = here
	if here {
		d.n.u.ircClient(1)
	} else {
		d.n.u.ircClient(-1)
	}
}

// awayCmd handles AWAY from a client with draft/pre-away; false = it's an
// ordinary one for the network.
func (d *Down) awayCmd(m *irc.Message) bool {
	if !d.hasCap(preAway) {
		return false
	}
	msg := m.Param(0)
	was := d.absent
	d.absent = msg == "*"
	if d.n != nil {
		d.recount()
		if msg != "*" && (msg != "" || !was) {
			return false
		}
	} else if !d.registered && msg != "*" {
		d.awayMsg = msg // for the network, once attached
	}
	if msg == "" {
		d.numeric("305", "You are no longer marked as being away")
	} else {
		d.numeric("306", "You have been marked as being away")
	}
	return true
}

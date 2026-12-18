package core

import (
	"strings"
	"time"

	"gopkg.in/irc.v4"
)

// AskModes asks the network for a channel's current modes, for the channel
// menu. The reply goes out as a "chan_modes" event instead of a line.
func (u *UserState) AskModes(bufferID int64) error {
	n, b := u.findBuffer(bufferID)
	if b == nil || b.Kind != "channel" {
		return nil
	}
	n.mu.Lock()
	k := fold(b.Name)
	ask := n.connected && b.Joined && time.Since(n.modesTo[k]) > 10*time.Second // else: already on its way
	if ask {
		if n.modesTo == nil || len(n.modesTo) >= 64 {
			n.modesTo = map[string]time.Time{}
		}
		n.modesTo[k] = time.Now()
	}
	n.mu.Unlock()
	if !ask {
		return nil
	}
	return n.send("MODE " + b.Name)
}

// modesLine takes the 324 (<me> <channel> <modes> [args]) AskModes waits for;
// false = not asked for, show the line as usual. Called from handle (n.mu held).
func (n *NetConn) modesLine(m *irc.Message) bool {
	k := fold(m.Param(1))
	at, ok := n.modesTo[k]
	if !ok {
		return false
	}
	delete(n.modesTo, k)
	b := n.buffers[k]
	if b == nil || time.Since(at) > time.Minute || len(m.Params) < 3 {
		return false
	}
	n.u.broadcast(Event{Type: "chan_modes", NetworkID: n.cfg.ID, BufferID: b.ID, Modes: strings.TrimSpace(strings.Join(m.Params[2:], " "))})
	return true
}

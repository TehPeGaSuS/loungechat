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

// modeReq is a "MODE #chan" somebody typed.
type modeReq struct {
	buf int64 // the tab it was typed in
	at  time.Time
}

// modeAsk notes that "MODE <args>" was typed in b, if it asks for a channel's
// modes: the reply is shown there, or in the server tab for a channel we are
// not in.
func (n *NetConn) modeAsk(args string, b *bufState) {
	f := strings.Fields(args)
	if len(f) != 1 || !n.isChannel(f[0]) {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.modeTo == nil || len(n.modeTo) >= 64 {
		n.modeTo = map[string]modeReq{}
	}
	k := fold(f[0])
	delete(n.modeTo, k)
	if c := n.buffers[k]; c != nil && c.Joined {
		n.modeTo[k] = modeReq{b.ID, time.Now()}
	}
}

// modeTab is the tab that asked for channel's modes, or nil. Caller holds n.mu.
func (n *NetConn) modeTab(channel string) *bufState {
	k := fold(channel)
	req, ok := n.modeTo[k]
	delete(n.modeTo, k)
	if !ok || time.Since(req.at) > time.Minute {
		return nil
	}
	return n.byID[req.buf] // nil if closed meanwhile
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

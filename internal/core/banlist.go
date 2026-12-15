package core

import (
	"strconv"
	"time"

	"gopkg.in/irc.v4"
)

// BanList is the reply to /banlist, gathered for the popup.
type BanList struct {
	Bans  []Ban  `json:"bans"`
	Error string `json:"error,omitempty"` // the server refused to list them
}

type Ban struct {
	Mask string `json:"mask"`
	By   string `json:"by,omitempty"` // nick, nick!user@host or server
	At   int64  `json:"at,omitempty"` // seconds
}

type banReq struct {
	buf  int64
	at   time.Time
	list BanList
}

// askBans notes that a /banlist for channel was typed in buffer buf.
func (n *NetConn) askBans(channel string, buf int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.bansTo == nil || len(n.bansTo) >= 64 {
		n.bansTo = map[string]*banReq{}
	}
	n.bansTo[fold(channel)] = &banReq{buf: buf, at: time.Now(), list: BanList{Bans: []Ban{}}}
}

// banLine takes the replies to a /banlist; false = not asked for, show the
// line as usual. Called from handle (n.mu held).
func (n *NetConn) banLine(m *irc.Message) bool {
	key := fold(m.Param(1))
	req := n.bansTo[key]
	if req == nil {
		return false
	}
	if time.Since(req.at) > time.Minute {
		delete(n.bansTo, key)
		return false
	}
	switch m.Command {
	case "367": // <me> <channel> <mask> [<set by> <time>]
		b := Ban{Mask: m.Param(2), By: m.Param(3)}
		b.At, _ = strconv.ParseInt(m.Param(4), 10, 64)
		req.list.Bans = append(req.list.Bans, b)
		return true
	case "368":
	case "403", "442", "482": // no such channel, not on it, ops only
		req.list.Error = m.Params[len(m.Params)-1]
	default:
		return false
	}
	delete(n.bansTo, key)
	n.u.broadcast(Event{Type: "bans", NetworkID: n.cfg.ID, BufferID: req.buf, Bans: &req.list})
	return true
}

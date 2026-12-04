package core

import (
	"strconv"
	"strings"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/store"
)

// whoisLine formats a WHOIS/WHOWAS reply like WeeChat ("[nick] …") and
// shows it in the buffer the /whois was typed in (or the server buffer).
// It reports false for lines it doesn't recognise.
func (n *NetConn) whoisLine(m *irc.Message, t int64) bool {
	p := m.Params
	if len(p) < 2 {
		return false
	}
	nick := p[1]
	last := p[len(p)-1]
	arg := func(i int) string {
		if i < len(p) {
			return p[i]
		}
		return ""
	}
	var text string
	switch m.Command {
	case "311", "314": // nick user host * :realname
		text = "(" + arg(2) + "@" + arg(3) + "): " + last
		if m.Command == "314" {
			text = "was " + text
		}
	case "312": // nick server :info
		text = arg(2) + " (" + last + ")"
	case "319": // channels
		text = strings.TrimSpace(last)
	case "317": // nick idle signon :seconds idle, signon time
		idle, _ := strconv.ParseInt(arg(2), 10, 64)
		text = "idle: " + humanDur(time.Duration(idle)*time.Second)
		if on, err := strconv.ParseInt(arg(3), 10, 64); err == nil && len(p) > 4 {
			text += ", signon at: " + time.Unix(on, 0).Format("Mon, 02 Jan 2006 15:04:05")
		}
	case "330": // nick account :is logged in as
		text = last + " " + arg(2)
	case "338": // nick [ip] :actually using host
		if len(p) > 3 {
			text = last + " " + arg(2)
		} else {
			text = last
		}
	case "301":
		text = "is away: " + last
	case "318", "369":
		text = last
	case "401":
		text = last
	default: // 307 313 320 335 378 379 671 276 310: free text
		text = last
	}
	return n.whoisPrint(nick, m.Command, t, text)
}

// whoisPrint is called from handle (n.mu held).
func (n *NetConn) whoisPrint(nick, cmd string, t int64, text string) bool {
	key := fold(nick)
	id, asked := n.whoisTo[key]
	if !asked && (cmd == "301" || cmd == "401") {
		return false // away reply to a message, or "no such nick" from /msg
	}
	b := n.buffers["*"]
	if tb := n.byID[id]; asked && tb != nil {
		b = tb
	}
	if cmd == "318" || cmd == "369" {
		delete(n.whoisTo, key)
	}
	if b == nil {
		return false
	}
	n.addMsg(b, &store.Message{Time: t, Type: "whois", Nick: nick, Text: text})
	return true
}

func humanDur(d time.Duration) string {
	d = d.Round(time.Second)
	days := d / (24 * time.Hour)
	d -= days * 24 * time.Hour
	h, mi, s := d/time.Hour, (d%time.Hour)/time.Minute, (d%time.Minute)/time.Second
	out := ""
	if days > 0 {
		out = strconv.Itoa(int(days)) + " days, "
	}
	return out + strconv.Itoa(int(h)) + " hours " + strconv.Itoa(int(mi)) + " minutes " + strconv.Itoa(int(s)) + " seconds"
}

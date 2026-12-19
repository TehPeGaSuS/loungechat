package core

import (
	"fmt"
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
	if len(m.Params) < 2 {
		return false
	}
	return n.whoisPrint(m, m.Params[1], m.Command, t, whoisText(m))
}

// whoisText is the text after "[nick] " for a WHOIS/WHOWAS reply.
func whoisText(m *irc.Message) string {
	p := m.Params
	if len(p) < 2 {
		return ""
	}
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
			text += ", signon at: " + time.Unix(on, 0).Format("2006-01-02 15:04:05")
		}
	case "330": // nick account :is logged in as
		text = last + " " + arg(2)
	case "338": // nick [ip] :actually using host
		if len(p) > 3 {
			text = last + " " + arg(2)
		} else {
			text = last
		}
	case "344", "569": // nick CC|asn :is connecting from Germany / AS24940 [Hetzner…]
		text = last + " (" + arg(2) + ")"
	case "350": // nick gateway host :via gateway
		text = last
		if len(p) > 3 {
			if mid := strings.TrimSpace(strings.Join(p[2:len(p)-1], " ")); mid != "" {
				text += " (" + mid + ")"
			}
		}
	case "301":
		text = "is away: " + last
		if last == "*" { // draft/pre-away: no reason given
			text = "is away"
		}
	case "318", "369":
		text = last
	case "401", "402": // 402: WHOIS nick nick for a nick that's gone
		text = last
	default: // 307 313 320 335 378 379 671 276 310: free text
		text = last
	}
	return text
}

type whoisReq struct {
	buf  int64
	at   time.Time
	info *WhoisInfo // collected for the popup, sent on 318/369
	only bool       // popup only: no lines in the buffers
}

// WhoisInfo is a WHOIS reply gathered for the IRCCloud-style popup.
type WhoisInfo struct {
	Nick       string   `json:"nick"`
	User       string   `json:"user,omitempty"`
	Host       string   `json:"host,omitempty"`
	Realname   string   `json:"realname,omitempty"`
	Server     string   `json:"server,omitempty"`
	ServerInfo string   `json:"serverInfo,omitempty"`
	Account    string   `json:"account,omitempty"`
	Channels   []string `json:"channels,omitempty"`
	Away       string   `json:"away,omitempty"`
	Idle       int64    `json:"idle,omitempty"`
	Signon     int64    `json:"signon,omitempty"`
	Bot        bool     `json:"bot,omitempty"`
	Secure     bool     `json:"secure,omitempty"`
	Oper       string   `json:"oper,omitempty"`
	Was        bool     `json:"was,omitempty"`
	NoSuch     bool     `json:"noSuch,omitempty"`
	Lines      []string `json:"lines,omitempty"` // everything else, as text
}

func (w *WhoisInfo) add(m *irc.Message, text string) {
	p := m.Params
	arg := func(i int) string {
		if i < len(p) {
			return p[i]
		}
		return ""
	}
	last := p[len(p)-1]
	switch m.Command {
	case "311", "314":
		w.Nick, w.User, w.Host, w.Realname, w.Was = arg(1), arg(2), arg(3), last, m.Command == "314"
	case "312":
		w.Server, w.ServerInfo = arg(2), last
	case "319":
		w.Channels = append(w.Channels, strings.Fields(last)...)
	case "330":
		w.Account = arg(2)
	case "301":
		w.Away = last
	case "317":
		w.Idle, _ = strconv.ParseInt(arg(2), 10, 64)
		if len(p) > 4 {
			w.Signon, _ = strconv.ParseInt(arg(3), 10, 64)
		}
	case "335":
		w.Bot = true
	case "671":
		w.Secure = true
	case "313":
		w.Oper = last
	case "401", "402", "406":
		w.NoSuch = true
	case "318", "369":
	default:
		w.Lines = append(w.Lines, text)
	}
}

// whoisPrint is called from handle (n.mu held).
func (n *NetConn) whoisPrint(m *irc.Message, nick, cmd string, t int64, text string) bool {
	key := fold(nick)
	req, asked := n.whoisTo[key]
	if asked && time.Since(req.at) > time.Minute {
		delete(n.whoisTo, key)
		asked = false
	}
	id := req.buf
	if !asked && (cmd == "301" || cmd == "401" || cmd == "402") {
		return false // away reply to a message, or "no such nick/server" from elsewhere
	}
	b := n.buffers["*"]
	if tb := n.byID[id]; asked && tb != nil {
		b = tb
	}
	if req.info != nil {
		req.info.add(m, text)
	}
	// 402 ends it: no "End of WHOIS" follows "No such server"
	if cmd == "318" || cmd == "369" || cmd == "402" {
		delete(n.whoisTo, key)
		if req.info != nil {
			n.u.broadcast(Event{Type: "whois", NetworkID: n.cfg.ID, Whois: req.info})
		}
	}
	if req.only {
		return true // popup: the dialog shows it, nothing in the buffers
	}
	if b == nil {
		return false
	}
	n.addMsg(b, &store.Message{Time: t, Type: "whois", Nick: nick, Text: text})
	return true
}

func humanDur(d time.Duration) string {
	d = d.Round(time.Second)
	days := int(d / (24 * time.Hour))
	d -= time.Duration(days) * 24 * time.Hour
	unit := func(v int, one, many string) string {
		if v == 1 {
			return fmt.Sprintf("%02d %s", v, one)
		}
		return fmt.Sprintf("%02d %s", v, many)
	}
	out := unit(int(d/time.Hour), "hour", "hours") + " " + unit(int(d%time.Hour/time.Minute), "minute", "minutes") + " " +
		unit(int(d%time.Minute/time.Second), "second", "seconds")
	if days > 0 {
		out = fmt.Sprintf("%d %s, ", days, map[bool]string{true: "day", false: "days"}[days == 1]) + out
	}
	return out
}

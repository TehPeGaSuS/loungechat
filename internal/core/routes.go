package core

import (
	"strings"
	"time"

	"gopkg.in/irc.v4"
)

// Reply routing: queries an attached IRC client sends (WHO, MODE #chan,
// NAMES, WHOIS…) get their replies sent to that client only, and kept out of
// the web interface and the other clients. Replies carry no label, so they
// are matched by numeric and target, oldest query first.

type route struct {
	d       *Down
	target  string          // folded; "" = don't check
	replies map[string]bool // numerics that belong to the query
	ends    map[string]bool // numerics that complete it
	ownEnd  bool            // errors don't end it: the query always sends its end numeric
	expires time.Time
}

func set(cmds ...string) map[string]bool {
	m := make(map[string]bool, len(cmds))
	for _, c := range cmds {
		m[c] = true
	}
	return m
}

var (
	whoisReplies  = set("311", "312", "313", "317", "319", "301", "307", "320", "330", "335", "338", "378", "379", "671", "276", "310", "344", "350", "569", "318")
	whowasReplies = set("314", "312", "330", "338", "406", "369")
	// errors that end any query about the same target
	routeErrors = set("401", "402", "403", "404", "406", "442", "467", "472", "476", "481", "482", "263")
	listModes   = map[byte][2]string{'b': {"367", "368"}, 'e': {"348", "349"}, 'I': {"346", "347"}}
)

// newRoute describes the replies a client query expects, or nil when the
// command isn't a query (its effects are shown to everyone as usual).
func (n *NetConn) newRoute(m *irc.Message) *route {
	p := m.Params
	arg := func(i int) string {
		if i < len(p) {
			return p[i]
		}
		return ""
	}
	r := &route{}
	switch m.Command {
	case "WHO":
		if arg(0) == "" {
			return nil
		}
		r.target, r.replies, r.ends = fold(arg(0)), set("352", "354", "315"), set("315")
	case "MODE":
		if !n.isChannel(arg(0)) {
			return nil
		}
		switch {
		case len(p) == 1: // current modes
			r.target, r.replies, r.ends = fold(arg(0)), set("324", "329"), set("324", "329") // not every ircd sends 329
		case len(p) == 2 && len(arg(1)) == 1 && listModes[arg(1)[0]][0] != "": // ban/except/invex list
			lm := listModes[arg(1)[0]]
			r.target, r.replies, r.ends = fold(arg(0)), set(lm[0], lm[1]), set(lm[1])
		case len(p) == 2 && len(strings.TrimLeft(arg(1), "+")) == 1 && strings.Trim(arg(1), "+beI") == "" && !strings.Contains(arg(1), "-"):
			// "+b" etc. without a mask is also a list query
			lm := listModes[strings.TrimLeft(arg(1), "+")[0]]
			if lm[0] == "" {
				return nil
			}
			r.target, r.replies, r.ends = fold(arg(0)), set(lm[0], lm[1]), set(lm[1])
		default:
			return nil
		}
	case "NAMES":
		if arg(0) == "" || strings.Contains(arg(0), ",") {
			return nil
		}
		r.target, r.replies, r.ends = fold(arg(0)), set("353", "366"), set("366")
	case "TOPIC":
		if len(p) != 1 {
			return nil
		}
		r.target, r.replies, r.ends = fold(arg(0)), set("331", "332", "333"), set("331", "332")
	case "WHOIS":
		nick := arg(len(p) - 1)
		if nick == "" || strings.Contains(nick, ",") {
			return nil
		}
		r.target, r.replies, r.ends, r.ownEnd = fold(nick), whoisReplies, set("318"), true
	case "WHOWAS":
		if arg(0) == "" {
			return nil
		}
		r.target, r.replies, r.ends, r.ownEnd = fold(arg(0)), whowasReplies, set("369"), true
	case "LIST":
		r.replies, r.ends = set("321", "322", "323"), set("323")
	case "USERHOST":
		r.replies, r.ends = set("302"), set("302")
	case "ISON":
		r.replies, r.ends = set("303"), set("303")
	// replies LoungeChat otherwise keeps from clients (they belong to its own
	// connection's registration)
	case "LUSERS":
		r.replies, r.ends = set("250", "251", "252", "253", "254", "255", "265", "266"), set("266")
	case "MOTD":
		r.replies, r.ends = set("375", "372", "376", "422"), set("376", "422")
	case "TIME":
		r.replies, r.ends = set("391"), set("391")
	case "LINKS":
		r.replies, r.ends = set("364", "365"), set("365")
	case "MAP":
		r.replies, r.ends = set("006", "015", "270", "007", "017"), set("007", "017")
	default:
		return nil
	}
	r.expires = time.Now().Add(60 * time.Second)
	return r
}

// replyTarget is the channel or nick a reply is about ("" = none to check).
func replyTarget(m *irc.Message) string {
	switch m.Command {
	case "353":
		return fold(m.Param(2))
	case "354", "321", "322", "323", "302", "303", "250", "251", "252", "253", "254", "255", "265", "266",
		"375", "372", "376", "422", "391", "364", "365", "006", "015", "270", "007", "017":
		return ""
	}
	return fold(m.Param(1))
}

// routeReply returns the client a reply belongs to, finishing its query on
// the end numeric. Called with n.mu held.
func (n *NetConn) routeReply(m *irc.Message) *Down {
	if len(n.routes) == 0 || (m.Command == "354" && m.Param(1) == whoToken) {
		return nil // LoungeChat's own WHOX (bot flags, hosts)
	}
	if m.Command == "315" && n.whoQ[fold(m.Param(1))] {
		return nil // the end of that WHOX: ours, not an attached client's
	}
	now := time.Now()
	live := n.routes[:0]
	for _, r := range n.routes {
		if now.Before(r.expires) {
			select {
			case <-r.d.closed:
			default:
				live = append(live, r)
			}
		}
	}
	n.routes = live
	tgt := replyTarget(m)
	for i, r := range n.routes {
		isErr := routeErrors[m.Command]
		if !r.replies[m.Command] && !isErr {
			continue
		}
		if r.target != "" && tgt != "" && tgt != r.target {
			continue
		}
		if isErr && (r.target == "" || tgt != r.target) {
			continue
		}
		if r.ends[m.Command] || isErr && !r.ownEnd {
			n.routes = append(n.routes[:i:i], n.routes[i+1:]...)
			if follow := map[string]string{"324": "329", "332": "333"}[m.Command]; follow != "" {
				// 329 (creation time) / 333 (set by) may follow; not every ircd sends them
				n.routes = append(n.routes, &route{d: r.d, target: r.target, replies: set(follow), ends: set(follow),
					expires: now.Add(5 * time.Second)})
			}
		}
		return r.d
	}
	return nil
}

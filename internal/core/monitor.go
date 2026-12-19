package core

import (
	"slices"
	"strconv"
	"strings"

	"gopkg.in/irc.v4"
)

// MONITOR: the network tells when someone comes online or goes offline, and
// with extended-monitor also about their away state, account, host and real
// name without a shared channel. There's one list per connection, shared by
// the private conversations, the nick we're waiting to get back, and the
// lists of the attached clients.

// syncMonitor brings the network's list up to date. Caller holds n.mu.
func (n *NetConn) syncMonitor() {
	if !n.connected || !n.monitor {
		return
	}
	want, names := map[string]bool{}, []string{}
	add := func(nick string) {
		k := fold(nick)
		if !monitorable(nick) || want[k] || n.monLimit > 0 && len(names) >= n.monLimit {
			return
		}
		want[k] = true
		names = append(names, nick)
	}
	if !n.keepOff && fold(n.nick) != fold(n.cfg.Nick) {
		add(n.cfg.Nick)
	}
	var apps []string
	for d := range n.downs {
		for _, nick := range d.mon {
			apps = append(apps, nick)
		}
	}
	slices.Sort(apps)
	var queries []*bufState
	for _, b := range n.buffers {
		if b.Kind == "query" {
			queries = append(queries, b)
		}
	}
	slices.SortFunc(queries, func(a, b *bufState) int { return int(b.ID - a.ID) }) // the newest, if not all fit
	for _, nick := range apps {
		add(nick)
	}
	for _, b := range queries {
		add(b.Name)
	}
	var gone, fresh []string
	for k := range n.monitoring {
		if !want[k] {
			gone = append(gone, k)
			delete(n.monitoring, k)
		}
	}
	if n.monitoring == nil {
		n.monitoring = map[string]string{}
	}
	for _, nick := range names {
		if _, ok := n.monitoring[fold(nick)]; !ok {
			n.monitoring[fold(nick)] = ""
			fresh = append(fresh, nick)
		}
	}
	slices.Sort(gone)
	for _, l := range nickLists(gone) {
		n.conn.Write("MONITOR - " + l)
	}
	for _, l := range nickLists(fresh) {
		n.conn.Write("MONITOR + " + l)
	}
}

func monitorable(nick string) bool {
	return nick != "" && len(nick) <= 64 && !strings.ContainsAny(nick, " ,:!@*#&.")
}

// nickLists joins nicks with commas, as many as fit on a line.
func nickLists(nicks []string) []string {
	var out []string
	cur := ""
	for _, x := range nicks {
		if cur != "" && len(cur)+len(x) > 350 {
			out = append(out, cur)
			cur = ""
		}
		if cur != "" {
			cur += ","
		}
		cur += x
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// monitorLine handles RPL_MONONLINE (730) and RPL_MONOFFLINE (731); false =
// not about anyone on our list (somebody typed a MONITOR of their own).
// Caller holds n.mu.
func (n *NetConn) monitorLine(m *irc.Message) bool {
	ours := false
	state := "on"
	if m.Command == "731" {
		state = "off"
	}
	for _, who := range strings.Split(m.Trailing(), ",") {
		p := irc.ParsePrefix(who)
		k := fold(p.Name)
		if _, ok := n.monitoring[k]; !ok {
			continue
		}
		ours = true
		n.monitoring[k] = state
		if state == "off" {
			delete(n.away, k)
		} else {
			n.noteHost(p)
		}
		n.sendPresence(k)
		for d := range n.downs {
			if _, ok := d.mon[k]; ok {
				d.sendRaw((&irc.Message{Prefix: m.Prefix, Command: m.Command, Params: []string{n.nick, who}}).String())
			}
		}
		if state == "off" && !n.keepOff && k == fold(n.cfg.Nick) && fold(n.nick) != k {
			n.conn.Writef("NICK %s", n.cfg.Nick) // our nick is free
		}
	}
	return ours
}

// presence is a conversation's "online", "away" or "offline" ("" = the
// network doesn't say). Caller holds n.mu.
func (n *NetConn) presence(b *bufState) string {
	if b.Kind != "query" || !n.connected {
		return ""
	}
	k := fold(b.Name)
	switch state := n.monitoring[k]; {
	case state == "off":
		return "offline"
	case state == "on" && n.away[k]:
		return "away"
	case state == "on":
		return "online"
	}
	return ""
}

// sendPresence tells the browsers about the conversation with k. Caller holds n.mu.
func (n *NetConn) sendPresence(k string) {
	if b := n.buffers[k]; b != nil && b.Kind == "query" {
		n.u.broadcast(Event{Type: "presence", NetworkID: n.cfg.ID, BufferID: b.ID, Topic: n.presence(b)})
	}
}

// monitorCmd is MONITOR from an attached client: it gets a list of its own.
// false = the network has no MONITOR, let it answer.
func (d *Down) monitorCmd(m *irc.Message) bool {
	n := d.n
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.monitor {
		return false
	}
	srv := n.servName
	if srv == "" {
		srv = listenerName
	}
	numeric := func(code string, params ...string) { // not d.numeric: it locks n.mu
		last := len(params) - 1
		d.send(":%s %s %s", srv, code, strings.Join(append(append([]string{d.curNick()}, params[:last]...), ":"+params[last]), " "))
	}
	var on, off []string
	status := func(k, nick string) {
		switch n.monitoring[k] {
		case "on":
			if uh := n.hosts[k]; uh != "" {
				nick += "!" + uh
			}
			on = append(on, nick)
		case "off":
			off = append(off, nick)
		}
	}
	reply := func(code string, nicks []string) {
		slices.Sort(nicks)
		for _, l := range nickLists(nicks) {
			numeric(code, l)
		}
	}
	targets := strings.Split(m.Param(1), ",")
	switch strings.ToUpper(m.Param(0)) {
	case "+":
		if d.mon == nil {
			d.mon = map[string]string{}
		}
		var fresh, full []string
		for _, nick := range targets {
			k := fold(nick)
			if _, ok := d.mon[k]; ok || !monitorable(nick) {
				continue
			}
			if len(d.mon) >= 1000 {
				full = append(full, nick)
				continue
			}
			d.mon[k] = nick
			status(k, nick) // known already: the network won't say it again
			fresh = append(fresh, nick)
		}
		n.syncMonitor()
		for _, nick := range fresh {
			if _, ok := n.monitoring[fold(nick)]; !ok { // the network's limit
				delete(d.mon, fold(nick))
				full = append(full, nick)
			}
		}
		for _, l := range nickLists(full) {
			numeric("734", strconv.Itoa(n.monLimit), l, "Monitor list is full.")
		}
	case "-":
		for _, nick := range targets {
			delete(d.mon, fold(nick))
		}
		n.syncMonitor()
	case "C":
		d.mon = nil
		n.syncMonitor()
	case "L":
		var l []string
		for _, nick := range d.mon {
			l = append(l, nick)
		}
		reply("732", l)
		numeric("733", "End of MONITOR list")
	case "S":
		for k, nick := range d.mon {
			status(k, nick)
		}
	}
	reply("730", on)
	reply("731", off)
	return true
}

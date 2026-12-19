package core

import (
	"slices"
	"strconv"
	"strings"
)

// ISUPPORT (005), with IRCv3 draft/extended-isupport: the network may change
// or take back ("-NAME") what it announced at any time, and attached clients
// may ask for the list, also before they're registered.

const extISupport = "draft/extended-isupport"

// noteISupport keeps the network's current tokens, for attached clients.
// Caller holds n.mu.
func (n *NetConn) noteISupport(toks []string) {
	for _, tok := range toks {
		k, _, _ := strings.Cut(tok, "=")
		name := strings.TrimPrefix(k, "-")
		n.isupport = slices.DeleteFunc(n.isupport, func(t string) bool { x, _, _ := strings.Cut(t, "="); return x == name })
		if name == k && len(n.isupport) < 200 {
			n.isupport = append(n.isupport, tok)
		}
		if name == k {
			if name == "UTF8ONLY" && !n.utf8Only {
				n.setUTF8Only(true)
				if n.cfg.EncodeOut {
					n.addMsg(n.buffers["*"], msgL("status", "This network only accepts UTF-8: your messages are sent in it, not in the encoding chosen in the network's settings."))
				}
			}
			continue
		}
		switch name { // taken back
		case "UTF8ONLY":
			n.setUTF8Only(false)
		case "BOT":
			n.botMode = 0
		case "CHATHISTORY":
			n.chLimit = 0
		case "MONITOR":
			n.monitor, n.monLimit, n.monitoring = false, 0, nil
		case "WHOX":
			n.whox = false
		case "CLIENTTAGDENY":
			n.tagDeny = ""
		}
	}
}

// downTokens drops what LoungeChat answers itself and announces its own.
func downTokens(toks []string) []string {
	return slices.DeleteFunc(slices.Clone(toks), func(t string) bool {
		k, _, _ := strings.Cut(strings.TrimPrefix(t, "-"), "=")
		return k == "CHATHISTORY" || k == "MSGREFTYPES" || k == "UTF8ONLY"
	})
}

// allTokens is the whole list for a client on this network. Caller holds n.mu.
func (n *NetConn) allTokens() []string {
	return append(downTokens(n.isupport), "BOUNCER_NETID="+strconv.FormatInt(n.cfg.ID, 10), "CHATHISTORY="+strconv.Itoa(downHistoryMax), "MSGREFTYPES=timestamp,msgid", "UTF8ONLY")
}

// controlTokens is the list for a connection without a network.
var controlTokens = []string{"CASEMAPPING=ascii", "BOUNCER_NETID=", "UTF8ONLY"}

// sendISupport sends tokens as 005 lines, in a batch to clients with
// draft/extended-isupport.
func (d *Down) sendISupport(srv string, toks []string) {
	if len(toks) == 0 {
		return
	}
	tag, ref := "", ""
	if d.hasCap(extISupport) && d.hasCap("batch") {
		d.mu.Lock()
		d.isSeq++
		ref = "is" + strconv.Itoa(d.isSeq)
		d.mu.Unlock()
		tag = "@batch=" + ref + " "
		d.send(":%s BATCH +%s draft/isupport", srv, ref)
	}
	for part := range slices.Chunk(toks, 12) {
		d.send("%s:%s 005 %s %s :are supported by this server", tag, srv, d.curNick(), strings.Join(part, " "))
	}
	if ref != "" {
		d.send(":%s BATCH -%s", srv, ref)
	}
}

// isupportCmd answers ISUPPORT, before registration with what's known then.
func (d *Down) isupportCmd() {
	n := d.net()
	if n == nil && d.authed && d.u != nil && d.netName != "" {
		n = d.u.findNet(d.netName)
	}
	if n == nil {
		d.sendISupport(listenerName, controlTokens)
		return
	}
	n.mu.Lock()
	toks, srv := n.allTokens(), n.servName
	n.mu.Unlock()
	if srv == "" {
		srv = listenerName
	}
	d.sendISupport(srv, toks)
}

package core

import (
	"strconv"
	"strings"
	"time"
)

// soju.im/bouncer-networks and -notify: the user's networks, for IRC apps.
// https://codeberg.org/emersion/soju/src/branch/master/doc/ext/bouncer-networks.md

const netsNotify = "soju.im/bouncer-networks-notify"

type netAttr struct{ key, val string }

// netEntry is one network as an app sees it.
type netEntry struct {
	id    int64
	attrs []netAttr
}

func attrString(attrs []netAttr) string {
	var l []string
	for _, a := range attrs {
		l = append(l, a.key+"="+escTag(a.val))
	}
	return strings.Join(l, ";")
}

func (n *NetConn) entry() netEntry {
	n.mu.Lock()
	defer n.mu.Unlock()
	state := "disconnected"
	if n.connected {
		state = "connected"
	} else if n.active {
		state = "connecting"
	}
	tls := "0"
	if n.cfg.TLS {
		tls = "1"
	}
	return netEntry{n.cfg.ID, []netAttr{{"name", n.cfg.Name}, {"host", n.cfg.Host}, {"port", strconv.Itoa(n.cfg.Port)},
		{"tls", tls}, {"nickname", n.cfg.Nick}, {"state", state}}}
}

func (u *UserState) netEntries() []netEntry {
	var l []netEntry
	for _, n := range u.netList() {
		l = append(l, n.entry())
	}
	return l
}

func (d *Down) sendNets(l []netEntry) {
	srv, ref := d.servName(), strconv.FormatInt(time.Now().UnixNano(), 36)
	d.send(":%s BATCH +%s soju.im/bouncer-networks", srv, ref)
	for _, e := range l {
		d.send("@batch=%s :%s BOUNCER NETWORK %d %s", ref, srv, e.id, attrString(e.attrs))
	}
	d.send(":%s BATCH -%s", srv, ref)
}

// syncNets tells an app with the notify capability what changed in the
// network list since it was last told: only the changed attributes, or "*"
// for a network that's gone. With start (logged in, or just asked for the
// capability) it gets the whole list first. Never call it with n.mu held.
func (d *Down) syncNets(start bool) {
	d.netsMu.Lock()
	defer d.netsMu.Unlock()
	if !d.hasCap(netsNotify) {
		d.nets = nil
		return
	}
	if d.nets == nil && !start {
		return // its first list is still to come
	}
	cur := d.u.netEntries()
	old := d.nets
	d.nets = make(map[int64][]netAttr, len(cur))
	for _, e := range cur {
		d.nets[e.id] = e.attrs
	}
	if old == nil {
		d.sendNets(cur)
		return
	}
	srv := d.servName()
	for _, e := range cur {
		diff := e.attrs
		if was, ok := old[e.id]; ok {
			diff = nil
			for i, a := range e.attrs { // always the same keys in the same order
				if was[i] != a {
					diff = append(diff, a)
				}
			}
		}
		if len(diff) > 0 {
			d.send(":%s BOUNCER NETWORK %d %s", srv, e.id, attrString(diff))
		}
	}
	for id := range old {
		if _, ok := d.nets[id]; !ok {
			d.send(":%s BOUNCER NETWORK %d *", srv, id)
		}
	}
}

// netsChanged has the user's apps told about a change in their networks.
// It may be called with n.mu held, so the work is done elsewhere; changes
// right after each other are told as one.
func (u *UserState) netsChanged() {
	if u.netsDirty.Swap(true) {
		return
	}
	go func() {
		u.netsDirty.Store(false) // before reading: a later change starts another round
		u.mu.Lock()
		downs := make([]*Down, 0, len(u.downs))
		for d := range u.downs {
			downs = append(downs, d)
		}
		u.mu.Unlock()
		for _, d := range downs {
			d.syncNets(false)
		}
	}()
}

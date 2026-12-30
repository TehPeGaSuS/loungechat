package core

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"loungechat/internal/store"
)

// *bouncer's network commands. They go through the same functions as the
// web interface, so the lock, the limit and the admin's blocks apply.

var networkHelp = []string{
	"network list",
	"network connect [network]",
	"network disconnect [network]",
	"network add <name> <host>[/port] [nick] [-notls]",
	"network del <network>",
	"network set [network] host|port|tls|name <value>",
}

const delCodeFor = 5 * time.Minute

func (d *Down) networkCmd(sub string, f []string) error {
	switch sub {
	case "list":
		return d.networkList()
	case "connect", "disconnect":
		if len(f) > 1 {
			return errors.New("usage: network " + sub + " [network]")
		}
		n, err := d.cmdNet(strings.Join(f, ""))
		if err != nil {
			return err
		}
		if sub == "connect" {
			return d.networkConnect(n)
		}
		name := n.name()
		if !n.running() {
			n.setEnabled(false)
			d.say("%s isn't connected", name)
			return nil
		}
		d.say("Disconnecting from %s. It stays off until: network connect", name)
		return n.command(nil, "disconnect", "")
	case "add":
		return d.networkAdd(f)
	case "del":
		return d.networkDel(f)
	case "set":
		return d.networkSet(f)
	}
	for _, l := range networkHelp {
		d.say("%s", l)
	}
	return nil
}

func (n *NetConn) name() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return oneLine(n.cfg.Name)
}

func (d *Down) networkList() error {
	nets := d.u.netList()
	if len(nets) == 0 {
		d.say("No networks yet. Add one with: %s", networkHelp[3])
	}
	for _, n := range nets {
		n.mu.Lock()
		c, state := *n.cfg, "disconnected"
		switch {
		case n.active && !c.Enabled:
			state = "disconnecting"
		case n.connected:
			state = "connected as " + n.nick
		case n.active:
			state = "connecting"
		}
		n.mu.Unlock()
		d.say("%s: %s (%s)", oneLine(c.Name), state, serverText(&c))
	}
	return nil
}

// serverText is a network's server as text: host/port, and whether it has no
// TLS.
func serverText(c *store.Network) string {
	if isWebSocketURL(c.Host) {
		return wsWithPort(c.Host, c.Port)
	}
	s := c.Host + "/" + strconv.Itoa(c.Port)
	if !c.TLS {
		s += ", no TLS"
	}
	return s
}

func portNumber(s string) (int, error) {
	p, err := strconv.ParseUint(s, 10, 16)
	if err != nil || p == 0 {
		return 0, errors.New("the port is a number from 1 to 65535")
	}
	return int(p), nil
}

// hostPort reads host[/port] or a WebSocket address into cfg. Without a
// port, a WebSocket has its own usual one (0) and a plain host keeps cfg's.
func hostPort(cfg *store.Network, s string) error {
	if strings.Contains(s, "://") {
		cfg.Host, cfg.Port = s, 0
		return nil
	}
	host, port, ok := strings.Cut(s, "/")
	if ok {
		p, err := portNumber(port)
		if err != nil {
			return err
		}
		cfg.Port = p
	} else if cfg.Port == 0 || isWebSocketURL(cfg.Host) {
		if cfg.Port = 6697; !cfg.TLS {
			cfg.Port = 6667
		}
	}
	cfg.Host = host
	return nil
}

// networkSet changes a network's server or name.
func (d *Down) networkSet(f []string) error {
	field := func(s string) bool {
		return slices.Contains([]string{"host", "port", "tls", "name"}, strings.ToLower(s))
	}
	name := ""
	if len(f) > 0 && !field(f[0]) {
		name, f = f[0], f[1:]
	}
	if len(f) < 2 || !field(f[0]) || len(f) > 2 && !strings.EqualFold(f[0], "name") {
		return errors.New("usage: " + networkHelp[5])
	}
	n, err := d.cmdNet(name)
	if err != nil {
		return err
	}
	if d.m.cfg.Now().Networks.Lock {
		return errors.New("the admin decides the networks and their servers here")
	}
	v := strings.Join(f[1:], " ")
	n.mu.Lock()
	c := *n.cfg
	n.mu.Unlock()
	switch strings.ToLower(f[0]) {
	case "host":
		err = hostPort(&c, v)
	case "port":
		c.Port, err = portNumber(v)
	case "tls":
		if isWebSocketURL(c.Host) {
			return errors.New("wss:// has TLS and ws:// doesn't: change the host")
		}
		switch strings.ToLower(v) { // with the usual port for it, as in the web form
		case "on":
			if c.TLS = true; c.Port == 6667 {
				c.Port = 6697
			}
		case "off":
			if c.TLS = false; c.Port == 6697 {
				c.Port = 6667
			}
		default:
			err = errors.New("say on or off after tls")
		}
	case "name":
		if o := d.u.netNamed(v); o != nil && o != n {
			err = errors.New("you already have a network called " + v)
		}
		if err == nil {
			return d.netEdit(n, "{name} is now called "+oneLine(v), func(x *store.Network) { x.Name = v })
		}
	}
	if err != nil {
		return err
	}
	return d.netEdit(n, "{name} is now at "+serverText(&c), func(x *store.Network) { x.Host, x.Port, x.TLS = c.Host, c.Port, c.TLS })
}

func (d *Down) networkConnect(n *NetConn) error {
	n.mu.Lock()
	stopping := !n.cfg.Enabled
	n.mu.Unlock()
	if stopping { // a disconnect may still be on its way: let it finish
		n.stop(d.u.quitReason("{name}"))
	}
	n.mu.Lock()
	cfg, connected := *n.cfg, n.connected
	n.mu.Unlock()
	switch {
	case connected:
		d.say("Already connected to %s", oneLine(cfg.Name))
		return nil
	case n.running():
		d.say("Already connecting to %s", oneLine(cfg.Name))
		return nil
	}
	if err := d.u.m.applyLock(&cfg); err != nil { // start only says it in the server tab
		return err
	}
	d.say("Connecting to %s", oneLine(cfg.Name))
	return n.command(nil, "connect", "")
}

// clientIP is the user's address for WEBIRC: the app's, or the last known
// one when it comes through something on this computer.
func (d *Down) clientIP() string {
	if ip, err := netip.ParseAddr(d.ip); err == nil && !ip.Unmap().IsLoopback() {
		return d.ip
	}
	return d.u.LastIP()
}

func (d *Down) networkAdd(f []string) error {
	cfg := store.Network{TLS: true}
	var w []string
	for _, x := range f {
		if strings.EqualFold(x, "-notls") {
			cfg.TLS = false
		} else {
			w = append(w, x)
		}
	}
	locked := d.m.cfg.Now().Networks.Lock // the admin's list has the host
	if len(w) == 0 || len(w) > 3 || len(w) == 1 && !locked {
		return errors.New("usage: " + networkHelp[3])
	}
	cfg.Name = w[0]
	if d.u.netNamed(cfg.Name) != nil {
		return fmt.Errorf("you already have a network called %s", cfg.Name)
	}
	if len(w) > 1 {
		if err := hostPort(&cfg, w[1]); err != nil {
			return err
		}
	}
	if len(w) > 2 {
		cfg.Nick = w[2]
	}
	if err := d.u.AddNetwork(&cfg, d.clientIP()); err != nil {
		return err
	}
	d.say("Added %s, connecting to %s", oneLine(cfg.Name), cfg.Host)
	return nil
}

// networkDel deletes a network in two steps: its history goes too, and a
// slip of the keyboard shouldn't cost years of it.
func (d *Down) networkDel(f []string) error {
	if len(f) == 0 || len(f) > 2 {
		return errors.New("usage: " + networkHelp[4])
	}
	n, err := d.cmdNet(f[0])
	if err != nil {
		return err
	}
	n.mu.Lock()
	id, name, bufs := n.cfg.ID, oneLine(n.cfg.Name), 0
	for _, b := range n.buffers {
		if b.Kind != "server" {
			bufs++
		}
	}
	n.mu.Unlock()
	if len(f) == 2 {
		ok := d.delCode != "" && f[1] == d.delCode && d.delNet == id && time.Now().Before(d.delUntil)
		d.delCode = "" // one try: a wrong one needs a new code
		if !ok {
			return fmt.Errorf("that code isn't valid; nothing was deleted. For a new one: network del %s", f[0])
		}
		d.say("Deleting %s", name) // before: this connection may be on it
		if err := d.u.RemoveNetwork(id); err != nil {
			return err
		}
		if d.net() != n {
			d.say("Deleted %s", name)
		}
		return nil
	}
	c, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		return err
	}
	d.delCode, d.delNet, d.delUntil = strconv.FormatInt(c.Int64()+1000, 10), id, time.Now().Add(delCodeFor)
	what := "its history"
	if d.m.textlog.Load() != nil {
		what = "its history and text logs"
	}
	d.say("This deletes %s with %s for good (channels and conversations: %d). It can't be undone.", name, what, bufs)
	d.say("To do it, within 5 minutes: network del %s %s", f[0], d.delCode)
	return nil
}

package core

import (
	"crypto/tls"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"loungechat/internal/store"
)

// *bouncer's identity commands: who you are on a network. Passwords are
// never shown, logged or echoed (see hideSecrets).

var identityHelp = []string{
	"identity show [network]",
	"identity set [network] nick|username|realname <value>",
	"identity sasl [network] <account> <password>, or off",
	"identity nickserv [network] <password>, or off",
	"identity cert [network] new|off",
}

const secretNote = "Your app may show and log the passwords you type here. A certificate (identity cert) needs none."

// hideSecrets is a command as it's echoed to the app, without passwords.
func hideSecrets(text string) string {
	f := strings.Fields(text)
	known := func(w string, l ...string) bool { return slices.Contains(l, strings.ToLower(w)) }
	switch {
	case len(f) < 2 || known(f[0], "help", "history", "clients", "channels", "ignore", "network"):
		return text
	case !known(f[0], "identity"): // a slip, maybe with a password in it
		return f[0] + " ***"
	case known(f[1], "show", "set", "cert"):
		return text
	case known(f[1], "sasl", "nickserv") && len(f) > 2:
		return f[0] + " " + f[1] + " ***"
	case known(f[1], "sasl", "nickserv"):
		return text
	}
	return f[0] + " ***"
}

// private: nobody between the app and LoungeChat can read along.
func (d *Down) private() bool {
	if _, ok := d.conn.(*tls.Conn); ok {
		return true
	}
	ip, err := netip.ParseAddr(d.ip)
	return err == nil && ip.Unmap().IsLoopback()
}

func (d *Down) identityCmd(sub string, f []string) error {
	// optNet takes the network off f when there are more words than needed
	optNet := func(need int) (*NetConn, error) {
		name := ""
		if len(f) > need {
			name, f = f[0], f[1:]
			if d.u.findNet(name) == nil {
				return nil, errors.New("no such network") // not its name: it may be half a password
			}
		}
		return d.cmdNet(name)
	}
	usage := func(i int) error { return errors.New("usage: " + identityHelp[i]) }
	switch sub {
	case "show":
		if len(f) > 1 {
			return usage(0)
		}
		n, err := optNet(0)
		if err != nil {
			return err
		}
		d.identityShow(n)
		return nil
	case "set":
		need := len(f)
		if need > 0 && !identityField(f[0]) {
			need-- // the first word is the network
		}
		if need < 2 || !identityField(f[len(f)-need]) {
			return usage(1)
		}
		n, err := optNet(need)
		if err != nil {
			return err
		}
		return d.identitySet(n, strings.ToLower(f[0]), f[1:])
	case "sasl":
		off := len(f) > 0 && len(f) < 3 && strings.EqualFold(f[len(f)-1], "off")
		if off {
			n, err := optNet(1)
			if err != nil {
				return err
			}
			return d.netEdit(n, "SASL is off for {name}", func(c *store.Network) { c.SASLUser = "" })
		}
		if len(f) != 2 && len(f) != 3 {
			return usage(2)
		}
		if len(f) == 2 && d.u.netNamed(f[0]) != nil {
			return forgotten(f[0], "an account and a password")
		}
		if !d.private() {
			return errNotPrivate
		}
		n, err := optNet(2)
		if err != nil {
			return err
		}
		return d.netEdit(n, "SASL account and password saved for {name}", func(c *store.Network) { c.SASLUser, c.SASLPass = f[0], f[1] })
	case "nickserv":
		if len(f) != 1 && len(f) != 2 {
			return usage(3)
		}
		off := strings.EqualFold(f[len(f)-1], "off")
		if len(f) == 1 && d.u.netNamed(f[0]) != nil {
			return forgotten(f[0], "a password")
		}
		if !off && !d.private() {
			return errNotPrivate
		}
		n, err := optNet(1)
		if err != nil {
			return err
		}
		if off {
			return d.netEdit(n, "NickServ password removed for {name}", func(c *store.Network) { c.ServicesPass = "\x00clear" })
		}
		return d.netEdit(n, "NickServ password saved for {name}", func(c *store.Network) { c.ServicesPass = f[0] })
	case "cert":
		if len(f) != 1 && len(f) != 2 {
			return usage(4)
		}
		n, err := optNet(1)
		if err != nil {
			return err
		}
		return d.identityCert(n, strings.ToLower(f[0]))
	}
	for _, l := range append(identityHelp[:len(identityHelp):len(identityHelp)], secretNote) {
		d.say("%s", l)
	}
	return nil
}

var errNotPrivate = errors.New("this connection has no TLS, so the password could be read on the way. Connect with TLS, or use the web interface")

// forgotten: the network was named but not what to save, which would
// otherwise be taken for the account or password itself.
func forgotten(name, what string) error {
	return errors.New(oneLine(name) + " is one of your networks: after it, give " + what + ", or off")
}

func identityField(s string) bool {
	return strings.EqualFold(s, "nick") || strings.EqualFold(s, "username") || strings.EqualFold(s, "realname")
}

func (d *Down) identityShow(n *NetConn) {
	n.mu.Lock()
	c := *n.cfg
	n.mu.Unlock()
	set := func(s string) string {
		if s == "" {
			return "not set"
		}
		return "set"
	}
	d.say("%s: nick %s, username %s, real name %s", oneLine(c.Name), c.Nick, c.Username, c.Realname)
	if c.SASLUser == "" {
		d.say("SASL: off")
	} else {
		d.say("SASL: account %s, password %s", c.SASLUser, set(c.SASLPass))
	}
	d.say("NickServ password: %s", set(c.ServicesPass))
	if fp, _ := certFingerprints(c.ClientCert); fp != "" {
		d.say("Certificate, SHA-256: %s", fp)
	} else {
		d.say("Certificate: none")
	}
}

func (d *Down) identitySet(n *NetConn, field string, value []string) error {
	v := strings.Join(value, " ")
	if field != "realname" && len(value) != 1 {
		return errors.New("a " + field + " can't have spaces")
	}
	if field == "nick" && (n.isChannel(v) || strings.ContainsAny(v, "!@*?,:.$") || v[0] >= '0' && v[0] <= '9' || v[0] == '-') {
		return errors.New("that isn't a valid nick")
	}
	return d.netEdit(n, strings.ToUpper(field[:1])+field[1:]+" saved for {name}", func(c *store.Network) {
		switch field {
		case "nick":
			c.Nick = v
		case "username":
			c.Username = v
		case "realname":
			c.Realname = v
		}
	})
}

// netEdit changes the network's settings as the web form does, and
// says when they take effect.
func (d *Down) netEdit(n *NetConn, done string, change func(*store.Network)) error {
	n.mu.Lock()
	c := *n.cfg
	n.mu.Unlock()
	old := c
	c.ServerPass, c.SASLPass, c.ServicesPass = "", "", "" // empty = keep
	change(&c)
	before := n.runID()
	if err := d.u.EditNetwork(&c); err != nil {
		return err
	}
	after := n.runID()
	s := strings.ReplaceAll(done, "{name}", oneLine(old.Name)) + "."
	switch {
	case after != nil && after != before:
		s += " Reconnecting to use it."
	case after != nil && (c.SASLPass != "" || c.ServicesPass != "" && c.ServicesPass != "\x00clear"): // the passwords, only sent when connecting
		s += " Used from the next connection."
	}
	d.say("%s", s)
	return nil
}

// runID tells one connection run from the next (nil = not running).
func (n *NetConn) runID() chan struct{} {
	n.life.Lock()
	defer n.life.Unlock()
	if n.cancel == nil {
		return nil
	}
	return n.done
}

func (d *Down) identityCert(n *NetConn, what string) error {
	n.mu.Lock()
	id, name, has := n.cfg.ID, oneLine(n.cfg.Name), n.cfg.ClientCert != ""
	n.mu.Unlock()
	again := ""
	if n.running() {
		again = " Reconnecting to use it."
	}
	switch {
	case what == "new" && has: // its fingerprint may be the only way in
		return errors.New(name + " already has a certificate. To replace it, first: identity cert off")
	case what == "new":
		if err := d.u.SetClientCert(id, "", true); err != nil {
			return err
		}
		n.mu.Lock()
		fp, fp512 := certFingerprints(n.cfg.ClientCert)
		n.mu.Unlock()
		d.say("Certificate made for %s.%s", name, again)
		d.say("SHA-256: %s", fp)
		d.say("SHA-512: %s", fp512)
		d.say("Add the one your network uses while you're logged in, usually with: /ns cert add <fingerprint>")
	case what == "off" && !has:
		d.say("%s has no certificate", name)
	case what == "off":
		if err := d.u.SetClientCert(id, "", false); err != nil {
			return err
		}
		if again != "" {
			again = " Reconnecting without it."
		}
		d.say("Certificate removed for %s.%s", name, again)
	default:
		return errors.New("usage: " + identityHelp[4])
	}
	return nil
}

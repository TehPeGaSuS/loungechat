package core

import (
	"bytes"
	"strings"
)

// Raw log: the IRC lines of one network as they cross the wire, for
// debugging. Nothing is stored; lines only go to the browser windows that
// have the raw log of that network open (SetRaw), and secrets are hidden.

// rawTap wraps a connection and copies every complete line to n.rawLine
// while someone is watching.
type rawTap struct {
	transport
	n *NetConn
}

func (t rawTap) Read(p []byte) (int, error) {
	k, err := t.transport.Read(p)
	if k > 0 {
		t.n.rawRead(p[:k])
	}
	return k, err
}

func (t rawTap) Write(p []byte) (int, error) {
	if t.n.rawSubs.Load() > 0 {
		for _, l := range strings.Split(string(p), "\n") {
			if l = strings.TrimRight(l, "\r"); l != "" {
				t.n.rawLine(true, l)
			}
		}
	}
	return t.transport.Write(p)
}

// rawRead collects inbound bytes into lines (reader goroutine only). The
// partial line is kept even with nobody watching, so a window opened
// mid-line doesn't get a fragment.
func (n *NetConn) rawRead(p []byte) {
	watching := n.rawSubs.Load() > 0
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if len(n.rawIn)+len(p) <= 16*1024 {
				n.rawIn = append(n.rawIn, p...)
			}
			return
		}
		if watching {
			l := strings.TrimRight(string(append(n.rawIn, p[:i]...)), "\r")
			if l != "" {
				n.rawLine(false, l)
			}
		}
		n.rawIn, p = n.rawIn[:0], p[i+1:]
	}
}

func (n *NetConn) rawLine(out bool, line string) {
	n.u.sendRaw(Event{Type: "raw", NetworkID: n.cfg.ID, Out: out, Line: redactRaw(strings.ToValidUTF8(line, "�"))})
}

// SetRaw opens (on) or closes the raw log of a network in one window.
func (u *UserState) SetRaw(c *Client, networkID int64, on bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := u.networks[networkID]
	if n == nil {
		return
	}
	if _, live := u.clients[c]; !live {
		return
	}
	if u.rawSubs == nil {
		u.rawSubs = map[*Client]map[int64]bool{}
	}
	nets := u.rawSubs[c]
	if on == nets[networkID] {
		return
	}
	if on {
		if nets == nil {
			nets = map[int64]bool{}
			u.rawSubs[c] = nets
		}
		nets[networkID] = true
		n.rawSubs.Add(1)
		return
	}
	delete(nets, networkID)
	n.rawSubs.Add(-1)
}

// dropRaw closes every raw log of a window that went away. Caller holds u.mu.
func (u *UserState) dropRaw(c *Client) {
	for id := range u.rawSubs[c] {
		if n := u.networks[id]; n != nil {
			n.rawSubs.Add(-1)
		}
	}
	delete(u.rawSubs, c)
}

// sendRaw gives a raw line to the windows watching its network. A window
// that can't keep up loses lines rather than its connection.
func (u *UserState) sendRaw(ev Event) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for c, nets := range u.rawSubs {
		if nets[ev.NetworkID] {
			select {
			case c.C <- ev:
			default:
			}
		}
	}
}

// saslMechs are AUTHENTICATE arguments that aren't secrets.
var saslMechs = map[string]bool{"+": true, "*": true, "PLAIN": true, "EXTERNAL": true, "SCRAM-SHA-1": true, "SCRAM-SHA-256": true, "SCRAM-SHA-512": true}

// serviceSecrets are the services commands whose arguments are passwords.
var serviceSecrets = map[string]bool{"IDENTIFY": true, "ID": true, "LOGIN": true, "REGISTER": true, "GHOST": true, "RECOVER": true, "RELEASE": true, "GROUP": true, "SETPASS": true, "RESETPASS": true, "CONFIRM": true}

// redactRaw hides passwords in a raw line: PASS, WEBIRC, OPER, AUTHENTICATE
// payloads, and services commands like "NS IDENTIFY" or "PRIVMSG NickServ
// :REGISTER" (also when the server echoes them back).
func redactRaw(line string) string {
	rest := line
	head := ""
	for _, lead := range []byte{'@', ':'} { // tags, then source
		if strings.HasPrefix(rest, string(lead)) {
			i := strings.IndexByte(rest, ' ')
			if i < 0 {
				return line
			}
			head += rest[:i+1]
			rest = strings.TrimLeft(rest[i+1:], " ")
		}
	}
	f := strings.Fields(rest)
	if len(f) < 2 {
		return line
	}
	cmd := strings.ToUpper(f[0])
	keep := func(k int) string { // the first k words, then ***
		return head + strings.Join(f[:k], " ") + " ***"
	}
	switch cmd {
	case "PASS":
		return keep(1)
	case "WEBIRC":
		return head + "WEBIRC *** " + strings.Join(f[2:], " ")
	case "OPER":
		if len(f) > 2 {
			return keep(2)
		}
	case "REGISTER", "VERIFY": // account-registration: the password and email, the code
		if len(f) > 2 && f[1] != "SUCCESS" && f[1] != "VERIFICATION_REQUIRED" {
			return keep(2)
		}
	case "AUTHENTICATE":
		if !saslMechs[strings.ToUpper(f[1])] {
			return keep(1)
		}
	case "PRIVMSG", "NOTICE":
		if len(f) < 3 || !strings.Contains(strings.ToLower(f[1]), "serv") {
			return line
		}
		sub := strings.ToUpper(strings.TrimPrefix(f[2], ":"))
		if serviceSecrets[sub] && len(f) > 3 {
			return keep(3)
		}
		if sub == "SET" && len(f) > 4 && strings.EqualFold(f[3], "PASSWORD") {
			return keep(4)
		}
	default:
		if !strings.HasSuffix(cmd, "SERV") && cmd != "NS" && cmd != "CS" && cmd != "HS" && cmd != "MS" && cmd != "OS" && cmd != "BS" {
			return line
		}
		sub := strings.ToUpper(strings.TrimPrefix(f[1], ":"))
		if serviceSecrets[sub] && len(f) > 2 {
			return keep(2)
		}
		if sub == "SET" && len(f) > 3 && strings.EqualFold(f[2], "PASSWORD") {
			return keep(3)
		}
	}
	return line
}

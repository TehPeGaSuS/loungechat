package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/irc.v4"

	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// IRCv3 draft/account-registration: registering an account on the network
// from a window (or from an attached app) instead of messages to NickServ.
// Once it's done the account goes to the network's SASL settings.

const regCap = "draft/account-registration"

// RegInfo is what the network wants to know for a new account.
type RegInfo struct {
	Custom  bool   `json:"custom,omitempty"` // the account may have another name than the nick
	Email   bool   `json:"email,omitempty"`  // required
	Min     int    `json:"min,omitempty"`    // password length
	Max     int    `json:"max,omitempty"`
	Pending string `json:"pending,omitempty"` // account waiting for its code
}

// RegReply is the network's answer.
type RegReply struct {
	Step    string `json:"step"` // code | done | error
	Account string `json:"account,omitempty"`
	Text    string `json:"text"`
}

type regReq struct {
	account, pass string
	by            *Down // the app that asked, nil = a browser
	code          bool  // waiting for the code
}

// regValue is the capability's value, without what LoungeChat doesn't do:
// registering before the connection is finished. Caller holds n.mu.
func (n *NetConn) regValue() string {
	for _, c := range n.serverCaps {
		if name, val, _ := strings.Cut(c, "="); name == regCap {
			var keep []string
			for _, k := range strings.Split(val, ",") {
				if k != "" && k != "before-connect" {
					keep = append(keep, k)
				}
			}
			return strings.Join(keep, ",")
		}
	}
	return ""
}

// regInfo is nil when there's nothing to register: not supported, or logged
// in. Caller holds n.mu.
func (n *NetConn) regInfo() *RegInfo {
	if !n.connected || !n.caps[regCap] || n.saslOK {
		return nil
	}
	r := &RegInfo{}
	for _, kv := range strings.Split(n.regValue(), ",") {
		k, v, _ := strings.Cut(kv, "=")
		num, _ := strconv.Atoi(v)
		switch k {
		case "custom-account-name":
			r.Custom = true
		case "email-required":
			r.Email = true
		case "min-password-length":
			r.Min = max(num, 0)
		case "max-password-length":
			r.Max = max(num, 0)
		}
	}
	if n.reg != nil && n.reg.code {
		r.Pending = n.reg.account
	}
	return r
}

// regSync tells the browsers when that changed. Caller holds n.mu.
func (n *NetConn) regSync() {
	s := ""
	if r := n.regInfo(); r != nil {
		s = fmt.Sprintf("%+v", *r)
	}
	if s != n.regShown {
		n.regShown = s
		go n.u.networkUpdated(n)
	}
}

// Register asks the network for an account; "" = the nick, no email.
func (u *UserState) Register(networkID int64, account, email, pass string) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	return n.register(nil, account, email, pass)
}

func (n *NetConn) register(by *Down, account, email, pass string) error {
	word := func(s string) string {
		if s = strings.TrimLeft(ircWord(s), ":"); s == "" {
			return "*"
		}
		return s
	}
	account, email, pass = word(account), word(email), ircSafe(pass)
	n.mu.Lock()
	if !n.connected || !n.caps[regCap] || pass == "" {
		n.mu.Unlock()
		return errors.New(i18n.T("can't register an account on this network right now"))
	}
	n.reg = &regReq{account: account, pass: pass, by: by}
	if account == "*" {
		n.reg.account = n.nick
	}
	n.mu.Unlock()
	return n.send("REGISTER " + account + " " + email + " :" + pass)
}

// Verify sends the code the network asked for.
func (u *UserState) Verify(networkID int64, code string) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	n.mu.Lock()
	account := ""
	if n.reg != nil && n.reg.code {
		account = n.reg.account
	}
	n.mu.Unlock()
	if account == "" {
		return errors.New(i18n.T("can't register an account on this network right now"))
	}
	return n.verify(nil, account, code)
}

func (n *NetConn) verify(by *Down, account, code string) error {
	account = strings.TrimLeft(ircWord(account), ":")
	n.mu.Lock()
	if account == "" || account == "*" {
		account = n.nick
	}
	if n.reg == nil || fold(n.reg.account) != fold(account) {
		n.reg = &regReq{account: account, code: true} // registered elsewhere: no password to keep
	}
	n.reg.by = by
	n.mu.Unlock()
	return n.send("VERIFY " + account + " :" + strings.TrimSpace(ircSafe(code)))
}

// RegisterCancel forgets an account waiting for its code.
func (u *UserState) RegisterCancel(networkID int64) {
	if n := u.net(networkID); n != nil {
		n.mu.Lock()
		n.reg = nil
		n.regSync()
		n.mu.Unlock()
	}
}

// regAnswer takes REGISTER, VERIFY and FAIL REGISTER/VERIFY; false = nobody
// here asked (typed by hand): shown as any other line. Caller holds n.mu.
func (n *NetConn) regAnswer(m *irc.Message) bool {
	r := n.reg
	fail := m.Command == "FAIL"
	if r == nil || fail && m.Param(0) != "REGISTER" && m.Param(0) != "VERIFY" {
		return false
	}
	rep := &RegReply{Step: "error", Text: m.Trailing()}
	switch {
	case fail:
		if m.Param(0) == "REGISTER" && !r.code {
			n.reg = nil
		}
	case m.Param(0) == "VERIFICATION_REQUIRED":
		r.code, rep.Step = true, "code"
		if a := m.Param(1); a != "" && a != "*" {
			r.account = a
		}
	case m.Param(0) == "SUCCESS":
		rep.Step = "done"
		if a := m.Param(1); a != "" && a != "*" {
			r.account = a
		}
		n.reg, n.saslOK = nil, true
		if r.pass != "" {
			n.cfg.SASLUser, n.cfg.SASLPass = r.account, r.pass
			if err := n.u.m.store.SetSASL(context.Background(), n.cfg); err != nil {
				n.addMsg(n.buffers["*"], &store.Message{Type: "error", Text: err.Error()})
			}
			go n.u.networkUpdated(n)
		}
		n.addMsg(n.buffers["*"], &store.Message{Time: msgTime(m), Type: "status", Text: m.Trailing()})
	default:
		return false
	}
	rep.Account = r.account
	n.regSync()
	n.dropDown = true
	if r.by != nil {
		out := m.Copy()
		out.Tags = nil
		r.by.sendRaw(out.String())
		return true
	}
	n.u.broadcast(Event{Type: "register", NetworkID: n.cfg.ID, Register: rep})
	return true
}

// regCmd is REGISTER or VERIFY from an attached app with the capability.
func (d *Down) regCmd(m *irc.Message) {
	var err error
	switch {
	case !d.registered:
		d.send(":%s FAIL %s COMPLETE_CONNECTION_REQUIRED :Finish connecting first", listenerName, m.Command)
		return
	case m.Command == "REGISTER" && len(m.Params) >= 3:
		err = d.n.register(d, m.Param(0), m.Param(1), m.Param(2))
	case m.Command == "VERIFY" && len(m.Params) >= 2:
		err = d.n.verify(d, m.Param(0), m.Param(1))
	default:
		d.numeric("461", m.Command, "Not enough parameters")
		return
	}
	if err != nil {
		d.send(":%s FAIL %s TEMPORARILY_UNAVAILABLE * :%s", d.servName(), m.Command, err)
	}
}

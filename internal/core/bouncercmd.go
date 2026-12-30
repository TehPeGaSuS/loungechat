package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/irc.v4"
	"loungechat/internal/store"
)

// bouncerNick answers commands from IRC apps: /msg *bouncer help. Nicks
// can't start with "*", so it never hides a real person. Nothing said to it
// reaches the network, the other apps or the history.
const bouncerNick = "*bouncer"

var ignoreHelp = []string{
	"ignore add [network] <nick|mask> [duration] [#chan…]",
	"ignore list [network]",
	"ignore del [network] <nick|mask|number>",
}

var bouncerNotes = []string{
	"Masks look like *!*@host. Durations: 30m, 2h, 1d, 1w. Without a channel, the whole network is covered.",
	"[network] can be left out when this connection is for one network. Write spaces in its name as _.",
}

// bouncerMsg handles a message to *bouncer; false = it's for someone else.
func (d *Down) bouncerMsg(m *irc.Message) bool {
	switch m.Command {
	case "PRIVMSG", "NOTICE", "TAGMSG":
	default:
		return false
	}
	if !strings.EqualFold(m.Param(0), bouncerNick) {
		return false
	}
	if m.Command == "TAGMSG" {
		return true // typing
	}
	text := ircSafe(m.Trailing())
	if d.hasCap("echo-message") {
		nick := d.curNick()
		d.send(":%s!%s@%s %s %s :%s", nick, listenerName, listenerName, m.Command, bouncerNick, hideSecrets(text))
	}
	if m.Command == "PRIVMSG" && !strings.HasPrefix(text, "\x01") { // no answer to notices and CTCPs
		d.bouncerCmd(strings.Fields(text))
	}
	return true
}

// say is one line from *bouncer.
func (d *Down) say(format string, a ...any) {
	d.send(":%s!%s@%s PRIVMSG %s :%s", bouncerNick, listenerName, listenerName, d.curNick(), ircSafe(fmt.Sprintf(format, a...)))
}

func (d *Down) bouncerCmd(f []string) {
	word := func() string {
		if len(f) == 0 {
			return ""
		}
		w := strings.ToLower(f[0])
		f = f[1:]
		return w
	}
	var err error
	switch cmd := word(); cmd {
	case "", "help":
		for _, l := range slices.Concat(infoHelp, ignoreHelp, networkHelp, identityHelp, bouncerNotes, []string{secretNote}) {
			d.say("%s", l)
		}
	case "ignore":
		switch sub := word(); sub {
		case "add":
			err = d.ignoreAdd(f)
		case "del":
			err = d.ignoreDel(f)
		case "list":
			err = d.ignoreList(f)
		default:
			for _, l := range ignoreHelp {
				d.say("%s", l)
			}
		}
	case "network":
		sub := word()
		err = d.networkCmd(sub, f)
	case "history":
		err = d.historyCmd(f)
	case "clients":
		d.clientsCmd()
	case "channels":
		err = d.channelsCmd(f)
	case "identity":
		sub := word()
		err = d.identityCmd(sub, f)
	default:
		d.say("Unknown command %q. Try: help", cmd)
	}
	if err != nil {
		s := err.Error()
		r, n := utf8.DecodeRuneInString(s)
		d.say("%s", string(unicode.ToUpper(r))+s[n:])
	}
}

// cmdNet is the network a command is about: the one named, else the
// connection's own, else the only one there is.
func (d *Down) cmdNet(name string) (*NetConn, error) {
	if name != "" {
		if n := d.u.findNet(name); n != nil {
			return n, nil
		}
		return nil, fmt.Errorf("no network called %s", name)
	}
	if n := d.net(); n != nil {
		return n, nil
	}
	if l := d.u.netList(); len(l) == 1 {
		return l[0], nil
	}
	return nil, fmt.Errorf("say which network: this connection isn't for a single one")
}

func isChanArg(s string) bool { return s != "" && strings.ContainsRune("#&+!", rune(s[0])) }

func isDurationArg(s string) bool {
	_, err := parseDuration(s)
	return err == nil && s != "" && s[0] >= '0' && s[0] <= '9' // "never" may be a nick
}

func (d *Down) ignoreAdd(f []string) error {
	name := ""
	// a second word that's no duration or channel is the mask, so the first
	// one is the network
	if len(f) > 1 && !isChanArg(f[1]) && !isDurationArg(f[1]) {
		name, f = f[0], f[1:]
	}
	if len(f) == 0 {
		return fmt.Errorf("usage: %s", ignoreHelp[0])
	}
	n, err := d.cmdNet(name)
	if err != nil {
		return err
	}
	dur, chans := "", []string{}
	for _, x := range f[1:] {
		switch {
		case isChanArg(x):
			chans = append(chans, x)
		case dur == "":
			dur = x
		default:
			return fmt.Errorf("usage: %s", ignoreHelp[0])
		}
	}
	if err := d.u.AddIgnore(n.cfg.ID, f[0], dur, strings.Join(chans, " "), ""); err != nil {
		return err
	}
	ev, err := d.u.IgnoreList(n.cfg.ID)
	if err != nil {
		return err
	}
	if l := ev.Ignores; len(l) > 0 { // the newest is last
		d.say("Ignoring on %s: %s", oneLine(n.cfg.Name), ignoreText(l[len(l)-1]))
	}
	return nil
}

func (d *Down) ignoreDel(f []string) error {
	name := ""
	if len(f) == 2 {
		name, f = f[0], f[1:]
	}
	if len(f) != 1 {
		return fmt.Errorf("usage: %s", ignoreHelp[2])
	}
	n, err := d.cmdNet(name)
	if err != nil {
		return err
	}
	before, err := d.u.IgnoreList(n.cfg.ID)
	if err != nil {
		return err
	}
	if err := d.u.RemoveIgnore(n.cfg.ID, 0, f[0]); err != nil {
		return err
	}
	after, err := d.u.IgnoreList(n.cfg.ID)
	if err != nil {
		return err
	}
	left := map[int64]bool{}
	for _, ig := range after.Ignores {
		left[ig.ID] = true
	}
	for _, ig := range before.Ignores {
		if !left[ig.ID] {
			d.say("No longer ignoring on %s: %s", oneLine(n.cfg.Name), ignoreText(ig))
		}
	}
	return nil
}

func (d *Down) ignoreList(f []string) error {
	name := ""
	if len(f) > 0 {
		name = f[0]
	}
	nets := d.u.netList()
	if name != "" || d.net() != nil {
		n, err := d.cmdNet(name)
		if err != nil {
			return err
		}
		nets = []*NetConn{n}
	}
	for _, n := range nets {
		ev, err := d.u.IgnoreList(n.cfg.ID)
		if err != nil {
			return err
		}
		if len(ev.Ignores) == 0 {
			d.say("Nobody is ignored on %s", oneLine(n.cfg.Name))
			continue
		}
		d.say("Ignored on %s:", oneLine(n.cfg.Name))
		for i, ig := range ev.Ignores {
			d.say("%d. %s", i+1, ignoreText(ig))
		}
	}
	return nil
}

// ignoreText is a rule as text: mask, channels, end and note.
func ignoreText(ig store.Ignore) string {
	s := ig.Mask
	if ig.Channels != "" {
		s += " in " + ig.Channels
	}
	if ig.Expires > 0 {
		s += " until " + time.UnixMilli(ig.Expires).Format("2006-01-02 15:04")
	}
	if ig.Note != "" {
		s += " (" + oneLine(ig.Note) + ")"
	}
	return s
}

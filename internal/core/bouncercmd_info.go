package core

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// *bouncer's history, clients and channels.

var infoHelp = []string{
	"history <#channel|nick> [lines]",
	"clients",
	"channels [network]",
}

const (
	playDefault = 50
	playMax     = 500
	playLines   = 1000 // a message can be several lines, and the queue holds 2048
	playSpare   = 500
)

// historyCmd plays a buffer's last messages again, for apps that can't ask
// for them (no chathistory).
func (d *Down) historyCmd(f []string) error {
	if len(f) == 0 || len(f) > 2 {
		return errors.New("usage: " + infoHelp[0])
	}
	n := d.net()
	if n == nil {
		return errors.New("ask on the connection of the network it's on")
	}
	count := playDefault
	if len(f) == 2 {
		c, err := strconv.Atoi(f[1])
		if err != nil || c < 1 {
			return errors.New("usage: " + infoHelp[0])
		}
		count = min(c, playMax)
	}
	n.mu.Lock()
	b := n.buffers[fold(f[0])]
	n.mu.Unlock()
	if b == nil || b.Kind == "server" {
		return errors.New("no channel or conversation called " + f[0])
	}
	msgs, err := d.m.store.ChatRange(context.Background(), b.ID, 0, 0, count, true)
	if err != nil {
		return err
	}
	// sendRaw drops an app whose queue is full: leave room for the rest
	room := min(playLines, cap(d.out)-len(d.out)-playSpare)
	if room < 1 {
		return errors.New("still sending you the lines you asked for; try again in a moment")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	var lines []string
	shown := 0
	for _, m := range slices.Backward(msgs) {
		l := d.histLines(n, b, m, "")
		if len(lines)+len(l) > room {
			break
		}
		slices.Reverse(l)
		lines = append(lines, l...)
		shown++
	}
	if shown == 0 {
		d.say("%s has no messages", b.Name)
		return nil
	}
	d.say("%s, last messages: %d", b.Name, shown)
	for _, l := range slices.Backward(lines) {
		d.sendRaw(l)
	}
	return nil
}

// clientsCmd lists the browsers and IRC apps connected to the account.
func (d *Down) clientsCmd() {
	d.u.mu.Lock()
	var web []string
	for c := range d.u.clients {
		web = append(web, "Browser from "+c.ip)
	}
	apps := make([]*Down, 0, len(d.u.downs))
	for a := range d.u.downs {
		apps = append(apps, a)
	}
	d.u.mu.Unlock()
	var irc []string
	for _, a := range apps {
		s := "IRC app"
		if a.client != "" {
			s += " " + a.client
		}
		if n := a.net(); n != nil {
			s += " on " + n.name()
		} else {
			s += " for all networks"
		}
		s += " from " + a.ip
		if a == d {
			s += " (this one)"
		}
		irc = append(irc, s)
	}
	sort.Strings(web)
	sort.Strings(irc)
	for _, l := range append(web, irc...) {
		d.say("%s", l)
	}
}

func (d *Down) channelsCmd(f []string) error {
	if len(f) > 1 {
		return errors.New("usage: " + infoHelp[2])
	}
	nets := d.u.netList()
	if len(f) == 1 || d.net() != nil {
		n, err := d.cmdNet(strings.Join(f, ""))
		if err != nil {
			return err
		}
		nets = []*NetConn{n}
	}
	for _, n := range nets {
		var l []string
		n.mu.Lock()
		for _, b := range n.buffers {
			if b.Kind != "channel" {
				continue
			}
			s := b.Name + ": "
			switch {
			case !b.Joined:
				s += "left, history kept"
			case !n.connected:
				s += "joined again when the network connects"
			case b.In:
				s += "joined, people: " + strconv.Itoa(len(b.Users))
			default:
				s += "not joined; tried again each time the network connects"
			}
			l = append(l, s)
		}
		n.mu.Unlock()
		sort.Strings(l)
		if len(l) == 0 {
			d.say("No channels on %s", n.name())
			continue
		}
		d.say("Channels on %s:", n.name())
		for _, s := range l {
			d.say("%s", s)
		}
	}
	return nil
}

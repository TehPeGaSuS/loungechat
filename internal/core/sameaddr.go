package core

import (
	"context"
	"log"
	"net/netip"
	"time"
)

// Settings → Users warns about accounts used from the same address. It's a
// hint, not proof: families, schools and mobile networks share addresses.

var sharedNet = netip.MustParsePrefix("100.64.0.0/10") // carrier NAT, Tailscale

// addrKey is what counts as one address: an IPv4 address or an IPv6 /64.
// Local ones are "": behind a proxy without trust_proxy, or on a home
// network, everybody has them.
func addrKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	a = a.Unmap().WithZone("")
	if !a.IsGlobalUnicast() || a.IsPrivate() || sharedNet.Contains(a) {
		return ""
	}
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// noteAddr remembers where the user is, for [private] address_history.
func (u *UserState) noteAddr(ip string) {
	k := addrKey(ip)
	if k == "" || u.gone.Load() || u.m.cfg.Now().Private.AddressHistory.Duration <= 0 {
		return
	}
	if err := u.m.store.NoteAddr(context.Background(), u.User.ID, k); err != nil {
		log.Printf("address of user %d: %v", u.User.ID, err)
	}
}

// noteAddrs does that for everyone attached now: a connection can last longer
// than addresses are kept.
func (u *UserState) noteAddrs() {
	ips := map[string]bool{}
	u.mu.Lock()
	for c := range u.clients {
		ips[c.ip] = true
	}
	for d := range u.downs {
		ips[d.ip] = true
	}
	u.mu.Unlock()
	for ip := range ips {
		u.noteAddr(ip)
	}
}

func (m *Manager) pruneAddrs(ctx context.Context) {
	keep := max(m.cfg.Now().Private.AddressHistory.Duration, 0) // off: forget them all
	if err := m.store.PruneAddrs(ctx, time.Now().Add(-keep)); err != nil && ctx.Err() == nil {
		log.Printf("retention: addresses: %v", err)
	}
}

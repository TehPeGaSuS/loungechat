package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"loungechat/internal/preview"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"loungechat/internal/store"
)

// Outgoing address selection. Precedence: the network's admin-set address,
// then the user's admin-set address, then the user's slot in an
// [upstream] user_ip pool (base + user ID), then the system default.
// Users can't change any of these: they're only reachable through the
// admin CLI (loungechat setip).

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

const (
	ipFreebind   = 15 // IP_FREEBIND
	ipv6Freebind = 78 // IPV6_FREEBIND
)

func parsePools(cidrs []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(strings.TrimSpace(c))
		if err != nil {
			return nil, fmt.Errorf("upstream.user_ip %q: %w", c, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// poolAddr returns base+id inside p.
func poolAddr(p netip.Prefix, id int64) (netip.Addr, error) {
	base := p.Addr().AsSlice()
	n := new(big.Int).SetBytes(base)
	n.Add(n, big.NewInt(id))
	b := n.FillBytes(make([]byte, len(base)))
	a, _ := netip.AddrFromSlice(b)
	if !p.Contains(a) {
		return netip.Addr{}, fmt.Errorf("user ID %d doesn't fit in pool %s", id, p)
	}
	return a, nil
}

// bindPlan says which local address to use for each address family.
type bindPlan struct {
	v4, v6       netip.Addr
	allowPrivate bool
	strictPools  bool
	strict4      bool // an admin pinned an address: never fall back to the system default
	strict6      bool
	freebind     bool
	desc         string
}

func (m *Manager) planFor(u store.User, n store.Network) (*bindPlan, error) {
	pl := &bindPlan{freebind: m.cfg.Upstream.Freebind, allowPrivate: m.cfg.Upstream.AllowPrivate}
	pin := n.BindIP
	if pin == "" {
		pin = u.BindIP
	}
	if pin != "" {
		a, err := netip.ParseAddr(pin)
		if err != nil {
			return nil, fmt.Errorf("bind address %q: %w", pin, err)
		}
		a = a.Unmap()
		if a.Is4() {
			pl.v4, pl.strict4 = a, true
		} else {
			pl.v6, pl.strict6 = a, true
		}
		pl.desc = a.String()
		return pl, nil
	}
	pl.strictPools = m.cfg.Upstream.StrictPools && len(m.pools) > 0
	for _, p := range m.pools {
		a, err := poolAddr(p, u.ID)
		if err != nil {
			return nil, err
		}
		if a.Is4() && !pl.v4.IsValid() {
			pl.v4 = a
		} else if a.Is6() && !pl.v6.IsValid() {
			pl.v6 = a
		}
	}
	var d []string
	for _, a := range []netip.Addr{pl.v6, pl.v4} {
		if a.IsValid() {
			d = append(d, a.String())
		}
	}
	pl.desc = strings.Join(d, ", ")
	return pl, nil
}

var errNoFamily = errors.New("no bind address for this address family")

// control binds the socket to the planned address for its family.
func (pl *bindPlan) control(network, address string, rc syscall.RawConn) error {
	if !pl.allowPrivate {
		// runs on every resolved address, so DNS tricks don't get around it
		if ap, err := netip.ParseAddrPort(address); err != nil || !preview.PublicAddr(ap.Addr()) {
			return fmt.Errorf("%s is a private address (the admin can allow it: [upstream] allow_private)", address)
		}
	}
	var a netip.Addr
	var strict bool
	switch network {
	case "tcp4":
		a, strict = pl.v4, pl.strict4
	case "tcp6":
		a, strict = pl.v6, pl.strict6
	}
	if !a.IsValid() {
		if strict || pl.strict4 || pl.strict6 || pl.strictPools {
			// the admin pinned an address of the other family: don't leak
			// the server's own address
			return errNoFamily
		}
		return nil
	}
	var serr error
	err := rc.Control(func(fd uintptr) {
		if pl.freebind {
			if a.Is4() {
				syscall.SetsockoptInt(int(fd), syscall.SOL_IP, ipFreebind, 1)
			} else {
				syscall.SetsockoptInt(int(fd), syscall.SOL_IPV6, ipv6Freebind, 1)
				syscall.SetsockoptInt(int(fd), syscall.SOL_IP, ipFreebind, 1)
			}
		}
		if a.Is4() {
			serr = syscall.Bind(int(fd), &syscall.SockaddrInet4{Addr: a.As4()})
		} else {
			serr = syscall.Bind(int(fd), &syscall.SockaddrInet6{Addr: a.As16()})
		}
	})
	if err != nil {
		return err
	}
	if serr != nil {
		return fmt.Errorf("bind %s: %w", a, serr)
	}
	return nil
}

// dialer returns the dial function for one user's network: bound to the
// planned address and registered with identd while the socket is open.
func (m *Manager) dialer(u store.User, n store.Network) (dialFunc, string, error) {
	pl, err := m.planFor(u, n)
	if err != nil {
		return nil, "", err
	}
	d := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: time.Minute, Control: pl.control}
	ident := identName(u.Username)
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		if err == nil && !pl.allowPrivate {
			// belt and braces for transports that don't use our Control
			if ap, e := netip.ParseAddrPort(c.RemoteAddr().String()); e == nil && !preview.PublicAddr(ap.Addr()) {
				c.Close()
				return nil, fmt.Errorf("%s is a private address", ap.Addr())
			}
		}
		if err != nil {
			return nil, err
		}
		return m.ident.track(c, ident), nil
	}, pl.desc, nil
}

// ---------- identd (RFC 1413) ----------

type identKey struct{ local, remote int }

type identEntry struct {
	rip  netip.Addr // the IRC server's address
	name string
}

type identTable struct {
	mu sync.Mutex
	m  map[identKey][]identEntry
}

type identConn struct {
	net.Conn
	t    *identTable
	k    identKey
	rip  netip.Addr
	once sync.Once
}

func (c *identConn) Close() error {
	c.once.Do(func() {
		c.t.mu.Lock()
		l := c.t.m[c.k][:0]
		for _, e := range c.t.m[c.k] {
			if e.rip != c.rip {
				l = append(l, e)
			}
		}
		if len(l) == 0 {
			delete(c.t.m, c.k)
		} else {
			c.t.m[c.k] = l
		}
		c.t.mu.Unlock()
	})
	return c.Conn.Close()
}

func (t *identTable) track(c net.Conn, name string) net.Conn {
	la, ok1 := c.LocalAddr().(*net.TCPAddr)
	ra, ok2 := c.RemoteAddr().(*net.TCPAddr)
	if !ok1 || !ok2 {
		return c
	}
	rip, _ := netip.AddrFromSlice(ra.IP)
	rip = rip.Unmap()
	k := identKey{la.Port, ra.Port}
	t.mu.Lock()
	t.m[k] = append(t.m[k], identEntry{rip, name})
	t.mu.Unlock()
	return &identConn{Conn: c, t: t, k: k, rip: rip}
}

// lookup answers only the server we're connected to; a loopback querier is
// trusted as a local forwarder (oidentd "force forward").
func (t *identTable) lookup(local, remote int, querier netip.Addr) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range t.m[identKey{local, remote}] {
		if querier.IsLoopback() || e.rip == querier {
			return e.name, true
		}
	}
	return "", false
}

// identName turns a login name into an ident reply (ircds keep ~10 chars).
func identName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		out = "lounge"
	}
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

// RunIdentd serves ident queries until ctx ends. Works standalone on :113
// or behind oidentd ("force forward 127.0.0.1 1133").
func (m *Manager) RunIdentd(ctx context.Context) error {
	ln, err := net.Listen("tcp", m.cfg.Identd.Listen)
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	log.Printf("identd listening on %s", m.cfg.Identd.Listen)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		select {
		case identSem <- struct{}{}:
			go func() {
				defer func() { <-identSem }()
				m.identServe(c)
			}()
		default:
			c.Close() // flood: drop
		}
	}
}

func (m *Manager) identServe(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 0, 128)
	tmp := make([]byte, 128)
	for len(buf) < 128 {
		n, err := c.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if i := strings.IndexAny(string(buf), "\r\n"); i >= 0 {
			buf = buf[:i]
			break
		}
		if err != nil {
			break
		}
	}
	q := strings.TrimSpace(string(buf))
	var lp, rp int
	if _, err := fmt.Sscanf(strings.ReplaceAll(q, " ", ""), "%d,%d", &lp, &rp); err != nil || lp < 1 || lp > 65535 || rp < 1 || rp > 65535 {
		fmt.Fprintf(c, "%s : ERROR : INVALID-PORT\r\n", q)
		return
	}
	q4, _ := netip.ParseAddrPort(c.RemoteAddr().String())
	if name, ok := m.ident.lookup(lp, rp, q4.Addr().Unmap()); ok {
		fmt.Fprintf(c, "%d, %d : USERID : UNIX : %s\r\n", lp, rp, name)
		return
	}
	fmt.Fprintf(c, "%d, %d : ERROR : NO-USER\r\n", lp, rp)
}

var identSem = make(chan struct{}, 64)

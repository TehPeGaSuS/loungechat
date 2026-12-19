package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// IRCv3 STS: a network can ask to be reached only over TLS. Seen on a plain
// connection, it's dropped for a TLS one before going on; seen on a TLS
// connection with a verified certificate, it's remembered (the policy) and no
// plain connection is made until it runs out.

// stsSession decides how to connect: cfg, a copy of the network's settings,
// is changed to TLS when a policy or an upgrade asks for it. Reports whether
// it was enforced. Caller holds n.mu.
func (n *NetConn) stsSession(cfg *store.Network) bool {
	up := n.stsUpgrade
	n.stsUpgrade, n.stsPort = 0, 0
	if isWebSocketURL(cfg.Host) {
		n.tlsNow = strings.HasPrefix(strings.ToLower(cfg.Host), "wss://")
		return false
	}
	enforce := up > 0 || cfg.STSPort > 0 && cfg.STSUntil > time.Now().UnixMilli()
	if enforce {
		if !cfg.TLS {
			cfg.TLS, cfg.Port = true, cfg.STSPort
			if up > 0 {
				cfg.Port = up
			}
		}
		cfg.TLSInsecure = false
	}
	n.tlsNow = cfg.TLS
	if cfg.TLS && !cfg.TLSInsecure {
		n.stsPort = cfg.Port
	}
	return enforce
}

// stsCap looks for sts in a CAP LS or NEW. true = this plain connection has
// to be dropped for a TLS one. Caller holds n.mu.
func (n *NetConn) stsCap(caps []string) bool {
	for _, c := range caps {
		name, val, _ := strings.Cut(c, "=")
		if name != "sts" {
			continue
		}
		port, dur := parseSTS(val)
		if n.stsPort > 0 {
			if dur >= 0 {
				n.setSTS(n.stsPort, dur)
			}
			return false
		}
		if !n.tlsNow && !n.connected && port > 0 {
			n.stsUpgrade = port
			return true
		}
	}
	return false
}

// parseSTS reads "port=6697,duration=2592000"; 0 and -1 = not there or invalid.
func parseSTS(v string) (port int, dur int64) {
	dur = -1
	for _, kv := range strings.Split(v, ",") {
		switch k, x, _ := strings.Cut(kv, "="); k {
		case "port":
			if p, err := strconv.Atoi(x); err == nil && p > 0 && p < 65536 {
				port = p
			}
		case "duration":
			if s, err := strconv.ParseInt(x, 10, 64); err == nil && s >= 0 {
				dur = min(s, 10*365*86400)
			}
		}
	}
	return
}

// setSTS saves the policy; seconds 0 = none. Caller holds n.mu.
func (n *NetConn) setSTS(port int, seconds int64) {
	had := n.cfg.STSUntil > 0
	n.cfg.STSPort, n.cfg.STSDuration, n.cfg.STSUntil = 0, 0, 0
	if seconds > 0 {
		n.cfg.STSPort, n.cfg.STSDuration, n.cfg.STSUntil = port, seconds, time.Now().Add(time.Duration(seconds)*time.Second).UnixMilli()
	} else if !had {
		return
	}
	_ = n.u.m.store.SetSTS(context.Background(), n.cfg)
	go n.u.networkUpdated(n) // outside n.mu: info() locks it
}

// stsExtend counts the policy's time from the end of the connection.
func (n *NetConn) stsExtend() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stsPort > 0 && n.cfg.STSDuration > 0 { // not announced: the network may be on its way out
		n.cfg.STSUntil = time.Now().Add(time.Duration(n.cfg.STSDuration) * time.Second).UnixMilli()
		_ = n.u.m.store.SetSTS(context.Background(), n.cfg)
	}
}

// ClearSTS forgets a network's policy. A network that still asks for TLS
// sets it again on the next connection.
func (u *UserState) ClearSTS(networkID int64) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.setSTS(0, 0)
	return nil
}

// stsValue is the sts capability LoungeChat's own IRC listener announces
// ([listener] sts), "" = none.
func (d *Down) stsValue() string {
	l := d.m.cfg.Now().Listener
	if l.STS == nil || l.ListenTLS == "" {
		return ""
	}
	secs := int64(l.STS.Duration / time.Second)
	if tc, ok := d.conn.(*tls.Conn); ok {
		if tc.ConnectionState().ServerName == "" {
			return "" // connected by address: no hostname to keep a policy for
		}
		return fmt.Sprintf("sts=duration=%d", secs)
	}
	port := l.STSPort
	if port == 0 {
		_, p, _ := net.SplitHostPort(l.ListenTLS)
		port, _ = strconv.Atoi(p)
	}
	if secs <= 0 || port <= 0 {
		return ""
	}
	return fmt.Sprintf("sts=port=%d,duration=%d", port, secs)
}

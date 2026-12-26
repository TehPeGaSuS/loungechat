package core

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"loungechat/internal/config"

	"github.com/coder/websocket"
	"gopkg.in/irc.v4"
)

// Close codes the guest page turns into a (translated) message.
const (
	RelayUnreachable websocket.StatusCode = 4001 // couldn't connect to the network
	RelayTooMany     websocket.StatusCode = 4002 // too many connections from this IP
)

// GuestIdent is what a /public guest connects as: "g" and 8 characters hashed
// from the IP (an IPv6 /64, since one home has all of it), the same each time
// they connect, so ops can tell guests apart and ban them even when they share
// the server's IP. The hash is keyed because all IPv4 addresses can be tried
// in seconds. Relayed guests can't change it (see guestLine), so they can't
// pose as an account's lc<id>; on direct connections the browser sends it.
// With [public] ident set to a word, it's that word instead.
func (m *Manager) GuestIdent(ip, host string) string {
	if w := m.cfg.Now().GuestWord(host); w != "" {
		return w
	}
	if a, err := netip.ParseAddr(ip); err == nil {
		a = a.Unmap().WithZone("")
		ip = a.String()
		if a.Is6() {
			p, _ := a.Prefix(64)
			ip = p.String()
		}
	}
	h := hmac.New(sha256.New, m.guestKey())
	h.Write([]byte(ip + "\x00" + strings.ToLower(host))) // per network: no tracking a guest across networks
	return "g" + strings.ToLower(base32.StdEncoding.EncodeToString(h.Sum(nil)))[:8]
}

var guestKeyMu sync.Mutex

// guestKey is the secret for GuestIdent, created once and kept in the
// database so bans outlive a restart.
func (m *Manager) guestKey() []byte {
	guestKeyMu.Lock()
	defer guestKeyMu.Unlock()
	if m.guestSecret != nil {
		return m.guestSecret
	}
	ctx := context.Background()
	if v, ok := m.store.ServerKV(ctx, "guest_ident_key"); ok {
		if k, err := hex.DecodeString(v); err == nil && len(k) == 32 {
			m.guestSecret = k
			return k
		}
	}
	k := make([]byte, 32)
	rand.Read(k)
	if err := m.store.SetServerKV(ctx, "guest_ident_key", hex.EncodeToString(k)); err != nil {
		log.Printf("guest relay: storing the ident key (idents will change after a restart): %v", err)
	}
	m.guestSecret = k
	return k
}

// GuestRelay connects a /public guest to a network from [[public.networks]]
// that the browser can't reach itself: IRC lines over ws on one side, normal
// IRC on the other, announced with WEBIRC. The network comes from the
// config, never from the guest. Returns when either side is gone.
func (m *Manager) GuestRelay(ctx context.Context, ws *websocket.Conn, n *config.PublicNetwork, ip string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws.SetReadLimit(64 * 1024)
	w := m.cfg.Now().WebIRCFor(n.Host)
	ident := m.GuestIdent(ip, n.Host)
	d := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: time.Minute}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return m.ident.track(c, ident), nil
	}
	raw, _, err := dialTransport(ctx, n.Host, n.Port, n.UseTLS(), dial, nil, n.TLSInsecure, nil, int(m.guestTry.Add(1)), "")
	if err != nil {
		log.Printf("guest relay to %s: %v", n.Name, err)
		ws.Close(RelayUnreachable, "can't reach the network")
		return
	}
	defer raw.Close()
	up := writeDeadline{raw}
	if w != nil {
		if _, err := fmt.Fprintf(up, "WEBIRC %s %s %s %s\r\n", w.Password, w.Gateway, ircParam(resolveClientHost(ip)), ircParam(ip)); err != nil {
			ws.Close(RelayUnreachable, "can't reach the network")
			return
		}
	}

	var quit atomic.Bool
	go func() { // browser → network
		defer raw.Close() // ends the loop below
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				if !quit.Load() {
					io.WriteString(up, "QUIT :Page closed\r\n")
				}
				return
			}
			for _, l := range strings.FieldsFunc(string(data), func(r rune) bool { return r == '\r' || r == '\n' }) {
				l, cmd := guestLine(l, ident)
				if l == "" {
					continue
				}
				if cmd == "QUIT" {
					quit.Store(true)
				}
				if _, err := io.WriteString(up, l+"\r\n"); err != nil {
					return
				}
			}
		}
	}()
	go func() { // keeps proxies from dropping a quiet connection, notices dead browsers
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, pc := context.WithTimeout(ctx, 20*time.Second)
				err := ws.Ping(pctx)
				pc()
				if err != nil {
					ws.CloseNow()
					return
				}
			}
		}
	}()

	sc := bufio.NewScanner(raw) // network → browser
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	for sc.Scan() {
		if !n.UseTLS() {
			m.guestSTS(n, sc.Text())
		}
		wctx, wc := context.WithTimeout(ctx, 30*time.Second)
		// browsers drop the connection on a text frame that isn't UTF-8
		err := ws.Write(wctx, websocket.MessageText, []byte(strings.ToValidUTF8(joinSurrogates(strings.TrimRight(sc.Text(), "\r")), "�")))
		wc()
		if err != nil {
			break
		}
	}
	ws.Close(websocket.StatusNormalClosure, "")
}

// guestSTS tells the admin, once per network, that a guest network set to
// tls = false asks for TLS (sts.go). Nothing is switched: the config decides.
func (m *Manager) guestSTS(n *config.PublicNetwork, line string) {
	if !strings.Contains(line, "sts=") {
		return
	}
	msg, err := irc.ParseMessage(strings.TrimRight(line, "\r"))
	if err != nil || msg.Command != "CAP" || msg.Param(1) != "LS" && msg.Param(1) != "NEW" {
		return
	}
	for _, c := range strings.Fields(msg.Trailing()) {
		if v, ok := strings.CutPrefix(c, "sts="); ok {
			if port, _ := parseSTS(v); port > 0 {
				if _, told := m.guestSTSTold.LoadOrStore(fmt.Sprintf("%s:%d", n.Host, n.Port), true); !told {
					log.Printf("public network %s (%s): it asks for TLS on port %d (STS); consider tls = true and port = %d", n.Name, n.Host, port, port)
				}
			}
		}
	}
}

// guestLine checks one line from a guest's browser and returns it with its
// command; "" drops it. Commands a gateway's IP might be trusted for are
// dropped (the network only hears WEBIRC from us) and the ident is ours.
func guestLine(l, ident string) (string, string) {
	l = strings.TrimLeft(strings.ReplaceAll(l, "\x00", ""), " ")
	rest := l
	for rest != "" && (rest[0] == '@' || rest[0] == ':') { // tags, prefix
		_, after, _ := strings.Cut(rest, " ")
		rest = strings.TrimLeft(after, " ")
	}
	cmd, args, _ := strings.Cut(rest, " ")
	cmd = strings.ToUpper(cmd)
	switch cmd {
	case "", "WEBIRC", "CGIIRC", "PROXY", "PASS", "SERVER", "PROTOCTL", "CAPAB":
		return "", cmd
	case "USER":
		_, args, _ = strings.Cut(strings.TrimLeft(args, " "), " ")
		return "USER " + ident + " " + args, cmd
	}
	return l, cmd
}

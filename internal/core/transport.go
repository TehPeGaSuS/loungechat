package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"loungechat/internal/store"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"github.com/coder/websocket"
)

// transport is what an IRC session runs over: a TCP/TLS socket or a WebSocket.
type transport interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetDeadline(time.Time) error
}

// isWebSocketURL reports whether a network "host" is a ws:// or wss:// URL.
func isWebSocketURL(host string) bool {
	return strings.HasPrefix(host, "ws://") || strings.HasPrefix(host, "wss://")
}

// serverHost is the hostname used for WEBIRC matching and TLS SNI.
func serverHost(host string) string {
	if isWebSocketURL(host) {
		if u, err := url.Parse(host); err == nil {
			return u.Hostname()
		}
	}
	return host
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// wsTransport adapts an IRCv3 WebSocket (one IRC line per text frame, no CRLF)
// to the line stream gopkg.in/irc.v4 expects.
type wsTransport struct {
	c *websocket.Conn

	rmu      sync.Mutex
	rbuf     []byte
	deadline time.Time

	wmu  sync.Mutex
	wbuf []byte
}

func dialWebSocket(ctx context.Context, rawURL string, dial dialFunc, cert *tls.Certificate, insecure bool, asked *atomic.Bool) (*wsTransport, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure}
	setClientCert(tlsCfg, cert, asked)
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(dctx, rawURL, &websocket.DialOptions{
		Subprotocols: []string{"text.ircv3.net"},
		HTTPClient: &http.Client{Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
			Proxy:           nil,
			DialContext:     dial,
		}},
	})
	if err != nil {
		return nil, err
	}
	c.SetReadLimit(64 * 1024)
	return &wsTransport{c: c}, nil
}

func (t *wsTransport) Read(p []byte) (int, error) {
	t.rmu.Lock()
	defer t.rmu.Unlock()
	for len(t.rbuf) == 0 {
		ctx := context.Background()
		var cancel context.CancelFunc = func() {}
		if !t.deadline.IsZero() {
			ctx, cancel = context.WithDeadline(ctx, t.deadline)
		}
		typ, data, err := t.c.Read(ctx)
		cancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return 0, timeoutError{}
			}
			return 0, err
		}
		if typ != websocket.MessageText && typ != websocket.MessageBinary {
			continue
		}
		data = []byte(strings.TrimRight(string(data), "\r\n"))
		t.rbuf = append(data, '\r', '\n')
	}
	n := copy(p, t.rbuf)
	t.rbuf = t.rbuf[n:]
	return n, nil
}

// Write buffers bytes and sends each complete line as its own text frame.
func (t *wsTransport) Write(p []byte) (int, error) {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	t.wbuf = append(t.wbuf, p...)
	for {
		i := strings.IndexByte(string(t.wbuf), '\n')
		if i < 0 {
			return len(p), nil
		}
		line := strings.TrimRight(string(t.wbuf[:i]), "\r")
		t.wbuf = t.wbuf[i+1:]
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := t.c.Write(ctx, websocket.MessageText, []byte(line))
		cancel()
		if err != nil {
			return 0, err
		}
	}
}

func (t *wsTransport) Close() error { return t.c.Close(websocket.StatusNormalClosure, "") }

func (t *wsTransport) SetReadDeadline(d time.Time) error {
	t.deadline = d // read under rmu only by Read; races are benign (next read picks it up)
	return nil
}

func (t *wsTransport) SetDeadline(d time.Time) error { return t.SetReadDeadline(d) }

// dialTransport connects to a network over TCP, TLS or WebSocket.
// rootCAs verifies servers' certificates; nil = the system's (tests set it).
var rootCAs *x509.CertPool

func dialTransport(ctx context.Context, host string, port int, useTLS bool, dial dialFunc, cert *tls.Certificate, insecure bool, asked *atomic.Bool, try int, pref string) (transport, string, error) {
	if isWebSocketURL(host) {
		host = wsWithPort(host, port)
		t, err := dialWebSocket(ctx, host, dial, cert, insecure, asked)
		return t, host, err
	}
	c, addr, err := dialRotating(ctx, dial, host, port, try, pref)
	if err != nil || !useTLS {
		return c, addr, err
	}
	tlsCfg := &tls.Config{ServerName: host, InsecureSkipVerify: insecure, RootCAs: rootCAs}
	setClientCert(tlsCfg, cert, asked)
	tc := tls.Client(c, tlsCfg)
	hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		c.Close()
		return nil, addr, err
	}
	return tc, addr, nil
}

// resolveClientHost does a forward-confirmed reverse lookup for WEBIRC,
// falling back to the IP.
func resolveClientHost(ip string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	names, err := net.DefaultResolver.LookupAddr(ctx, ip)
	if err == nil {
		for _, name := range names {
			name = strings.TrimSuffix(name, ".")
			addrs, err := net.DefaultResolver.LookupHost(ctx, name)
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if a == ip {
					return name
				}
			}
		}
	}
	return ip
}

// ircParam makes a value safe as a middle IRC parameter (IPv6 "::1" → "0::1").
func ircParam(s string) string {
	if strings.HasPrefix(s, ":") {
		return "0" + s
	}
	return s
}
func itoa(i int) string { return strconv.Itoa(i) }

// writeDeadline bounds every write to the upstream server, so a server that
// stops reading can't block a goroutine (holding the network lock) forever.
type writeDeadline struct{ transport }

func (w writeDeadline) Write(p []byte) (int, error) {
	if c, ok := w.transport.(interface{ SetWriteDeadline(time.Time) error }); ok {
		c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	}
	return w.transport.Write(p)
}

// ircSafe strips what could end or split an IRC line.
func ircSafe(s string) string {
	return strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(s)
}

// ircWord also drops spaces (nicks, usernames, channel keys).
func ircWord(s string) string {
	return strings.NewReplacer(" ", "", ",", "").Replace(ircSafe(s))
}

// wsWithPort puts the form's port into a ws(s):// URL that has none
// ("wss://irc.example.org" + 8097). A port written in the URL wins.
func wsWithPort(raw string, port int) string {
	u, err := url.Parse(raw)
	if err != nil || u.Port() != "" || port <= 0 {
		return raw
	}
	u.Host = net.JoinHostPort(u.Hostname(), itoa(port))
	return u.String()
}

// checkServer validates a network's server field. A WebSocket server must
// be ws://host or wss://host, optionally with a path (wss://host/webirc):
// the port goes in the Port box, and credentials are refused. A trailing
// slash is dropped.
func checkServer(cfg *store.Network) error {
	h := strings.TrimSpace(cfg.Host)
	if !isWebSocketURL(strings.ToLower(h)) {
		if strings.Contains(h, "://") || strings.ContainsAny(h, "/ ?#@\t\r\n\x00") || strings.IndexFunc(h, unicode.IsControl) >= 0 {
			return fmt.Errorf("server must be a host name, or ws://host / wss://host")
		}
		return nil
	}
	u, err := url.Parse(strings.TrimSuffix(h, "/"))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return fmt.Errorf("WebSocket server must look like wss://host or wss://host/path")
	}
	if u.Port() != "" || strings.HasSuffix(u.Host, ":") {
		return fmt.Errorf("put the port in the Port box, not in the WebSocket URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	cfg.Host = u.String()
	return nil
}

// setClientCert always offers the CertFP certificate when the server asks
// for one. With plain Certificates, Go silently sends nothing if the server's
// request lists CA names or signature algorithms the self-signed certificate
// doesn't match, and IRC servers never check the issuer anyway.
func setClientCert(c *tls.Config, cert *tls.Certificate, asked *atomic.Bool) {
	if cert == nil {
		return
	}
	c.GetClientCertificate = func(cri *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		if asked != nil {
			asked.Store(true)
		}
		if err := cri.SupportsCertificate(cert); err != nil {
			log.Printf("client certificate: %s asked for one (%d CA names); sending ours anyway (Go would have skipped it: %v)", c.ServerName, len(cri.AcceptableCAs), err)
		}
		return cert, nil
	}
}

// disconnectText turns a connection error into a readable status line,
// keeping the server's address when there is one.
func disconnectText(err error) string { return disconnectMsg(err).Text }

// disconnectMsg is disconnectText as a translatable status message.
func disconnectMsg(err error) *store.Message {
	addr := ""
	var op *net.OpError
	if errors.As(err, &op) && op.Addr != nil {
		addr = op.Addr.String()
	}
	var ne net.Error
	timeout := errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout())
	pick := func(plain, from string) *store.Message {
		if addr == "" {
			return msgL("status", plain)
		}
		return msgL("status", from, "address", addr)
	}
	switch {
	case errors.Is(err, errNoFamily):
		return msgL("status", "Can't connect: your outgoing address and this server's address aren't of the same type (IPv4 or IPv6)")
	case errors.Is(err, net.ErrClosed):
		return pick("Disconnected (closed by LoungeChat)", "Disconnected (closed by LoungeChat) from {address}")
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return pick("Disconnected: the server closed the connection", "Disconnected from {address}: the server closed the connection")
	case errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return pick("Disconnected: no reply from the server (timed out)", "Disconnected from {address}: no reply from the server (timed out)")
	case errors.Is(err, syscall.ECONNRESET):
		return pick("Disconnected: connection reset by the server", "Disconnected from {address}: connection reset by the server")
	case timeout:
		return pick("Disconnected: no reply from the server (timed out)", "Disconnected from {address}: no reply from the server (timed out)")
	}
	return msgL("status", "Disconnected: {error}", "error", err.Error())
}

// dialRotating resolves host and dials its addresses starting at a different
// one on each attempt (try), so a broken server behind a round-robin name
// (irc.undernet.org, irc.libera.chat…) isn't picked again on every retry.
// Within one attempt it falls through the remaining addresses on dial errors.
// pref, when it's one of host's addresses, is tried first: the address that
// last sent a welcome.
func dialRotating(ctx context.Context, dial dialFunc, host string, port int, try int, pref string) (net.Conn, string, error) {
	if _, err := netip.ParseAddr(host); err == nil {
		addr := net.JoinHostPort(host, itoa(port))
		c, err := dial(ctx, "tcp", addr)
		return c, addr, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		addr := net.JoinHostPort(host, itoa(port))
		c, err2 := dial(ctx, "tcp", addr) // let the dialer report it
		if err2 == nil {
			return c, addr, nil
		}
		return nil, addr, err2
	}
	order := orderIPs(ips, try, pref)
	per := 20 * time.Second
	if len(order) > 1 {
		per = 6 * time.Second
	}
	var last error
	for _, ip := range order {
		addr := net.JoinHostPort(ip, itoa(port))
		dctx, cancel := context.WithTimeout(ctx, per)
		c, err := dial(dctx, "tcp", addr)
		cancel()
		if err == nil {
			return c, net.JoinHostPort(host, itoa(port)) + " (" + ip + ")", nil
		}
		if last == nil || !errors.Is(err, errNoFamily) { // rather say why the others failed
			last = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, net.JoinHostPort(host, itoa(port)), last
}

// orderIPs is the order dialRotating tries a host's addresses in: pref first
// when it is one of them, then rotated by try, alternating address families
// so a broken IPv6 (or IPv4) path costs one short timeout, not one per address.
func orderIPs(ips []net.IPAddr, try int, pref string) []string {
	var v6, v4 []string
	for i := range ips {
		ip := ips[(try+i)%len(ips)].IP
		if ip.To4() != nil {
			v4 = append(v4, ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	first, second := v6, v4
	if len(ips) > 0 && ips[try%len(ips)].IP.To4() != nil {
		first, second = v4, v6
	}
	var order []string
	for _, ip := range ips {
		if pref != "" && ip.IP.String() == pref {
			order = append(order, pref)
			break
		}
	}
	for i := 0; i < len(first) || i < len(second); i++ {
		if i < len(first) && (len(order) == 0 || first[i] != order[0]) {
			order = append(order, first[i])
		}
		if i < len(second) && (len(order) == 0 || second[i] != order[0]) {
			order = append(order, second[i])
		}
	}
	return order
}

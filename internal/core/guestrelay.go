package core

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"loungechat/internal/config"

	"github.com/coder/websocket"
)

// Close codes the guest page turns into a (translated) message.
const (
	RelayUnreachable websocket.StatusCode = 4001 // couldn't connect to the network
	RelayTooMany     websocket.StatusCode = 4002 // too many connections from this IP
)

// guestIdent is what every relayed guest connects as. It's fixed here, not
// in the browser, so a guest can't pose as an account's lc<id>.
const guestIdent = "guest"

// GuestRelay connects a /public guest to a network from [[public.networks]]
// that the browser can't reach itself: IRC lines over ws on one side, normal
// IRC on the other, announced with WEBIRC. The network comes from the
// config, never from the guest. Returns when either side is gone.
func (m *Manager) GuestRelay(ctx context.Context, ws *websocket.Conn, n *config.PublicNetwork, ip string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws.SetReadLimit(64 * 1024)
	d := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: time.Minute}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return m.ident.track(c, guestIdent), nil
	}
	raw, _, err := dialTransport(ctx, n.Host, n.Port, n.UseTLS(), dial, nil, n.TLSInsecure, nil, int(m.guestTry.Add(1)), "")
	if err != nil {
		log.Printf("guest relay to %s: %v", n.Name, err)
		ws.Close(RelayUnreachable, "can't reach the network")
		return
	}
	defer raw.Close()
	up := writeDeadline{raw}
	if w := m.cfg.WebIRCFor(n.Host); w != nil {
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
				l, cmd := guestLine(l)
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
		wctx, wc := context.WithTimeout(ctx, 30*time.Second)
		// browsers drop the connection on a text frame that isn't UTF-8
		err := ws.Write(wctx, websocket.MessageText, []byte(strings.ToValidUTF8(strings.TrimRight(sc.Text(), "\r"), "�")))
		wc()
		if err != nil {
			break
		}
	}
	ws.Close(websocket.StatusNormalClosure, "")
}

// guestLine checks one line from a guest's browser and returns it with its
// command; "" drops it. Commands a gateway's IP might be trusted for are
// dropped (the network only hears WEBIRC from us) and the ident is fixed.
func guestLine(l string) (string, string) {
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
		return "USER " + guestIdent + " " + args, cmd
	}
	return l, cmd
}

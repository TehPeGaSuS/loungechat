package core

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/text/encoding/charmap"
	"gopkg.in/irc.v4"
)

// IRC listener: lets regular IRC clients attach to a user's always-on
// connections, ZNC/soju style. Logins:
//
//	SASL PLAIN  authcid  user[/network][@client]
//	PASS        user[/network][@client]:password  (or PASS password + USER user/network)
//
// Without a network, a client that enabled soju.im/bouncer-networks gets a
// control connection (BOUNCER LISTNETWORKS / BIND, so soju.py and Goguma
// work); other clients are bound to the first network.
//
// Downstream lines go upstream through the paced send queue; upstream lines
// are forwarded to every attached client except what the ignore list or the
// PM blocker hides, and LoungeChat's own housekeeping (registration,
// gap-fill chathistory, PING).

const listenerName = "loungechat"

// Caps for attached clients: LoungeChat's own are always offered; the
// relayed ones only when the client's network has them (before the client
// is bound to a network, all are offered; cap-notify clients get CAP DEL
// for the missing ones once it is, and CAP NEW/DEL when they change).
var ownCaps = []string{"server-time", "message-tags", "echo-message", "cap-notify", "batch", "sasl=PLAIN",
	"soju.im/bouncer-networks", netsNotify, "draft/chathistory", "draft/read-marker", extISupport, preAway, passive}
var relayCaps = []string{"away-notify", "account-notify", "account-tag", "extended-join", "chghost",
	"invite-notify", "setname", "multi-prefix", "userhost-in-names", "standard-replies", "extended-monitor", regCap}

// capSet is what a client bound to a network with these caps is offered
// (nil = not bound: everything).
func capSet(netCaps map[string]bool) map[string]bool {
	s := map[string]bool{}
	for _, c := range ownCaps {
		s[c] = true
	}
	for _, c := range relayCaps {
		if netCaps == nil || netCaps[c] {
			s[c] = true
		}
	}
	return s
}

// syncCaps tells a cap-notify client what its network now offers. Called
// with the network's mu held.
func (d *Down) syncCaps(netCaps map[string]bool, srv string) {
	if len(netCaps) == 0 {
		return // network not registered yet (reconnecting): wait for its 001
	}
	want := capSet(netCaps)
	d.mu.Lock()
	old := d.offered
	d.offered = want
	notify := d.caps["cap-notify"]
	var add, del []string
	for c := range want {
		if old != nil && !old[c] {
			add = append(add, c)
		}
	}
	for c := range old {
		if !want[c] {
			del = append(del, c)
			if notify { // a client that can't be told keeps what it negotiated
				delete(d.caps, c)
			}
		}
	}
	d.mu.Unlock()
	if !notify || old == nil {
		return
	}
	sort.Strings(add)
	sort.Strings(del)
	if len(del) > 0 {
		d.send(":%s CAP %s DEL :%s", srv, d.curNick(), strings.Join(del, " "))
	}
	if len(add) > 0 {
		d.send(":%s CAP %s NEW :%s", srv, d.curNick(), strings.Join(add, " "))
	}
}

// syncRegValue gives a client the value of account-registration (is an
// email needed…), not known before it was on a network. Caller holds n.mu.
func (d *Down) syncRegValue(n *NetConn, srv string) {
	val := n.regValue()
	d.mu.Lock()
	tell := d.caps["cap-notify"] && d.offered[regCap] && val != d.regVal
	d.regVal = val
	d.mu.Unlock()
	if tell {
		d.send(":%s CAP %s NEW :%s=%s", srv, d.curNick(), regCap, val)
	}
}

// syncDownCaps updates the attached clients after the network's caps
// changed. Called with n.mu held.
func (n *NetConn) syncDownCaps() {
	srv := n.servName
	if srv == "" {
		srv = listenerName
	}
	for d := range n.downs {
		d.syncCaps(n.caps, srv)
		d.syncRegValue(n, srv)
	}
}

// Down is one attached IRC client.
type Down struct {
	away   bool // counted in the user's auto-away client count (under n.mu)
	m      *Manager
	conn   net.Conn
	out    chan string
	closed chan struct{}
	once   sync.Once
	ip     string

	// registration
	nick, userField, pass string
	capNeg                bool
	capEnd                bool
	caps                  map[string]bool
	offered               map[string]bool // caps last offered (LS / NEW / DEL); nil before CAP LS
	saslBuf               string
	authed                bool
	registered            bool
	login, netName        string // from SASL/PASS
	bindID                bool   // netName is from BOUNCER BIND
	denied                string // why a correct login was refused
	client                string

	u      *UserState
	n      *NetConn          // nil = bouncer control connection
	mon    map[string]string // its MONITOR list, folded nick -> nick (under n.mu)
	splits map[string]bool   // netsplit batches it's in the middle of (under n.mu)

	delCode  string // confirms *bouncer's network del
	delNet   int64
	delUntil time.Time

	absent  bool   // it said AWAY *, see preaway.go
	awayMsg string // AWAY before registration
	mu      sync.Mutex
	regVal  string         // value of account-registration it was told
	isSeq   int            // batch references of sendISupport
	pending map[string]int // own lines awaiting their echo (clients without echo-message)

	netsMu sync.Mutex
	nets   map[int64][]netAttr // what it was told of the networks, see syncNets (nil = nothing yet)
}

// ---------- accept / TLS ----------

type certCache struct {
	certFile, keyFile string
	mu                sync.Mutex
	mod               time.Time
	cert              *tls.Certificate
}

func (c *certCache) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, err := os.Stat(c.certFile)
	if err != nil {
		return nil, err
	}
	if c.cert == nil || st.ModTime().After(c.mod) {
		cert, err := tls.LoadX509KeyPair(c.certFile, c.keyFile)
		if err != nil {
			if c.cert != nil {
				return c.cert, nil // keep serving the old one mid-renewal
			}
			return nil, err
		}
		c.cert, c.mod = &cert, st.ModTime()
	}
	return c.cert, nil
}

// fullPath puts the whole path in a file error, so it says where a relative
// one was looked for (the folder LoungeChat runs in, not the config's).
func fullPath(err error) error {
	var pe *fs.PathError
	if !errors.As(err, &pe) {
		return err
	}
	abs, aerr := filepath.Abs(pe.Path)
	if aerr != nil {
		return err
	}
	return &fs.PathError{Op: pe.Op, Path: abs, Err: pe.Err}
}

// RunListener serves the configured IRC listeners until ctx is done.
func (m *Manager) RunListener(ctx context.Context) error {
	cfg := m.cfg.Now().Listener
	var lns []net.Listener
	if cfg.Listen != "" {
		ln, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			return err
		}
		log.Printf("IRC listener on %s (plain)", cfg.Listen)
		lns = append(lns, ln)
	}
	if cfg.ListenTLS != "" {
		if cfg.TLSCert == "" || cfg.TLSKey == "" {
			return errors.New("listener: listen_tls needs tls_cert and tls_key")
		}
		cc := &certCache{certFile: cfg.TLSCert, keyFile: cfg.TLSKey}
		if _, err := cc.get(nil); err != nil {
			return fmt.Errorf("listener: %w", fullPath(err))
		}
		ln, err := tls.Listen("tcp", cfg.ListenTLS, &tls.Config{GetCertificate: cc.get, MinVersion: tls.VersionTLS12})
		if err != nil {
			return err
		}
		log.Printf("IRC listener on %s (TLS)", cfg.ListenTLS)
		lns = append(lns, ln)
	} else if cfg.STS != nil {
		log.Printf("IRC listener: sts is ignored without listen_tls")
	}
	if len(lns) == 0 {
		return nil
	}
	go func() {
		<-ctx.Done()
		for _, ln := range lns {
			ln.Close()
		}
	}()
	var wg sync.WaitGroup
	for _, ln := range lns {
		wg.Add(1)
		go func(ln net.Listener) {
			defer wg.Done()
			for {
				c, err := ln.Accept()
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					time.Sleep(100 * time.Millisecond)
					continue
				}
				go m.serveDown(c)
			}
		}(ln)
	}
	wg.Wait()
	return nil
}

// ---------- login throttle ----------

var (
	downFailMu sync.Mutex
	downFails  = map[string][]time.Time{}
	bcryptSem  = make(chan struct{}, 4)
	preAuthMu  sync.Mutex
	preAuth    = map[string]int{} // unregistered connections per IP
	preAuthAll int
	preWait    = map[string]int{} // connections waiting for one of those places
	preWaitAll int
)

// ipKey buckets IPv6 by /64 (one host can hold a whole /64).
func ipKey(ip string) string {
	if a, err := netip.ParseAddr(ip); err == nil && a.Is6() && !a.Is4In6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return ip
}

// preAuthTake admits an unregistered connection: at most 8 per IP (or /64)
// and 256 overall.
func preAuthTake(ip string) bool {
	preAuthMu.Lock()
	defer preAuthMu.Unlock()
	k := ipKey(ip)
	if preAuth[k] >= 8 || preAuthAll >= 256 {
		return false
	}
	preAuth[k]++
	preAuthAll++
	return true
}

// preAuthWait is preAuthTake for an app that opens all its networks at once:
// the ones too many wait for their turn, up to 64 per IP and 256 overall.
func preAuthWait(ip string, patience time.Duration) bool {
	if preAuthTake(ip) {
		return true
	}
	k := ipKey(ip)
	preAuthMu.Lock()
	full := preWait[k] >= 64 || preWaitAll >= 256
	if !full {
		preWait[k]++
		preWaitAll++
	}
	preAuthMu.Unlock()
	if full {
		return false
	}
	defer func() {
		preAuthMu.Lock()
		if preWait[k]--; preWait[k] <= 0 {
			delete(preWait, k)
		}
		preWaitAll--
		preAuthMu.Unlock()
	}()
	for end := time.Now().Add(patience); time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		if preAuthTake(ip) {
			return true
		}
	}
	return false
}

func preAuthDone(ip string) {
	preAuthMu.Lock()
	defer preAuthMu.Unlock()
	k := ipKey(ip)
	if preAuth[k]--; preAuth[k] <= 0 {
		delete(preAuth, k)
	}
	preAuthAll--
}

func downThrottled(ip string) bool {
	downFailMu.Lock()
	defer downFailMu.Unlock()
	ip = ipKey(ip)
	cut := time.Now().Add(-10 * time.Minute)
	l := downFails[ip][:0]
	for _, t := range downFails[ip] {
		if t.After(cut) {
			l = append(l, t)
		}
	}
	if len(l) == 0 {
		delete(downFails, ip)
		return false
	}
	downFails[ip] = l
	return len(l) >= 10
}

func downFail(ip string) {
	downFailMu.Lock()
	downFails[ipKey(ip)] = append(downFails[ipKey(ip)], time.Now())
	if len(downFails) > 100000 { // rotating addresses: forget the oldest state
		clear(downFails)
	}
	downFailMu.Unlock()
}

// ---------- connection ----------

func (m *Manager) serveDown(c net.Conn) {
	ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	d := &Down{m: m, conn: c, out: make(chan string, 2048), closed: make(chan struct{}), ip: ip,
		caps: map[string]bool{}, pending: map[string]int{}}
	go d.writer()
	defer func() {
		d.close()
		if d.u != nil {
			d.u.dropDown(d)
		}
	}()
	if downThrottled(ip) {
		d.sendRaw("ERROR :Too many failed logins, try again later")
		return
	}
	if !preAuthWait(ip, 30*time.Second) {
		d.sendRaw("ERROR :Too many connections from your address")
		return
	}
	counted := true
	defer func() {
		if counted {
			preAuthDone(ip)
		}
	}()
	r := bufio.NewReaderSize(c, 8192)
	readLine := func() (string, error) {
		// at most 8 KiB per line: ReadSlice never grows the buffer
		b, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			return "", errors.New("line too long")
		}
		return string(b), err
	}
	reg := time.Now().Add(60 * time.Second)
	lastIn := time.Now()
	pinged := false
	for {
		dl := time.Now().Add(90 * time.Second)
		if !d.registered {
			dl = reg
		}
		c.SetReadDeadline(dl)
		line, err := readLine()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && d.registered && !pinged && time.Since(lastIn) < 200*time.Second {
				pinged = true
				d.send(":%s PING :%s", d.servName(), listenerName)
				continue
			}
			return
		}
		lastIn, pinged = time.Now(), false
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		if len(line) > 8191 {
			line = line[:8191]
		}
		// we announce UTF8ONLY; anything else is repaired, as from the network
		msg, err := irc.ParseMessage(fixUTF8(line, charmap.Windows1252))
		if err != nil {
			continue
		}
		if !d.handle(msg) {
			return
		}
		if counted && d.registered {
			counted = false
			preAuthDone(ip)
		}
	}
}

func (d *Down) writer() {
	w := bufio.NewWriter(d.conn)
	for {
		select {
		case l := <-d.out:
			d.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
			w.WriteString(l)
			w.WriteString("\r\n")
			for more := true; more; {
				select {
				case l := <-d.out:
					w.WriteString(l)
					w.WriteString("\r\n")
				default:
					more = false
				}
			}
			if w.Flush() != nil {
				d.close()
				return
			}
		case <-d.closed:
			return
		}
	}
}

func (d *Down) close() {
	d.once.Do(func() {
		close(d.closed)
		d.mu.Lock()
		n := d.n
		d.mu.Unlock()
		if n != nil {
			// may be called with n.mu held (a full queue in forwardDown):
			// remove ourselves later instead of locking here
			go func() {
				n.mu.Lock()
				delete(n.downs, d)
				n.syncMonitor()
				counted := d.away
				d.away = false
				n.mu.Unlock()
				if counted {
					n.u.ircClient(-1)
				}
			}()
		}
		// let queued lines (e.g. ERROR) go out
		time.AfterFunc(200*time.Millisecond, func() { d.conn.Close() })
	})
}

func (d *Down) sendRaw(l string) {
	select {
	case d.out <- l:
	case <-d.closed:
	default:
		log.Printf("listener: %s too slow, dropping", d.ip)
		d.close()
	}
}

func (d *Down) send(format string, a ...any) { d.sendRaw(fmt.Sprintf(format, a...)) }

func (d *Down) servName() string {
	if d.n != nil {
		d.n.mu.Lock()
		defer d.n.mu.Unlock()
		if d.n.servName != "" {
			return d.n.servName
		}
	}
	return listenerName
}

func (d *Down) curNick() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.nick == "" {
		return "*"
	}
	return d.nick
}

func (d *Down) setNick(nick string) {
	d.mu.Lock()
	d.nick = nick
	d.mu.Unlock()
}

func (d *Down) numeric(code string, params ...string) {
	ps := append([]string{d.curNick()}, params...)
	last := len(ps) - 1
	ps[last] = ":" + ps[last]
	d.send(":%s %s %s", d.servName(), code, strings.Join(ps, " "))
}

// ---------- registration ----------

func (d *Down) handle(m *irc.Message) bool {
	if !d.registered {
		return d.register(m)
	}
	switch m.Command {
	case "PING":
		d.send(":%s PONG %s :%s", d.servName(), d.servName(), m.Trailing())
		return true
	case "PONG":
		return true
	case "QUIT":
		d.sendRaw("ERROR :Closing link")
		return false
	case "CAP":
		d.capCmd(m)
		return true
	case "BOUNCER":
		d.bouncer(m)
		return true
	case "ISUPPORT":
		d.isupportCmd()
		return true
	case "AWAY":
		if d.awayCmd(m) {
			return true
		}
	}
	if d.bouncerMsg(m) {
		return true
	}
	if d.n != nil {
		switch m.Command {
		case "CHATHISTORY":
			d.chathistory(m)
			return true
		case "MARKREAD":
			d.markread(m)
			return true
		case "REGISTER", "VERIFY":
			if d.hasCap(regCap) {
				d.regCmd(m)
				return true
			}
		}
	}
	if d.n == nil {
		d.numeric("421", m.Command, "This connection isn't bound to a network (use BOUNCER BIND or log in as user/network)")
		return true
	}
	return d.upstream(m)
}

func (d *Down) register(m *irc.Message) bool {
	switch m.Command {
	case "CAP":
		d.capCmd(m)
	case "PASS":
		d.pass = m.Param(0)
	case "NICK":
		d.setNick(ircWord(m.Param(0)))
	case "USER":
		d.userField = m.Param(0)
	case "AUTHENTICATE":
		if !d.saslStep(m) {
			return false
		}
	case "BOUNCER":
		d.bouncer(m)
	case "ISUPPORT":
		d.isupportCmd()
	case "REGISTER", "VERIFY":
		d.regCmd(m)
	case "AWAY":
		if !d.awayCmd(m) {
			d.numeric("451", "You have not registered")
		}
	case "PING":
		d.send("PONG :%s", m.Trailing())
	case "QUIT":
		return false
	default:
		d.numeric("451", "You have not registered")
	}
	if d.curNick() == "*" || d.userField == "" || (d.capNeg && !d.capEnd) {
		return true
	}
	if !d.authed {
		// PASS user[/net][@client]:password, or PASS password + USER user[/net]
		login, pw := d.userField, d.pass
		if l, p, ok := strings.Cut(d.pass, ":"); ok {
			login, pw = l, p
		}
		if pw == "" || !d.checkLogin(login, pw) {
			why := d.denied
			if why == "" {
				why = "Password incorrect (use SASL PLAIN or PASS user/network:password)"
			}
			d.numeric("464", why)
			d.sendRaw("ERROR :Access denied")
			return false
		}
	}
	d.registered = true
	if !d.welcome() {
		return false
	}
	d.syncNets(true)
	return true
}

func parseLogin(s string) (user, network, client string) {
	s, client, _ = strings.Cut(s, "@")
	user, network, _ = strings.Cut(s, "/")
	return
}

func (d *Down) checkLogin(login, pw string) bool {
	if downThrottled(d.ip) {
		return false
	}
	bcryptSem <- struct{}{} // bounded parallel password checks
	defer func() { <-bcryptSem }()
	if !d.m.cfg.Now().Private.Enabled { // guest-only server: no account logins
		return false
	}
	user, netName, client := parseLogin(login)
	u, err := d.m.store.UserByName(context.Background(), user)
	hash := []byte(dummyDownHash)
	if err == nil {
		hash = []byte(u.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(pw)) != nil || err != nil {
		downFail(d.ip)
		return false
	}
	if d.netName == "" {
		d.netName = netName
	}
	if d.client == "" {
		d.client = client
	}
	if u.SuspendedAt > 0 {
		d.denied = "This account is suspended"
		if u.SuspendReason != "" {
			d.denied += ": " + u.SuspendReason
		}
		return false
	}
	us, err := d.m.User(u)
	if err != nil || !us.addDown(d) {
		return false
	}
	us.markUsed()
	us.noteAddr(d.ip)
	d.u, d.authed, d.login = us, true, u.Username
	return true
}

// bcrypt of a random string, so unknown users take as long as known ones.
var dummyDownHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte(strconv.FormatInt(time.Now().UnixNano(), 36)), bcrypt.DefaultCost)
	return string(h)
}()

func (d *Down) saslStep(m *irc.Message) bool {
	arg := m.Param(0)
	if d.authed {
		d.numeric("907", "You have already authenticated using SASL")
		return true
	}
	if strings.EqualFold(arg, "PLAIN") && d.saslBuf == "" {
		d.saslBuf = "\x00" // started
		d.sendRaw("AUTHENTICATE +")
		return true
	}
	if d.saslBuf == "" {
		d.numeric("908", "PLAIN", "are available SASL mechanisms")
		d.numeric("904", "SASL authentication failed")
		return true
	}
	if arg == "*" {
		d.saslBuf = ""
		d.numeric("906", "SASL authentication aborted")
		return true
	}
	if arg != "+" {
		d.saslBuf += arg
	}
	if len(d.saslBuf) > 2048 {
		d.saslBuf = ""
		d.numeric("904", "SASL message too long")
		return true
	}
	if len(arg) == 400 {
		return true // more chunks follow
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(d.saslBuf, "\x00"))
	d.saslBuf = ""
	parts := strings.Split(string(raw), "\x00")
	if err != nil || len(parts) != 3 || !d.checkLogin(parts[1], parts[2]) {
		if d.denied != "" {
			d.numeric("904", d.denied)
		} else {
			d.numeric("904", "SASL authentication failed")
		}
		return !downThrottled(d.ip)
	}
	d.numeric("900", d.curNick()+"!"+d.login+"@"+listenerName, d.login, "You are now logged in as "+d.login)
	d.numeric("903", "SASL authentication successful")
	return true
}

func (d *Down) capCmd(m *irc.Message) {
	sub := strings.ToUpper(m.Param(0))
	switch sub {
	case "LS":
		if !d.registered {
			d.capNeg = true
		}
		var netCaps map[string]bool
		reg := ""
		if n := d.net(); n != nil {
			n.mu.Lock()
			reg = n.regValue()
			netCaps = maps.Clone(n.caps)
			n.mu.Unlock()
		}
		set := capSet(netCaps)
		d.mu.Lock()
		d.offered = set
		v, _ := strconv.Atoi(m.Param(1))
		if v >= 302 {
			d.caps["cap-notify"] = true // implied by CAP LS 302
		}
		d.mu.Unlock()
		var l []string
		for _, c := range ownCaps {
			if v < 302 { // values came with version 302
				c, _, _ = strings.Cut(c, "=")
			}
			if set[c] || c == "sasl" {
				l = append(l, c)
			}
		}
		for _, c := range relayCaps {
			if set[c] {
				if c == regCap && reg != "" && v >= 302 {
					c += "=" + reg
				}
				l = append(l, c)
			}
		}
		if sts := d.stsValue(); sts != "" && v >= 302 {
			l = append(l, sts)
		}
		d.send(":%s CAP %s LS :%s", d.servName(), d.curNick(), strings.Join(l, " "))
	case "LIST":
		var l []string
		for c := range d.caps {
			l = append(l, c)
		}
		sort.Strings(l)
		d.send(":%s CAP %s LIST :%s", d.servName(), d.curNick(), strings.Join(l, " "))
	case "REQ":
		req := strings.Fields(m.Trailing())
		ok := true
		d.mu.Lock()
		offered := d.offered
		d.mu.Unlock()
		if offered == nil {
			offered = capSet(nil)
		}
		for _, c := range req {
			name := strings.TrimPrefix(c, "-")
			if !offered[name] && !(name == "sasl" && offered["sasl=PLAIN"]) {
				ok = false
			}
		}
		if !ok {
			d.send(":%s CAP %s NAK :%s", d.servName(), d.curNick(), m.Trailing())
			return
		}
		d.mu.Lock()
		for _, c := range req {
			if strings.HasPrefix(c, "-") {
				delete(d.caps, c[1:])
			} else {
				d.caps[c] = true
			}
		}
		d.mu.Unlock()
		d.send(":%s CAP %s ACK :%s", d.servName(), d.curNick(), m.Trailing())
		if d.registered {
			d.syncNets(true) // bouncer-networks-notify may be new
			d.recount()      // passive too
		}
	case "END":
		d.capEnd = true
	}
}

// net is the network the client is bound to, if any.
func (d *Down) net() *NetConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.n
}

func (d *Down) hasCap(c string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.caps[c]
}

// cleanNet is a network's name as people can type it in a login or command:
// lower case, "_" for spaces and signs.
func cleanNet(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(".-_", r) {
			return r
		}
		return '_'
	}, strings.ToLower(s))
}

// netNamed finds a network by its name only, exactly or as typed.
func (u *UserState) netNamed(s string) *NetConn {
	nets := u.netList()
	for _, n := range nets {
		if strings.EqualFold(n.name(), s) {
			return n
		}
	}
	for _, n := range nets {
		if cleanNet(n.name()) == cleanNet(s) {
			return n
		}
	}
	return nil
}

// findNet matches a network by name or id. Names go first: one may be a
// number.
func (u *UserState) findNet(s string) *NetConn {
	if n := u.netNamed(s); n != nil {
		return n
	}
	nets := u.netList()
	for _, n := range nets {
		if strconv.FormatInt(n.cfg.ID, 10) == s {
			return n
		}
	}
	ascii := func(r rune) rune { // for apps that can't type the name
		if r > unicode.MaxASCII {
			return '_'
		}
		return r
	}
	if strings.Map(ascii, s) != s {
		return nil // typed in full, and there's none
	}
	for _, n := range nets {
		if strings.Map(ascii, cleanNet(n.name())) == cleanNet(s) {
			return n
		}
	}
	return nil
}

// wantedNet is the network the login or BOUNCER BIND asked for. BIND gives
// an id, also when another network has that number for a name.
func (d *Down) wantedNet() *NetConn {
	if d.bindID {
		if id, err := strconv.ParseInt(d.netName, 10, 64); err == nil {
			return d.u.net(id)
		}
	}
	return d.u.findNet(d.netName)
}

func (d *Down) welcome() bool {
	if d.netName != "" {
		d.setNet(d.wantedNet())
		if d.n == nil {
			d.numeric("464", "No network called "+d.netName)
			d.sendRaw("ERROR :Unknown network")
			return false
		}
	} else if !d.hasCap("soju.im/bouncer-networks") {
		nets := d.u.netList()
		if len(nets) == 0 {
			d.sendRaw("ERROR :No networks yet; add one in the web interface")
			return false
		}
		d.setNet(nets[0])
	}
	if d.n == nil { // bouncer control connection
		d.numeric("001", d.m.welcome("", d.login))
		d.numeric("002", "Your host is "+listenerName)
		d.numeric("003", "This server was created at some point")
		d.numeric("004", listenerName, "loungechat", "i", "")
		d.sendISupport(listenerName, controlTokens)
		d.numeric("422", "No MOTD")
		return true
	}
	d.attach()
	if d.awayMsg != "" {
		d.n.send("AWAY :" + ircSafe(d.awayMsg))
	}
	return true
}

func (m *Manager) brandName() string { return oneLine(m.cfg.Now().Branding.DisplayName()) }

// welcome is the 001 text for an IRC app: [branding] welcome_message, or
// "Welcome to <name>". network is "" on the bouncer's control connection.
func (m *Manager) welcome(network, nick string) string {
	s := oneLine(m.cfg.Now().Branding.WelcomeMessage)
	if s == "" {
		s = "Welcome to {name} ({network}), {nick}"
		if network == "" {
			s = "Welcome to {name}, {nick}"
		}
	}
	return ircSafe(strings.NewReplacer("{name}", m.brandName(), "{network}", network, "{nick}", nick).Replace(s))
}

// attach registers the client on its network and replays the state. Both
// happen under n.mu, so no upstream line can slip in between.
func (d *Down) attach() {
	n := d.n
	n.mu.Lock()
	defer n.mu.Unlock()
	nick := n.nick
	srv := n.servName
	if srv == "" {
		srv = listenerName
	}
	num := func(code string, params ...string) {
		ps := append([]string{nick}, params...)
		ps[len(ps)-1] = ":" + ps[len(ps)-1]
		d.send(":%s %s %s", srv, code, strings.Join(ps, " "))
	}
	if old := d.curNick(); old != "*" && old != nick {
		// some clients only learn their nick from NICK, not from 001
		defer d.send(":%s NICK :%s", old, nick)
	}
	d.setNick(nick)
	num("001", d.m.welcome(n.cfg.Name, nick))
	num("002", "Your host is "+srv+", via "+d.m.brandName())
	num("003", "This server was created at some point")
	num("004", srv, "loungechat", "iowx", "")
	d.sendISupport(srv, n.allTokens())
	num("422", "MOTD not replayed by "+d.m.brandName())
	if !n.connected {
		d.send(":%s NOTICE %s :%s isn't connected to %s right now", listenerName, nick, d.m.brandName(), n.cfg.Name)
	}
	self := nick + "!" + n.hosts[fold(nick)]
	if n.hosts[fold(nick)] == "" {
		self = nick + "!" + listenerName + "@" + listenerName
	}
	if n.connected {
		var chans []*bufState
		for _, b := range n.buffers {
			if b.Kind == "channel" && b.Joined {
				chans = append(chans, b)
			}
		}
		sort.Slice(chans, func(i, j int) bool { return chans[i].Name < chans[j].Name })
		uhNames := d.hasCap("userhost-in-names")
		multi := d.hasCap("multi-prefix")
		for _, b := range chans {
			d.send(":%s JOIN %s", self, b.Name)
			if b.Topic != "" {
				num("332", b.Name, b.Topic)
			}
			var names []string
			for _, cu := range b.Users {
				p := cu.Prefix
				if !multi && len(p) > 1 {
					p = p[:1]
				}
				name := cu.Nick
				if uhNames && n.hosts[fold(cu.Nick)] != "" {
					name += "!" + n.hosts[fold(cu.Nick)]
				}
				names = append(names, p+name)
			}
			sort.Strings(names)
			for len(names) > 0 {
				line, k := "", 0
				for k < len(names) && len(line)+len(names[k]) < 400 {
					line += names[k] + " "
					k++
				}
				num("353", "=", b.Name, strings.TrimSpace(line))
				names = names[k:]
			}
			if d.hasCap("draft/read-marker") { // before RPL_ENDOFNAMES, as the spec requires
				d.sendRaw(d.markLine(n, b))
			}
			num("366", b.Name, "End of /NAMES list")
		}
		// clients without chathistory get what they haven't read yet
		if !d.hasCap("draft/chathistory") {
			for _, b := range chans {
				d.replayUnread(n, b)
			}
			for _, b := range n.buffers {
				if b.Kind == "query" {
					d.replayUnread(n, b)
				}
			}
		}
	}
	if n.downs == nil {
		n.downs = map[*Down]bool{}
	}
	select {
	case <-d.closed:
		return // went away during the replay
	default:
	}
	n.downs[d] = true
	d.syncCaps(n.caps, srv) // CAP DEL what this network lacks
	d.syncRegValue(n, srv)
	d.count(d.present())
	log.Printf("listener: %s attached to %s (%s)", d.login, n.cfg.Name, d.ip)
}

// ---------- soju.im/bouncer-networks ----------

func (d *Down) bouncer(m *irc.Message) {
	sub := strings.ToUpper(m.Param(0))
	switch sub {
	case "LISTNETWORKS":
		if d.u == nil {
			return
		}
		d.sendNets(d.u.netEntries())
	case "BIND":
		if d.registered {
			d.send(":%s FAIL BOUNCER REGISTRATION_IS_COMPLETED BIND :Too late to bind", d.servName())
			return
		}
		d.netName, d.bindID = m.Param(1), true
	default:
		d.send(":%s FAIL BOUNCER UNKNOWN_COMMAND %s :Manage networks in %s's web interface", d.servName(), sub, d.m.brandName())
	}
}

func escTag(s string) string {
	r := strings.NewReplacer(";", "\\:", " ", "\\s", "\\", "\\\\", "\r", "\\r", "\n", "\\n")
	return r.Replace(s)
}

// ---------- downstream -> upstream ----------

func (d *Down) upstream(m *irc.Message) bool {
	n := d.n
	switch m.Command {
	case "PRIVMSG", "NOTICE", "TAGMSG":
		if !d.hasCap("echo-message") && m.Command != "TAGMSG" {
			d.mu.Lock()
			d.pending[fold(m.Param(0))+"\x00"+m.Trailing()]++
			d.mu.Unlock()
		}
	case "NICK":
		n.mu.Lock()
		n.keepOff = true
		n.wantNick = m.Param(0)
		n.mu.Unlock()
	case "MONITOR":
		if d.monitorCmd(m) {
			return true
		}
	case "BATCH":
		return true // multiline isn't offered to clients
	case "AUTHENTICATE":
		d.numeric("907", "You have already authenticated using SASL")
		return true
	case "USER", "PASS":
		d.numeric("462", "You may not reregister")
		return true
	}
	// keep only client tags (+...) upstream
	out := m.Copy()
	for k := range out.Tags {
		if !strings.HasPrefix(k, "+") {
			delete(out.Tags, k)
		}
	}
	out.Prefix = nil
	n.mu.Lock()
	if r := n.newRoute(m); r != nil {
		r.d = d
		n.routes = append(n.routes, r)
	}
	n.mu.Unlock()
	if err := n.send(out.String()); err != nil {
		d.send(":%s NOTICE %s :%s", listenerName, d.curNick(), err)
	}
	return true
}

// ---------- upstream -> downstream ----------

var notForwarded = map[string]bool{
	"PING": true, "PONG": true, "CAP": true, "AUTHENTICATE": true, "BATCH": true,
	"001": true, "002": true, "003": true, "004": true, "005": true, "375": true, "372": true, "376": true, "422": true,
	"900": true, "901": true, "902": true, "903": true, "904": true, "905": true, "906": true, "907": true, "908": true,
	"251": true, "252": true, "253": true, "254": true, "255": true, "265": true, "266": true, "250": true,
}

// forwardDown sends an upstream line to the attached clients. Called with
// n.mu held, at the end of handle.
func (n *NetConn) forwardDown(m *irc.Message) {
	drop := n.dropDown
	n.dropDown = false
	if m.Command == "001" { // reconnected upstream, maybe with another nick
		n.syncDownCaps() // its caps may differ from last time
		for d := range n.downs {
			if old := d.curNick(); old != n.nick {
				d.send(":%s NICK :%s", old, n.nick)
				d.setNick(n.nick)
			}
		}
	}
	if m.Command == "BATCH" && !drop {
		n.forwardSplit(m)
	}
	if len(n.downs) == 0 || drop || notForwarded[m.Command] {
		return
	}
	if ref := m.Tags["batch"]; ref != "" {
		if bi := n.batches[ref]; bi != nil && bi.typ == "chathistory" {
			return // LoungeChat's own gap fill
		}
	}
	for _, l := range n.singleLines(m) {
		n.forwardLine(l)
	}
}

func (n *NetConn) forwardLine(m *irc.Message) {
	self := m.Prefix != nil && fold(m.Prefix.Name) == fold(n.nick)
	for d := range n.downs {
		if self && (m.Command == "PRIVMSG" || m.Command == "NOTICE") && !d.hasCap("echo-message") {
			key := fold(m.Param(0)) + "\x00" + m.Trailing()
			d.mu.Lock()
			if d.pending[key] > 0 {
				d.pending[key]--
				d.mu.Unlock()
				continue // the client already shows its own line
			}
			d.mu.Unlock()
		}
		if l := d.adapt(m); l != "" {
			if m.Command == "366" && d.hasCap("draft/read-marker") { // after our JOIN: MARKREAD comes first
				if b := n.buffers[fold(m.Param(1))]; b != nil && b.Kind == "channel" {
					d.sendRaw(d.markLine(n, b))
				}
			}
			if m.Command == "NICK" && self {
				d.setNick(n.nick)
			}
			d.sendRaw(l)
		}
	}
}

// adapt rewrites a line for one client's capabilities ("" = don't send).
func (d *Down) adapt(m *irc.Message) string {
	switch m.Command {
	case "AWAY":
		if !d.hasCap("away-notify") {
			return ""
		}
	case "ACCOUNT":
		if !d.hasCap("account-notify") {
			return ""
		}
	case "CHGHOST":
		if !d.hasCap("chghost") {
			return ""
		}
	case "SETNAME":
		if !d.hasCap("setname") {
			return ""
		}
	case "INVITE":
		if !d.hasCap("invite-notify") && fold(m.Param(0)) != fold(d.curNick()) {
			return ""
		}
	case "TAGMSG":
		if !d.hasCap("message-tags") {
			return ""
		}
	}
	out := m.Copy()
	if m.Command == "JOIN" && len(out.Params) > 1 && !d.hasCap("extended-join") {
		out.Params = out.Params[:1]
	}
	tags := irc.Tags{}
	if d.hasCap("message-tags") {
		for k, v := range m.Tags {
			if k != "batch" && k != "label" {
				tags[k] = v
			}
		}
	} else if d.hasCap("account-tag") && m.Tags["account"] != "" {
		tags["account"] = m.Tags["account"]
	}
	if ref := m.Tags["batch"]; d.splits[ref] {
		tags["batch"] = splitRef + ref
	}
	if d.hasCap("server-time") {
		if t := m.Tags["time"]; t != "" {
			tags["time"] = t
		} else {
			tags["time"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		}
	} else {
		delete(tags, "time")
	}
	out.Tags = tags
	return out.String()
}

// setNet binds the client to a network (d.n is read by close() from the
// writer goroutine).
func (d *Down) setNet(n *NetConn) {
	d.mu.Lock()
	d.n = n
	d.mu.Unlock()
}

package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"loungechat/internal/i18n"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
	"gopkg.in/irc.v4"

	"loungechat/internal/store"
)

var wantedCaps = []string{"server-time", "message-tags", "batch", "draft/chathistory", "away-notify", "chghost", "multi-prefix",
	"echo-message", "extended-join", "account-notify", "cap-notify", "userhost-in-names", "sasl",
	"draft/metadata", "draft/metadata-notify-2", "draft/oper-tag", "oper-tag",
	// offered to attached IRC clients, so asked for here too
	"invite-notify", "setname", "account-tag", "standard-replies", "extended-monitor", "draft/multiline", "labeled-response", extISupport, preAway, regCap}

// member is someone in a channel, as kept in memory; the rest of what's known
// about them is per network (NetConn.hosts, away, people).
type member struct{ Nick, Prefix string }

// chanUser is one member of a channel, as browsers get them.
type chanUser struct {
	Nick   string `json:"nick"`
	Prefix string `json:"prefix"`         // e.g. "@" or "@+" with multi-prefix
	Host   string `json:"host,omitempty"` // user@host when known (hover in the user list)
	Away   bool   `json:"away,omitempty"` // shown faded, as IRCCloud does
}

// bufState is the live (non-persisted) state of a buffer.
type bufState struct {
	*store.Buffer
	Topic string
	Users map[string]*member // key: casefolded nick
	In    bool               // channel: actually in it on this connection (Joined = want to be)
}

// NetConn is one user's always-on connection to one IRC network.
type NetConn struct {
	enc     atomic.Pointer[encCfg] // fallback/send encoding (encoding.go)
	avatars map[string]string      // folded nick → avatar URL (draft/metadata)
	u       *UserState
	cfg     *store.Network
	pos     int          // sidebar order (guarded by u.mu; see SetNetworkOrder)
	rawSubs atomic.Int32 // browser windows showing this network's raw log
	rawIn   []byte       // partial inbound line for the raw log (reader goroutine only)

	mu           sync.Mutex
	conn         *irc.Conn
	raw          transport
	connected    bool
	liveKey      string // our entry in Manager.live ("" = none)
	quitting     bool   // stop() sent QUIT: don't reconnect when the server closes
	nick         string
	caps         map[string]bool
	prefixes     string // mode chars, e.g. "ov"
	prefixSym    string // symbols, e.g. "@+"
	chanTypes    string
	failed       bool        // the last connection or attempt ended in an error
	botMode      byte        // ISUPPORT BOT=<mode> (user mode marking bots), 0 if none
	icon         string      // the network's icon (ISUPPORT draft/ICON)
	lsCaps       []string    // accumulated CAP LS entries
	serverCaps   []string    // what the server offered at connect (for /cap)
	outq         chan string // user-originated lines, paced by the send queue
	chLimit      int         // ISUPPORT CHATHISTORY (0 = unlimited/unknown)
	batches      map[string]*batchInfo
	multiNow     *multiMsg            // the multiline message being handled
	multiSeq     int                  // reference of the last one we sent
	labels       map[string]*labelReq // what was typed and not answered yet, see labels.go
	splitOut     map[string]splitGone // who left in a netsplit, see netsplit.go
	monitoring   map[string]string    // folded nicks on the network's MONITOR list: "on", "off", "" = not said yet
	monLimit     int                  // ISUPPORT MONITOR=<limit>, 0 = none
	stsUpgrade   int                  // next connection: TLS on this port, see sts.go
	stsPort      int                  // port of a TLS connection with a verified certificate, 0 = not one
	tlsNow       bool                 // this connection is encrypted
	tlsShown     bool                 // what the browsers were told of it
	stsHinted    bool                 // said why a plain connection is refused
	labelSeq     int
	multiOut     []multiSent          // sent, not echoed yet
	gapAsked     map[*bufState]bool   // gap fill requested this connection
	remoteDone   map[*bufState]bool   // server has nothing older
	olderPending map[string]bool      // BEFORE requests in flight, by folded target
	buffers      map[string]*bufState // key: casefolded name ("*" = server buffer)
	byID         map[int64]*bufState
	whoisTo      map[string]whoisReq  // folded nick → buffer the /whois was typed in
	modeTo       map[string]modeReq   // folded channel → the tab /mode #chan was typed in
	modesTo      map[string]time.Time // folded channel → when the channel menu asked for its modes
	bansTo       map[string]*banReq   // folded channel → /banlist waiting for its replies

	// authentication / nick upkeep, reset per connection
	hasCert     bool     // a client certificate went out with the TLS handshake
	saslMech    string   // EXTERNAL | SCRAM-SHA-256 | PLAIN | ""
	saslNext    []string // what to try next, see startSASL
	saslIn      string   // a long AUTHENTICATE, so far
	saslAbort   bool     // we stopped it ourselves
	scram       *scram
	preAwaySent bool                 // marked away before registration, see preaway.go
	reg         *regReq              // account being registered, see register.go
	regShown    string               // what the browsers know of regInfo
	awayAsked   labelReq             // /away or /back typed, its answer goes to that tab
	utf8Only    bool                 // ISUPPORT UTF8ONLY
	saslOK      bool                 // logged in through SASL
	nsAlias     string               // services alias in use for IDENTIFY ("NS", then "NICKSERV")
	monitor     bool                 // ISUPPORT MONITOR
	whox        bool                 // ISUPPORT WHOX
	tagDeny     string               // ISUPPORT CLIENTTAGDENY
	whoQ        map[string]bool      // folded channels with LoungeChat's own WHO (bot flags) pending
	keepOff     bool                 // keepnick stood down for this connection (forced rename or /nick)
	active      bool                 // started and not stopped: connected, connecting or waiting to reconnect
	tries       int                  // connection attempts, to rotate through the server's addresses
	lastIP      string               // server address that last sent a welcome ("" = none)
	lastIPRead  bool                 // lastIP loaded from the database
	connIP      string               // address of the current connection
	localIP     string               // our own address on it
	welcomed    bool                 // the current connection got 001
	routes      []*route             // attached clients' queries waiting for replies
	cloud       map[string]string    // folded nick → IRCCloud avatar URL (from the ident)
	bots        map[string]bool      // folded nicks seen with the IRCv3 bot tag or RPL_WHOISBOT
	opers       map[string]bool      // folded nicks of IRC operators (WHO "*" flag, RPL_WHOISOPERATOR)
	away        map[string]bool      // folded nicks known to be away (WHOX G flag, away-notify)
	topicSeen   map[string]string    // last topic shown per channel (folded name)
	topicQ      map[string]bool      // channels whose next 332/333 should be shown
	namesTo     map[string]*bufState // where an asked-for /names reply goes
	namesList   map[string][]string  // its entries so far, until 366
	topicTo     map[string]*bufState // where an asked-for topic reply goes (the tab /topic was typed in)
	wantNick    string               // nick asked for with /nick; saved as the network's nick once the server confirms it
	pmReplied   map[string]bool      // PM blocker auto-reply sent, by folded nick
	pmLastReply time.Time            // last PM blocker auto-reply (global cooldown)

	ignores   []store.Ignore
	ignLoaded bool
	hosts     map[string]string  // folded nick -> user@host, for ignore masks
	people    map[string]*person // folded nick -> real name / account, for the nick card
	swept     time.Time          // last sweep of these, see forget.go
	kicked    map[string]kickedHost
	curIgn    string // ignore mask of the sender of the line being handled
	curFrom   string
	lastCTCP  time.Time
	kicks     map[string][]time.Time // auto-rejoin backoff, by folded channel

	// IRC listener: attached downstream clients and what they need on attach
	downs    map[*Down]bool
	servName string   // upstream server name (001 prefix)
	isupport []string // upstream ISUPPORT tokens
	rb       reqBot   // answering !request, see requests.go
	dropDown bool     // the line being handled must not reach downstream clients

	life   sync.Mutex        // one start/stop at a time; guards cancel and done
	rnWho  map[string]string // real names from our WHO, sent in one event at its end
	cancel context.CancelFunc
	done   chan struct{}
}

func fold(s string) string { return strings.ToLower(s) } // rfc1459 subtleties ignored for now

func (n *NetConn) isChannel(name string) bool {
	return name != "" && strings.ContainsRune(n.chanTypes, rune(name[0]))
}

func newNetConn(u *UserState, cfg *store.Network, bufs []*store.Buffer) *NetConn {
	n := &NetConn{u: u, cfg: cfg, pos: cfg.Position, nick: cfg.Nick, chanTypes: "#&", prefixes: "ov", prefixSym: "@+",
		buffers: map[string]*bufState{}, byID: map[int64]*bufState{}, topicSeen: map[string]string{}, topicQ: map[string]bool{}, topicTo: map[string]*bufState{}, namesTo: map[string]*bufState{}, namesList: map[string][]string{}}
	n.setEnc(cfg.Encoding, cfg.EncodeOut)
	for _, b := range bufs {
		bs := &bufState{Buffer: b, Users: map[string]*member{}}
		n.buffers[fold(b.Name)] = bs
		n.byID[b.ID] = bs
		if b.TopicSeen != "" {
			n.topicSeen[fold(b.Name)] = b.TopicSeen
		}
	}
	if n.buffers["*"] == nil {
		n.getBuffer("*", "server")
	}
	return n
}

// getBuffer finds or creates a buffer. Caller must hold n.mu (or be in init).
func (n *NetConn) getBuffer(name, kind string) *bufState {
	key := fold(name)
	if b := n.buffers[key]; b != nil {
		return b
	}
	b := &store.Buffer{NetworkID: n.cfg.ID, Name: name, Kind: kind}
	if err := n.u.m.store.CreateBuffer(context.Background(), b, key); err != nil {
		log.Printf("create buffer %s: %v", name, err)
	}
	bs := &bufState{Buffer: b, Users: map[string]*member{}}
	n.buffers[key] = bs
	n.byID[b.ID] = bs
	if kind == "query" {
		n.syncMonitor()
	}
	if n.done != nil { // only announce after startup
		n.u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: n.bufferInfo(bs)})
	}
	return bs
}

// running says whether the connection loop is on. It waits for a stop
// in progress, so a /connect right after /disconnect starts again.
func (n *NetConn) running() bool {
	n.life.Lock()
	defer n.life.Unlock()
	return n.cancel != nil
}

func (n *NetConn) start() {
	n.life.Lock()
	defer n.life.Unlock()
	if n.cancel != nil || n.u.gone.Load() {
		return
	}
	n.mu.Lock()
	cfg := *n.cfg
	err := n.u.m.applyLock(&cfg)
	if err == nil {
		*n.cfg = cfg // the admin may have moved the network to another server
	}
	n.mu.Unlock()
	if err != nil {
		n.statusL("Not connecting: {error}", "error", err.Error())
		n.mu.Lock()
		n.active = false
		n.mu.Unlock()
		n.statusEvent()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	n.done = make(chan struct{})
	n.mu.Lock()
	n.active, n.quitting = true, false
	n.mu.Unlock()
	n.statusEvent()
	go n.loop(ctx)
}

// statusEvent tells the browsers whether the network is connected and
// whether LoungeChat is trying to be (connecting or waiting to reconnect).
func (n *NetConn) statusEvent() {
	n.mu.Lock()
	c, a, f, nick := n.connected, n.active, n.failed, n.nick
	n.mu.Unlock()
	n.u.broadcast(Event{Type: "network_status", NetworkID: n.cfg.ID, Connected: &c, Active: &a, Failed: &f, Nick: nick})
}

func (n *NetConn) stop(quitMsg string) {
	n.life.Lock()
	defer n.life.Unlock()
	n.stopLocked(quitMsg)
}

// stopIfOff is /disconnect's stop, run in the background: a /connect sent
// since then wins, or a late stop would close the new connection.
func (n *NetConn) stopIfOff(quitMsg string) {
	n.life.Lock()
	defer n.life.Unlock()
	n.mu.Lock()
	on := n.cfg.Enabled
	n.mu.Unlock()
	if !on {
		n.stopLocked(quitMsg)
	}
}

// stopLocked needs n.life.
func (n *NetConn) stopLocked(quitMsg string) {
	if n.cancel == nil {
		return
	}
	// Send QUIT and let the server close the connection, so it reads the
	// reason: closing our end right away (or cancelling, which closes it)
	// can reset the connection first, and others then see "Connection
	// closed". The loop sees quitting and won't reconnect.
	n.mu.Lock()
	n.quitting = true
	sent := false
	if n.conn != nil {
		n.selfQuitLines(quitMsg)
		sent = n.conn.Writef("QUIT :%s", quitMsg) == nil
		n.raw.SetDeadline(time.Now().Add(2 * time.Second))
	}
	n.mu.Unlock()
	if sent {
		select {
		case <-n.done:
		case <-time.After(2 * time.Second):
		}
	}
	n.cancel()
	<-n.done
	n.cancel = nil
	n.mu.Lock()
	n.active = false
	n.mu.Unlock()
	n.statusEvent()
}

func (n *NetConn) loop(ctx context.Context) {
	defer close(n.done)
	backoff := 5 * time.Second
	for {
		started := time.Now()
		err := n.session(ctx)
		n.mu.Lock()
		quitting := n.quitting
		n.mu.Unlock()
		if quitting && err != nil {
			err = nil // the server closing after our QUIT: a plain "Disconnected"
		}
		n.mu.Lock()
		upgrade := n.stsUpgrade > 0 && !quitting && ctx.Err() == nil
		if upgrade {
			n.conn = nil
		}
		n.mu.Unlock()
		if upgrade {
			continue // at once, with TLS
		}
		n.setDisconnected(err)
		if ctx.Err() != nil || quitting {
			return
		}
		if time.Since(started) > 2*time.Minute {
			backoff = 5 * time.Second
		}
		n.statusL("Reconnecting in {delay}…", "delay", backoff.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 5*time.Minute)
	}
}

func (n *NetConn) status(text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.addMsg(n.buffers["*"], &store.Message{Type: "status", Text: text})
}

func (n *NetConn) setDisconnected(err error) {
	if err != nil { // in the service log too, for admins chasing drops
		log.Printf("user %d, network %q (%s): disconnected: %v", n.cfg.UserID, n.cfg.Name, n.cfg.Host, err)
	}
	n.mu.Lock()
	if n.connected {
		go n.pluginStatus(false, netJSON(n))
	}
	n.connected = false
	n.failed = err != nil
	n.conn = nil
	n.setLive(false)
	for _, b := range n.buffers {
		if b.Kind == "channel" {
			clear(b.Users)
			b.In = false
		}
	}
	n.mu.Unlock()
	if err != nil {
		m := disconnectMsg(err)
		n.mu.Lock()
		n.addMsg(n.buffers["*"], m)
		n.mu.Unlock()
	} else {
		n.statusL("Disconnected")
	}
	f := err != nil
	n.u.broadcast(Event{Type: "network_status", NetworkID: n.cfg.ID, Connected: new(bool), Failed: &f, Nick: n.nick})
}

func (n *NetConn) session(ctx context.Context) error {
	n.mu.Lock()
	cfg := *n.cfg
	enforced := n.stsSession(&cfg)
	n.mu.Unlock()
	dial, from, err := n.u.m.dialer(n.u.user(), cfg)
	if err != nil {
		return err
	}
	if from != "" {
		n.statusL("Connecting to {host} from {from}…", "host", cfg.Host, "from", from)
	} else {
		n.statusL("Connecting to {host}…", "host", cfg.Host)
	}
	var cert *tls.Certificate
	if cfg.ClientCert != "" {
		if cert, err = parseClientCert(cfg.ClientCert); err != nil {
			n.statusL("Client certificate ignored: {error}", "error", err.Error())
			cert = nil
		} else if !cfg.TLS && !strings.HasPrefix(cfg.Host, "wss://") {
			n.statusL("Client certificate ignored: the connection isn't TLS")
			cert = nil
		}
	}
	var asked atomic.Bool
	n.mu.Lock()
	if !n.lastIPRead {
		n.lastIP, n.lastIPRead = n.u.m.store.LastIP(ctx, cfg.ID), true
	}
	pref := n.lastIP
	n.mu.Unlock()
	local := ""
	track := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err == nil {
			local, _, _ = net.SplitHostPort(c.LocalAddr().String())
		}
		return c, err
	}
	raw, addr, err := dialTransport(ctx, cfg.Host, cfg.Port, cfg.TLS, track, cert, cfg.TLSInsecure, &asked, n.tries, pref)
	n.tries++
	if err != nil {
		n.forgetIP(pref)
		n.mu.Lock()
		policy := cfg.STSUntil > time.Now().UnixMilli()
		var badCert *tls.CertificateVerificationError
		hint := enforced && (policy || errors.As(err, &badCert)) && !n.stsHinted && ctx.Err() == nil
		n.stsHinted = n.stsHinted || hint
		n.mu.Unlock()
		if hint && !policy {
			n.statusL("This network asks for TLS (STS), but its certificate isn't valid. To connect anyway, turn on TLS and \"Skip server certificate verification\" in the network's settings, with port {port}.", "port", strconv.Itoa(cfg.Port))
		} else if hint {
			n.statusL("This network asked to be reached only over TLS (STS) until {date}, so LoungeChat won't connect without it. If its TLS no longer works, clear the STS policy in the network's settings.", "date", time.UnixMilli(cfg.STSUntil).Format("2006-01-02"))
		}
		return err
	}
	defer raw.Close()
	defer n.stsExtend()
	n.mu.Lock()
	n.connIP, n.localIP, n.welcomed = addrIP(addr), local, false
	n.mu.Unlock()
	defer func() { // no welcome from the saved address: rotate from now on
		n.mu.Lock()
		failed := !n.welcomed && n.connIP != "" && n.connIP == n.lastIP
		n.mu.Unlock()
		if failed {
			n.forgetIP(n.connIP)
		}
	}()
	n.statusL("Connected to {address}", "address", addr)
	if cert != nil && !asked.Load() {
		n.statusL("The server didn't ask for a client certificate, so CertFP and SASL EXTERNAL won't work on this port (on UnrealIRCd: no-client-certificate in its listen block). Try the server's normal TLS port.")
	}
	n.rawIn = n.rawIn[:0]
	c := irc.NewConn(rawTap{encodeTap{writeDeadline{raw}, n}, n})
	n.mu.Lock()
	n.raw, n.conn = raw, c
	n.caps = map[string]bool{}
	n.nick = n.cfg.Nick
	n.batches = map[string]*batchInfo{}
	n.multiOut, n.labels, n.splitOut, n.monitoring, n.monLimit = nil, nil, nil, nil, 0
	n.gapAsked = map[*bufState]bool{}
	n.remoteDone = map[*bufState]bool{}
	n.olderPending = map[string]bool{}
	n.hasCert, n.saslMech, n.saslNext, n.saslOK, n.nsAlias, n.monitor, n.keepOff, n.wantNick = cert != nil, "", nil, false, "", false, false, ""
	n.preAwaySent = false
	n.pmReplied = map[string]bool{}
	n.whoisTo = map[string]whoisReq{}
	n.bansTo = nil
	n.modesTo = nil
	n.modeTo = nil
	n.hosts = map[string]string{}
	clear(n.namesTo) // answers that won't come any more
	clear(n.namesList)
	n.rnWho = nil
	n.routes = nil
	n.mu.Unlock()

	if w := n.u.m.cfg.Now().WebIRCFor(serverHost(cfg.Host)); w != nil && cfg.ClientIP != "" {
		host := cfg.ClientHost
		if host == "" {
			host = cfg.ClientIP
		}
		c.Writef("WEBIRC %s %s %s %s", w.Password, w.Gateway, ircParam(host), ircParam(cfg.ClientIP))
	}
	if n.cfg.ServerPass != "" {
		c.Writef("PASS :%s", n.cfg.ServerPass)
	}
	c.Write("CAP LS 302")
	c.Writef("NICK %s", n.cfg.Nick)
	user := n.cfg.Username
	if n.u.m.cfg.Now().Identd.Ident == "id" {
		user = IdentFor(n.u.m.cfg.Now(), n.u.User.ID, "")
	}
	c.Writef("USER %s 0 * :%s", user, n.cfg.Realname)

	sessCtx, endSess := context.WithCancel(ctx)
	defer endSess()
	outq := make(chan string, 2000)
	n.mu.Lock()
	n.outq = outq
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.outq = nil
		n.mu.Unlock()
	}()
	go n.sendLoop(sessCtx, c, outq)
	go func() { // a server that never welcomes us: give up and try the next address
		select {
		case <-sessCtx.Done():
		case <-time.After(120 * time.Second):
			n.mu.Lock()
			stuck := !n.connected
			n.mu.Unlock()
			if stuck {
				n.statusL("No welcome from the server after 2 minutes; trying another address")
				raw.Close()
			}
		}
	}()
	go func() { // closing the socket unblocks ReadMessage on cancel
		<-sessCtx.Done()
		raw.Close()
	}()
	// Quiet networks (OFTC pings only every few minutes) mustn't look dead:
	// after [upstream] ping_interval of silence we PING the server
	// ourselves, and only give up when that gets no answer in as long again.
	// Done with a timer, not read deadlines: a deadline on a WebSocket
	// connection closes it for good.
	var lastRead atomic.Int64
	lastRead.Store(time.Now().UnixNano())
	var timedOut atomic.Bool
	go func() {
		pinged := false
		for {
			iv := n.u.m.cfg.Now().Upstream.PingInterval.Duration
			if iv < 15*time.Second {
				iv = 90 * time.Second
			}
			wait := time.Until(time.Unix(0, lastRead.Load()).Add(iv))
			if wait > 0 {
				pinged = false
				select {
				case <-sessCtx.Done():
					return
				case <-time.After(wait):
				}
				continue
			}
			if pinged {
				timedOut.Store(true)
				raw.Close()
				return
			}
			pinged = true
			sent := time.Now()
			c.Writef("PING :lc%d", sent.Unix())
			select { // as long again for the answer
			case <-sessCtx.Done():
				return
			case <-time.After(iv):
			}
			if lastRead.Load() > sent.UnixNano() {
				pinged = false // answered: start a fresh quiet period
			}
		}
	}()
	for {
		m, err := c.ReadMessage()
		if err != nil {
			if timedOut.Load() {
				return fmt.Errorf("ping timeout")
			}
			return err
		}
		lastRead.Store(time.Now().UnixNano())
		decodeMsg(m, n.charmap())
		n.handle(m)
	}
}

// send queues a user-originated line; safe to call from any goroutine.
// Protocol replies (PONG, CAP, ...) bypass the queue via n.conn directly.
func (n *NetConn) send(line string) error {
	// one call = one IRC line, whoever built it
	line = strings.NewReplacer("\r", "", "\n", " ", "\x00", "").Replace(line)
	return n.queue(line)
}

// Pacing: a short burst, then about one line per second, which keeps us
// under typical ircd fakelag / excess-flood limits (UnrealIRCd adds ~1 s of
// lag per short line and stops reading a client ~10 s ahead).
const (
	sendBurst    = 6
	sendInterval = 1100 * time.Millisecond
)

func (n *NetConn) sendLoop(ctx context.Context, c *irc.Conn, q chan string) {
	every := sendInterval
	if n.u.m.sendEvery > 0 {
		every = n.u.m.sendEvery
	}
	lim := rate.NewLimiter(rate.Every(every), sendBurst)
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-q:
			lines := strings.Split(line, "\n") // several: a multiline message
			if err := lim.WaitN(ctx, min(len(lines), sendBurst)); err != nil {
				return
			}
			n.mu.Lock()
			var err error
			for _, l := range lines {
				if err = c.Write(l); err != nil {
					break
				}
			}
			n.mu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

// joinLines packs channels into "JOIN #a,#b,#c k1,k2" parameters of at most
// ~400 bytes, keyed channels first (keys pair up by position).
func joinLines(chans, keys []string) []string {
	type ck struct{ c, k string }
	var keyed, plain []ck
	for i, c := range chans {
		if keys[i] != "" {
			keyed = append(keyed, ck{c, keys[i]})
		} else {
			plain = append(plain, ck{c, ""})
		}
	}
	var out []string
	var cs, ks []string
	size := 0
	flush := func() {
		if len(cs) > 0 {
			out = append(out, strings.TrimSpace(strings.Join(cs, ",")+" "+strings.Join(ks, ",")))
		}
		cs, ks, size = nil, nil, 0
	}
	for _, x := range append(keyed, plain...) {
		if size+len(x.c)+len(x.k)+2 > 400 {
			flush()
		}
		cs = append(cs, x.c)
		if x.k != "" {
			ks = append(ks, x.k)
		}
		size += len(x.c) + len(x.k) + 2
	}
	flush()
	return out
}

func msgTime(m *irc.Message) int64 {
	if t, ok := m.Tags["time"]; ok {
		if ts, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return ts.UnixMilli()
		}
	}
	return time.Now().UnixMilli()
}

// addMsg stores and broadcasts a message. Caller holds n.mu.
func (n *NetConn) addMsg(b *bufState, m *store.Message) {
	m.BufferID = b.ID
	if n.curIgn != "" && fold(m.Nick) == fold(n.curFrom) {
		m.Ignored, m.Highlight = n.curIgn, false
	}
	if m.Time == 0 {
		m.Time = time.Now().UnixMilli()
	}
	if err := n.u.m.store.AddMessage(context.Background(), m); err != nil {
		log.Printf("store message: %v", err)
	}
	n.textLogLine(b, m)
	n.u.broadcast(Event{Type: "msg", NetworkID: n.cfg.ID, BufferID: b.ID, Msg: m})
	n.pluginLine(b, m)
	n.maybePush(b, m)
}

func (n *NetConn) sendUsers(b *bufState) {
	n.u.broadcast(Event{Type: "users", NetworkID: n.cfg.ID, BufferID: b.ID, Users: n.usersList(b)})
}

func (n *NetConn) usersList(b *bufState) []chanUser {
	out := make([]chanUser, 0, len(b.Users))
	for k, u := range b.Users {
		out = append(out, chanUser{Nick: u.Nick, Prefix: u.Prefix, Host: n.hosts[k], Away: n.away[k]})
	}
	return out
}

func (n *NetConn) splitPrefix(s string) (prefix, nick string) {
	i := 0
	for i < len(s) && strings.IndexByte(n.prefixSym, s[i]) >= 0 {
		i++
	}
	return s[:i], s[i:]
}

// isHighlight reports whether a channel message from nick mentions the user.
// Caller holds n.mu.
func (n *NetConn) isHighlight(nick, text string) bool {
	r := n.u.highlightRules()
	if len(r.nicks) > 0 {
		uh := n.hosts[fold(nick)]
		if uh == "" {
			uh = "*@*"
		}
		for _, m := range r.nicks {
			if maskMatch(m, nick+"!"+uh) {
				return false
			}
		}
	}
	plain := stripFormatting(text)
	hit := wordsRegexp(n.nick).MatchString(plain) || (r.extra != nil && r.extra.MatchString(plain))
	return hit && (r.except == nil || !r.except.MatchString(plain))
}

var formatting = regexp.MustCompile(`\x03(?:\d{1,2}(?:,\d{1,2})?)?|\x04(?:[0-9a-fA-F]{6}(?:,[0-9a-fA-F]{6})?)?|[\x02\x0f\x11\x16\x1d\x1e\x1f]`)

func stripFormatting(s string) string { return formatting.ReplaceAllString(s, "") }

func (n *NetConn) handle(m *irc.Message) {
	n.mu.Lock()
	defer n.mu.Unlock()
	defer func() {
		// a malformed line from a hostile server must never take the
		// whole process (every user) down
		if r := recover(); r != nil {
			log.Printf("network %d: dropped bad line %q: %v", n.cfg.ID, m.String(), r)
		}
	}()
	if whole, done := n.multiline(m); whole != nil {
		m = whole // all of its lines, as one message
		defer func() { n.multiNow = nil }()
	} else if done {
		return
	}
	from := ""
	if m.Prefix != nil {
		from = m.Prefix.Name
	}
	self := fold(from) == fold(n.nick)
	t := msgTime(m)
	srv := n.buffers["*"]
	if self && n.multiNow != nil {
		n.multiEchoed(m.Param(0))
	}
	if len(m.Command) == 3 && m.Command[0] == '4' && len(n.multiOut) > 0 { // refused, and said so
		n.multiRefused(m)
	}
	ask := n.asked(m)
	if ask != nil && ask.quiet && (m.Command[0] == '4' || m.Command == "FAIL") {
		return
	}
	if tab := n.replyTab(m, ask); tab != nil {
		srv = tab // a reply to something typed there
	}
	if time.Since(n.swept) > time.Hour {
		n.sweep()
	}
	n.noteHost(m.Prefix)
	if n.requestLine(m, self) {
		return
	}
	if _, ok := m.Tags["draft/oper"]; ok && from != "" { // IRCv3 oper-tag
		n.setOper(from, true)
	} else if _, ok := m.Tags["oper"]; ok && from != "" {
		n.setOper(from, true)
	}
	n.curIgn, n.curFrom = "", from
	if !self && m.Prefix != nil && m.Prefix.User != "" {
		// an ignore hides what someone says, not where they are: joins,
		// parts, quits, nick changes, kicks, modes and topics stay visible
		switch m.Command {
		case "PRIVMSG", "NOTICE", "TAGMSG":
			n.curIgn = n.ignoredBy(from, m.Prefix.User+"@"+m.Prefix.Host, m.Param(0))
		case "INVITE":
			n.curIgn = n.ignoredBy(from, m.Prefix.User+"@"+m.Prefix.Host, m.Param(1))
		}
	}
	defer func() { n.curIgn, n.curFrom = "", "" }()
	if d := n.routeReply(m); d != nil { // a reply to one client's query: only for it
		if l := d.adapt(m); l != "" {
			d.sendRaw(l)
		}
		return
	}
	n.dropDown = n.curIgn != ""
	defer n.forwardDown(m)
	if !self && n.curIgn == "" && n.filterIn(m, m.Param(0)) {
		n.dropDown = true
		return
	}
	defer n.pluginRaw(m)
	if n.banLine(m) {
		n.dropDown = true // asked here, not by an attached client
		return
	}

	if ref := m.Tags["batch"]; ref != "" {
		if bi := n.batches[ref]; bi != nil && bi.typ == "chathistory" {
			n.handleHistoryLine(m, bi)
			return
		}
	}

	if acct := m.Tags["account"]; acct != "" && m.Prefix != nil && m.Prefix.User != "" { // account-tag
		n.notePerson(from, "", acct, true)
	}

	// replies to LoungeChat's own WHO on join (bot flags): not shown, not forwarded
	if m.Command == "354" && m.Param(1) == whoToken {
		// <me> <token> <user> <host> <nick> <flags> <account> :<realname>
		nick := m.Param(4)
		if strings.Contains(m.Param(5), "B") {
			n.markBot(nick)
		}
		n.setOper(nick, strings.Contains(m.Param(5), "*"))
		n.setAway(nick, strings.HasPrefix(m.Param(5), "G"), false)
		n.noteHost(&irc.Prefix{Name: nick, User: m.Param(2), Host: m.Param(3)})
		if n.rnWho == nil {
			n.rnWho = map[string]string{}
		}
		n.notePerson(nick, m.Trailing(), m.Param(6), true)
		n.dropDown = true
		return
	}
	if m.Command == "315" && n.whoQ[fold(m.Param(1))] {
		delete(n.whoQ, fold(m.Param(1)))
		n.dropDown = true
		if len(n.rnWho) > 0 { // one event for the whole channel, not one per member
			n.u.broadcast(Event{Type: "realnames", NetworkID: n.cfg.ID, Realnames: n.rnWho})
		}
		n.rnWho = nil
		if b := n.buffers[fold(m.Param(1))]; b != nil {
			n.sendUsers(b) // now with everyone's user@host
		}
		return
	}

	switch m.Command {
	case "AWAY": // away-notify
		n.setAway(from, m.Param(0) != "", true)
	case "305", "306": // RPL_UNAWAY / RPL_NOWAWAY: our own away state (no away-notify for ourselves)
		n.setAway(n.nick, m.Command == "306", true)
		typ := "back" // own types: the client condenses or hides them like joins
		if m.Command == "306" {
			typ = "away"
		}
		to := srv
		if b := n.byID[n.awayAsked.buf]; b != nil && time.Since(n.awayAsked.at) < 30*time.Second {
			to, typ = b, "status" // asked for: in view, not condensed
		}
		n.awayAsked = labelReq{}
		n.addMsg(to, &store.Message{Time: t, Type: typ, Text: m.Trailing()})
	case "ACCOUNT": // account-notify: "alice is now logged in as alice" / "alice logged out"
		n.notePerson(from, "", m.Param(0), true)
		acct := m.Param(0)
		if acct == "*" || acct == "0" {
			acct = ""
		}
		n.personLine(from, self, &store.Message{Time: t, Type: "account", Nick: from, Text: acct})
	case "CHGHOST": // "alice (~a@old) changed host to ~a@new"; the source still has the old host
		if m.Prefix != nil && m.Param(1) != "" {
			old, uh := m.Prefix.User+"@"+m.Prefix.Host, m.Param(0)+"@"+m.Param(1)
			n.hosts[strings.Clone(fold(from))] = uh
			n.personLine(from, self, &store.Message{Time: t, Type: "chghost", Nick: from, Text: old + " " + uh})
		}
	case "SETNAME":
		n.notePerson(from, m.Param(0), "", false)
	case "INVITE":
		// ours: server buffer, not a highlight (bots spam them), only coloured by the page (standsOut in main.jsx); someone else's (invite-notify): that channel
		who, ch := m.Param(0), m.Param(1)
		if fold(who) == fold(n.nick) {
			im := msgL("status", "{nick} invited you to {channel}", "nick", from, "channel", ch)
			im.Time, im.Nick = t, from
			n.addMsg(srv, im)
		} else if b := n.buffers[fold(ch)]; b != nil {
			im := msgL("status", "{nick} invited {target} to {channel}", "nick", from, "target", who, "channel", ch)
			im.Time, im.Nick = t, from
			n.addMsg(b, im)
		}
	case "BATCH":
		n.handleBatch(m, ask)
	case "ACK": // labeled-response: done, nothing to say
		n.dropDown = true
	case "CHATHISTORY":
		if m.Param(0) == "TARGETS" {
			n.handleTargets(m)
		}
	case "REGISTER", "VERIFY":
		if !n.regAnswer(m) {
			n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Trailing()})
		}
	case "FAIL":
		if n.regAnswer(m) {
			return
		}
		if m.Param(0) == "CHATHISTORY" {
			if len(m.Params) > 2 {
				delete(n.olderPending, fold(m.Params[2]))
			}
			return // e.g. not allowed for this target; not worth a status line
		}
		b := srv
		if m.Param(0) == "BATCH" && strings.HasPrefix(m.Param(1), "MULTILINE_") {
			if to := n.multiFailed(m); to != nil {
				b = to
			}
		}
		n.addMsg(b, &store.Message{Time: t, Type: "error", Text: strings.Join(m.Params, " ")})
	case "PING":
		n.conn.Writef("PONG :%s", m.Trailing())
	case "PONG": // answers to our keepalive PING; nothing to show
		n.multiLost(m.Trailing())
		if !strings.HasPrefix(m.Trailing(), "lc") { // n.mu is held: no statusL here
			n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: strings.Join(m.Params, " ")})
		}
	case "CAP":
		n.handleCap(m)
	case "AUTHENTICATE":
		n.saslStep(m.Param(0))
	case "900":
		n.saslOK = true
		n.regSync()
		n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Trailing()})
	case "901": // logged out
		n.saslOK = false
		n.regSync()
		n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Trailing()})
	case "903", "904", "905", "906", "907":
		n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Trailing()})
		if m.Command == "903" {
			n.saslOK = true
		}
		if (m.Command == "904" || m.Command == "905" || m.Command == "906" && n.saslAbort) && n.startSASL() {
			return // certificate not accepted, or no SCRAM for this account
		}
		if !n.connected {
			n.capEnd()
		}
	case "001":
		n.nick = m.Param(0)
		n.connected = true
		if n.u.isRequestBot() {
			n.memosAfter(memoOnConnect)
		}
		n.welcomed, n.stsHinted = true, false
		if n.tlsNow != n.cfg.TLS || n.tlsShown != n.tlsNow {
			n.tlsShown = n.tlsNow
			go n.u.networkUpdated(n) // the padlock
		}
		n.setLive(true)
		if n.connIP != "" && n.connIP != n.lastIP {
			n.lastIP = n.connIP
			id, ip := n.cfg.ID, n.connIP
			go n.u.m.store.SetLastIP(context.Background(), id, ip)
		}
		n.isupport = nil
		n.regSync()
		n.setUTF8Only(false) // unless the new list has it
		away := n.preAwaySent
		if m.Prefix != nil {
			n.servName = m.Prefix.Name
		}
		n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Trailing()})
		// a new connection isn't away; with nobody attached, auto-away after
		// the grace period (after a restart the browsers are still reconnecting)
		go func(u *UserState) {
			if away {
				u.awayFromStart(n)
				return
			}
			u.awayForgetNet(n)
			if u.highlightRules().away != "" && !u.hasClients() {
				u.awaySoon()
			}
		}(n.u)
		n.avatars = map[string]string{}
		n.metadataStart()
		conn, nf := true, false
		n.failed = false
		n.u.broadcast(Event{Type: "network_status", NetworkID: n.cfg.ID, Connected: &conn, Failed: &nf, Nick: n.nick})
		go n.pluginStatus(true, netJSON(n))
		for _, b := range n.buffers {
			if b.Kind == "query" {
				n.requestGap(b)
			}
		}
		n.requestTargets()
		if n.cfg.ServicesPass != "" && !n.saslOK {
			n.identify()
		}
		if n.cfg.Perform != "" {
			go n.runPerform(n.cfg.Perform)
		}
		var chans, keys []string
		for _, b := range n.buffers {
			if b.Kind == "channel" && b.Joined {
				chans = append(chans, ircWord(b.Name))
				keys = append(keys, ircWord(b.ChanKey))
			}
		}
		joins := joinLines(chans, keys) // a few lines, not one per channel (excess flood)
		if d := n.cfg.JoinDelay; d > 0 && len(joins) > 0 {
			jm := msgL("status", "Joining channels in {seconds} s", "seconds", strconv.Itoa(int(d)))
			jm.Time = t
			n.addMsg(srv, jm)
			go func() {
				time.Sleep(time.Duration(d) * time.Second)
				for _, j := range joins {
					n.send("JOIN " + j)
				}
			}()
		} else {
			for _, j := range joins {
				n.conn.Writef("JOIN %s", j)
			}
		}
	case "005":
		if len(m.Params) < 3 {
			break
		}
		n.noteISupport(m.Params[1 : len(m.Params)-1])
		for d := range n.downs {
			d.sendISupport(n.servName, downTokens(m.Params[1:len(m.Params)-1]))
		}
		for _, tok := range m.Params[1 : len(m.Params)-1] {
			k, v, _ := strings.Cut(tok, "=")
			switch k {
			case "PREFIX":
				if i := strings.IndexByte(v, ')'); strings.HasPrefix(v, "(") && i > 0 {
					n.prefixes, n.prefixSym = v[1:i], v[i+1:]
				}
			case "CHANTYPES":
				n.chanTypes = v
			case "BOT":
				if v != "" {
					n.botMode = v[0]
				}
			case "CHATHISTORY":
				n.chLimit = parseChathistoryISupport(v)
			case "MONITOR":
				n.monitor = true
				n.monLimit, _ = strconv.Atoi(v)
			case "WHOX":
				n.whox = true
			case "CLIENTTAGDENY":
				n.tagDeny = v
			case "draft/ICON", "ICON":
				n.setIcon(isupportValue(v))
			}
		}
		n.syncMonitor()
		n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: strings.Join(m.Params[1:], " ")})
		noReply, noReact := n.tagBlocks()
		n.u.broadcast(Event{Type: "network_prefix", NetworkID: n.cfg.ID, Topic: n.prefixes + " " + n.prefixSym + " " + n.chanTypes, NoReply: noReply, NoReact: noReact})
	case "432", "437": // erroneous / held (Q-line, services hold) / temporarily unavailable
		if !n.connected {
			n.nick = n.nick + "_"
			if len(n.nick) > 30 || strings.Count(n.nick, "_") > 3 {
				n.nick = fmt.Sprintf("lounge%d", time.Now().UnixNano()%100000)
			}
			n.conn.Writef("NICK %s", n.nick)
		}
		n.addMsg(srv, &store.Message{Time: t, Type: "error", Text: strings.Join(m.Params[1:], " ")})
	case "433":
		if !n.connected {
			n.nick = n.nick + "_"
			if len(n.nick) > 30 || strings.Count(n.nick, "_") > 3 {
				n.nick = fmt.Sprintf("lounge%d", time.Now().UnixNano()%100000)
			}
			n.conn.Writef("NICK %s", n.nick)
		} else if fold(m.Param(1)) == fold(n.cfg.Nick) && fold(n.nick) != fold(n.cfg.Nick) {
			return // a keepnick attempt lost the race: stay quiet
		}
		n.addMsg(srv, &store.Message{Time: t, Type: "error", Text: m.Param(1) + ": " + m.Trailing()})
	case "730", "731":
		n.dropDown = true // attached clients have lists of their own
		if !n.monitorLine(m) {
			n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: strings.Join(m.Params[1:], " ")})
		}
	case "421":
		if fold(m.Param(1)) == "ns" && n.nsAlias == "NS" && n.cfg.ServicesPass != "" {
			n.nsAlias = "NICKSERV"
			n.conn.Writef("NICKSERV IDENTIFY %s", n.cfg.ServicesPass)
			return
		}
		if fold(m.Param(1)) == "nickserv" && n.nsAlias == "NICKSERV" {
			n.nsAlias = "none"
			em := msgL("error", "This server has no NS or NICKSERV command, so the services password wasn't sent. Use SASL or a client certificate instead.")
			em.Time = t
			n.addMsg(srv, em)
			return
		}
		n.addMsg(srv, &store.Message{Time: t, Type: "error", Text: strings.Join(m.Params[1:], " ")})
	case "METADATA":
		// :x METADATA <target> <key> <visibility> [:<value>]
		n.metadata(m.Param(0), m.Param(1), m.Params[min(3, len(m.Params)-1):], len(m.Params) >= 4)
	case "762", "766", "770", "771", "772", "774":
		// replies to our own METADATA SUB/SET: nothing for the user to see
	case "761": // RPL_KEYVALUE: <me> <target> <key> <visibility> [:<value>]
		if len(m.Params) >= 3 {
			n.metadata(m.Param(1), m.Param(2), m.Params[min(4, len(m.Params)-1):], len(m.Params) >= 5)
		}
	case "NICK":
		newNick := strings.Clone(m.Param(0)) // kept: not the whole line with it
		n.avatarRename(from, newNick)
		if n.opers[fold(from)] && fold(from) != fold(newNick) {
			n.setOper(from, false)
			n.setOper(newNick, true)
		}
		if p := n.people[fold(from)]; p != nil && fold(from) != fold(newNick) {
			delete(n.people, fold(from))
			n.people[fold(newNick)] = p
			if p.Realname != "" { // the old nick is free for someone else now
				n.u.broadcast(Event{Type: "realname", NetworkID: n.cfg.ID, Nick: from})
				n.u.broadcast(Event{Type: "realname", NetworkID: n.cfg.ID, Nick: newNick, Realname: p.Realname})
			}
		}
		if n.away[fold(from)] && fold(from) != fold(newNick) {
			delete(n.away, fold(from))
			n.away[fold(newNick)] = true
		}
		if n.bots[fold(from)] && fold(from) != fold(newNick) {
			delete(n.bots, fold(from))
			n.bots[fold(newNick)] = true
			n.u.broadcast(Event{Type: "bot", NetworkID: n.cfg.ID, Nick: newNick})
		}
		if uh := n.hosts[fold(from)]; uh != "" {
			delete(n.hosts, fold(from))
			n.hosts[fold(newNick)] = uh
		}
		n.keepnick(from, newNick, self)
		if self {
			n.nick = newNick
			n.setLive(true)
			if n.wantNick != "" && fold(newNick) == fold(n.wantNick) {
				n.wantNick = ""
				if n.cfg.Nick != newNick {
					n.cfg.Nick = newNick
					id, uid := n.cfg.ID, n.cfg.UserID
					go func() { // outside n.mu: info() locks it
						if err := n.u.m.store.SetNetworkNick(context.Background(), id, uid, newNick); err == nil {
							info := n.info()
							n.u.broadcast(Event{Type: "network_update", Network: &info})
						}
					}()
				}
			}
			n.u.broadcast(Event{Type: "network_status", NetworkID: n.cfg.ID, Connected: &n.connected, Nick: n.nick})
			if from != newNick { // feedback in the server buffer too
				n.addMsg(srv, &store.Message{Time: t, Type: "nick", Nick: from, Text: newNick, Self: true})
			}
		}
		for _, b := range n.buffers {
			if cu := b.Users[fold(from)]; cu != nil {
				delete(b.Users, fold(from))
				cu.Nick = newNick
				b.Users[fold(newNick)] = cu
				n.addMsg(b, &store.Message{Time: t, Type: "nick", Nick: from, Text: newNick, Self: self})
				n.sendUsers(b)
			}
		}
		if q := n.buffers[fold(from)]; q != nil && q.Kind == "query" && n.buffers[fold(newNick)] == nil {
			delete(n.buffers, fold(from))
			q.Name = newNick
			n.buffers[fold(newNick)] = q
			n.u.m.store.RenameBuffer(context.Background(), q.ID, newNick, fold(newNick))
			n.addMsg(q, &store.Message{Time: t, Type: "nick", Nick: from, Text: newNick})
			n.syncMonitor()
			n.u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: n.bufferInfo(q)})
		} else if self {
			n.syncMonitor() // got our nick back, or lost it
		}
	case "JOIN":
		ch := m.Param(0)
		b := n.getBuffer(ch, "channel")
		if len(m.Params) >= 3 { // extended-join: <channel> <account> :<realname>
			n.notePerson(from, m.Param(2), m.Param(1), true)
		}
		if self {
			clear(b.Users)
			b.In = true
			if !b.Joined {
				b.Joined = true
				n.u.m.store.SetBufferJoined(context.Background(), b.ID, true, b.ChanKey)
			}
			n.u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: n.bufferInfo(b)})
		}
		if from == "" || m.Prefix == nil {
			return
		}
		nick := strings.Clone(from)
		b.Users[fold(nick)] = &member{Nick: nick}
		host := ""
		if m.Prefix.User != "" {
			host = m.Prefix.User + "@" + m.Prefix.Host
		}
		if len(m.Params) >= 3 {
			host = joinText(host, m.Param(1), m.Param(2))
		}
		n.addMsg(b, &store.Message{Time: t, Type: "join", Nick: from, Text: host, Self: self, Target: n.splitBack(m, b, from)})
		if self && n.whox { // who's a bot (WHOX flag B), for the BOT badge
			if n.outq != nil { // n.mu is held: not n.send
				select {
				case n.outq <- "WHO " + ch + " %tuhnfar," + whoToken:
					if n.whoQ == nil { // pending only once it's really queued
						n.whoQ = map[string]bool{}
					}
					n.whoQ[fold(ch)] = true
				default:
				}
			}
		}
		n.usersChanged(m, b)
	case "PART":
		b := n.buffers[fold(m.Param(0))]
		if b == nil {
			return
		}
		delete(b.Users, fold(from))
		n.addMsg(b, &store.Message{Time: t, Type: "part", Nick: from, Text: withHost(m.Prefix, m.Param(1)), Self: self})
		if self {
			clear(b.Users)
			n.partSelf(b)
			n.sweep()
		} else {
			n.left(from)
		}
		n.sendUsers(b)
	case "KICK":
		b := n.buffers[fold(m.Param(0))]
		if b == nil {
			return
		}
		victim := m.Param(1)
		delete(b.Users, fold(victim))
		n.addMsg(b, &store.Message{Time: t, Type: "kick", Nick: from, Text: victim + " " + m.Param(2), Highlight: fold(victim) == fold(n.nick)})
		if fold(victim) == fold(n.nick) {
			clear(b.Users)
			n.partSelf(b)
			n.sweep()
			if n.kicks == nil {
				n.kicks = map[string][]time.Time{}
			}
			var recent []time.Time
			for _, k := range n.kicks[fold(b.Name)] {
				if time.Since(k) < 10*time.Minute {
					recent = append(recent, k)
				}
			}
			n.kicks[fold(b.Name)] = append(recent, time.Now())
			if n.cfg.AutoRejoin && len(recent) >= 3 {
				km := msgL("status", "Kicked 4 times in 10 minutes: not rejoining automatically")
				km.Time = t
				n.addMsg(b, km)
			}
			if n.cfg.AutoRejoin && len(recent) < 3 {
				name, key := b.Name, b.ChanKey
				go func() {
					time.Sleep(3 * time.Second)
					if key != "" {
						n.send("JOIN " + name + " " + key)
					} else {
						n.send("JOIN " + name)
					}
				}()
			}
		} else {
			n.wasKicked(victim)
		}
		n.sendUsers(b)
	case "QUIT":
		n.keepnick(from, "", false)
		uh := n.hosts[fold(from)]
		n.forget(from)
		split := n.splitServers(m)
		for _, b := range n.buffers {
			if b.Users[fold(from)] != nil || (b.Kind == "query" && fold(b.Name) == fold(from)) {
				delete(b.Users, fold(from))
				if split != "" && b.Kind == "channel" {
					n.splitLeft(b, from, split)
				}
				n.addMsg(b, &store.Message{Time: t, Type: "quit", Nick: from, Text: withHost(m.Prefix, m.Trailing()), Target: split})
				n.usersChanged(m, b)
			}
		}
		if uh != "" && n.keeps(fold(from)) { // an open conversation: for its "Ignored" mark
			n.hosts[strings.Clone(fold(from))] = uh
		}
	case "TAGMSG": // IRCv3 client tags: +typing, and reactions
		if emoji, ref, remove := reactTags(m.Tags); emoji != "" && ref != "" && n.curIgn == "" {
			target := strings.TrimLeft(m.Param(0), n.prefixSym)
			if !n.isChannel(target) && !self {
				target = from
			}
			if b := n.buffers[fold(target)]; b != nil {
				n.react(b, ref, from, emoji, remove)
			}
			return
		}
		state := m.Tags["+typing"]
		if state == "" {
			state = m.Tags["+draft/typing"]
		}
		if state == "" || self || n.curIgn != "" {
			return
		}
		target := strings.TrimLeft(m.Param(0), n.prefixSym)
		if !n.isChannel(target) {
			target = from
		}
		if b := n.buffers[fold(target)]; b != nil {
			n.u.broadcast(Event{Type: "typing", NetworkID: n.cfg.ID, BufferID: b.ID, Nick: from, Topic: state})
		}
	case "PRIVMSG", "NOTICE":
		target, text := m.Param(0), m.Trailing()
		typ := "message"
		if m.Command == "NOTICE" {
			typ = "notice"
		}
		if strings.HasPrefix(text, "\x01") && n.curIgn != "" && !strings.HasPrefix(text, "\x01ACTION") {
			return // CTCPs from ignored senders: no reply, nothing stored
		}
		if strings.HasPrefix(text, "\x01") {
			ctcp := strings.Trim(text, "\x01")
			cmd, arg, _ := strings.Cut(ctcp, " ")
			switch {
			case cmd == "ACTION":
				typ, text = "action", arg
			case self && fold(target) != fold(n.nick):
				return // the echo of our own request or answer
			case m.Command == "PRIVMSG" && (cmd == "VERSION" || cmd == "PING"):
				// answer private CTCPs only, at most one every 2 s, so a
				// channel full of pingers can't flood us off the network
				if n.isChannel(strings.TrimLeft(target, n.prefixSym)) || time.Since(n.lastCTCP) < 2*time.Second || from == "" || strings.ContainsAny(from, " :") {
					return
				}
				n.lastCTCP = time.Now()
				if cmd == "VERSION" {
					n.conn.Writef("NOTICE %s :\x01VERSION LoungeChat %s\x01", from, Version)
				} else {
					if len(arg) > 64 {
						arg = arg[:64]
					}
					n.conn.Writef("NOTICE %s :\x01PING %s\x01", from, ircSafe(arg))
				}
				return
			default:
				n.addMsg(srv, &store.Message{Time: t, Type: "ctcp", Nick: from, Text: ctcp})
				return
			}
		}
		var b *bufState
		switch {
		case n.isChannel(strings.TrimLeft(target, n.prefixSym)):
			b = n.getBuffer(strings.TrimLeft(target, n.prefixSym), "channel")
		case n.contextChan(m, self) != nil:
			b = n.contextChan(m, self)
		case from == "" || strings.Contains(from, ".") || target == "*" || (typ == "notice" && n.buffers[fold(from)] == nil && !self):
			b = srv // server notices and notices from services go to the server buffer
		case self && typ == "notice" && n.pmReplied[fold(target)] && n.buffers[fold(target)] == nil:
			return // echo of the PM blocker's auto-reply: don't open a conversation (it would allow them)
		case self:
			b = n.getBuffer(target, "query")
		case n.curIgn != "" && n.buffers[fold(from)] == nil:
			b = srv // ignored private messages: kept (hidden) in the server buffer; no conversation, no auto-reply
		case typ != "notice" && !n.pmAllowed(from):
			n.blockPM(from, typ, text, t)
			return
		default:
			b = n.getBuffer(from, "query")
		}
		tgt := "" // WeeChat-style -nick:target- when the target isn't the buffer
		if b.Kind == "channel" && !strings.EqualFold(target, b.Name) {
			tgt = target // @#channel: STATUSMSG, only some of the channel sees it
		}
		if _, ok := m.Tags["bot"]; ok && !self {
			n.markBot(from)
		} else if _, ok := m.Tags["draft/bot"]; ok && !self {
			n.markBot(from)
		}
		n.addMsg(b, &store.Message{Time: t, Type: typ, Nick: from, Text: text, Self: self, MsgID: m.Tags["msgid"], Target: tgt, ReplyTo: replyTag(m.Tags),
			Highlight: !self && !b.Muted && (b.Kind == "query" || typ != "notice" && tgt != "" && fold(tgt) == fold(n.nick) || n.isHighlight(from, text))})
	case "TOPIC":
		if b := n.buffers[fold(m.Param(0))]; b != nil {
			b.Topic = m.Trailing()
			n.addMsg(b, &store.Message{Time: t, Type: "topic", Nick: from, Text: b.Topic})
			n.u.broadcast(Event{Type: "topic", NetworkID: n.cfg.ID, BufferID: b.ID, Topic: b.Topic})
			n.setTopicSeen(b) // already shown as a topic change
		}
	case "332":
		if to := n.topicTo[fold(m.Param(1))]; to != nil && to != n.buffers[fold(m.Param(1))] { // asked from another tab
			tm := msgL("status", "Topic of {channel}: {topic}", "channel", m.Param(1), "topic", m.Trailing())
			tm.Time = t
			n.addMsg(to, tm)
		}
		if b := n.buffers[fold(m.Param(1))]; b != nil {
			b.Topic = m.Trailing()
			n.u.broadcast(Event{Type: "topic", NetworkID: n.cfg.ID, BufferID: b.ID, Topic: b.Topic})
			k := fold(b.Name)
			// Shown on the first join, on /topic, and when it changed while
			// we were away; not again on every rejoin after a reconnect.
			if n.topicTo[k] != nil && n.topicTo[k] != b {
				delete(n.topicQ, k) // already shown where it was asked
			} else if n.topicQ[k] || n.topicSeen[k] != b.Topic {
				tm := msgL("status", "Topic: {topic}", "topic", b.Topic)
				tm.Time = t
				n.addMsg(b, tm)
				n.topicQ[k] = true // for the 333
			} else {
				delete(n.topicQ, k)
			}
			n.setTopicSeen(b)
		}
	case "333": // RPL_TOPICWHOTIME <me> <channel> <setter> <time>
		if to := n.topicTo[fold(m.Param(1))]; to != nil && to != n.buffers[fold(m.Param(1))] {
			delete(n.topicTo, fold(m.Param(1)))
			who, _, _ := strings.Cut(m.Param(2), "!")
			tm := msgL("status", "Topic set by {nick}", "nick", who)
			if sec, err := strconv.ParseInt(m.Param(3), 10, 64); err == nil && sec > 0 {
				tm = msgL("status", "Topic set by {nick} on {date}", "nick", who, "date", time.Unix(sec, 0).Format("2006-01-02 15:04:05"))
			}
			tm.Time = t
			n.addMsg(to, tm)
		} else if b := n.buffers[fold(m.Param(1))]; b != nil {
			who, _, _ := strings.Cut(m.Param(2), "!")
			tm := msgL("status", "Topic set by {nick}", "nick", who)
			if sec, err := strconv.ParseInt(m.Param(3), 10, 64); err == nil && sec > 0 {
				tm = msgL("status", "Topic set by {nick} on {date}", "nick", who, "date", time.Unix(sec, 0).Format("2006-01-02 15:04:05"))
			}
			tm.Time = t
			if k := fold(b.Name); n.topicQ[k] {
				delete(n.topicQ, k)
				delete(n.topicTo, k)
				n.addMsg(b, tm)
			}
		}
	case "331": // RPL_NOTOPIC
		to := n.topicTo[fold(m.Param(1))]
		delete(n.topicTo, fold(m.Param(1)))
		delete(n.topicQ, fold(m.Param(1)))
		if b := n.buffers[fold(m.Param(1))]; b != nil && (to == nil || to == b) {
			tm := msgL("status", "No topic is set")
			tm.Time = t
			n.addMsg(b, tm)
		} else {
			tm := msgL("status", "{channel} has no topic", "channel", m.Param(1))
			tm.Time = t
			if to == nil {
				to = srv
			}
			n.addMsg(to, tm)
		}
	case "221": // RPL_UMODEIS <me> <modes>
		um := msgL("status", "Your user modes: {modes}", "modes", strings.Join(m.Params[min(1, len(m.Params)):], " "))
		um.Time = t
		n.addMsg(srv, um)
	case "008": // RPL_SNOMASK <me> <mask> :Server notice mask
		sm := msgL("status", "Server notice mask: {mask}", "mask", m.Param(1))
		sm.Time = t
		n.addMsg(srv, sm)
	case "324": // RPL_CHANNELMODEIS
		if n.modesLine(m) {
			return
		}
		to := n.modeTab(m.Param(1))
		if to == nil {
			to = srv
		}
		n.addMsg(to, &store.Message{Time: t, Type: "status", Text: strings.Join(dropEchoedCounts(m.Params[min(1, len(m.Params)):]), " ")})
	case "329": // RPL_CREATIONTIME: channel creation time, not worth a line
	case "328": // RPL_CHANNEL_URL <me> <channel> :<url> (DALnet, Libera, … on join)
		if b := n.buffers[fold(m.Param(1))]; b != nil {
			um := msgL("status", "Channel URL: {url}", "url", m.Trailing())
			um.Time = t
			n.addMsg(b, um)
		} else {
			n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Param(1) + " " + m.Trailing()})
		}
	case "353":
		if k := fold(m.Param(2)); n.namesTo[k] != nil {
			if b := n.buffers[k]; b != nil && b.Joined && n.namesList[k] == nil { // /names: rebuild the list from scratch
				b.Users = map[string]*member{}
			}
			n.namesList[k] = append(n.namesList[k], strings.Fields(m.Trailing())...)
		}
		if b := n.buffers[fold(m.Param(2))]; b != nil {
			for _, entry := range strings.Fields(m.Trailing()) {
				p, nickHost := n.splitPrefix(entry)
				nick, uh, _ := strings.Cut(nickHost, "!")
				nick, p = strings.Clone(nick), strings.Clone(p) // kept: not the whole line with them
				if strings.Contains(uh, "@") {
					n.hosts[fold(nick)] = strings.Clone(uh)
					n.cloudSeen(nick, uh[:strings.IndexByte(uh, '@')])
				}
				b.Users[fold(nick)] = &member{Nick: nick, Prefix: p}
			}
		}
	case "366":
		if k := fold(m.Param(1)); n.namesTo[k] != nil {
			list := n.namesList[k]
			for i, e := range list { // drop the user@host of userhost-in-names
				list[i], _, _ = strings.Cut(e, "!")
			}
			nm := msgL("status", "Users on {channel} ({count}): {nicks}", "channel", m.Param(1), "count", strconv.Itoa(len(list)), "nicks", strings.Join(list, " "))
			if len(list) == 0 { // +i users are hidden from outsiders
				nm = msgL("status", "No visible users on {channel} (invisible users are only listed to people in the channel)", "channel", m.Param(1))
			}
			nm.Time = t
			n.addMsg(n.namesTo[k], nm)
			n.addMsg(n.namesTo[k], &store.Message{Time: t, Type: "status", Text: m.Param(1) + ": " + m.Trailing()}) // End of /NAMES list.
			delete(n.namesTo, k)
			delete(n.namesList, k)
		}
		if b := n.buffers[fold(m.Param(1))]; b != nil {
			n.sendUsers(b)
			n.requestGap(b)
		}
	case "MODE":
		target := m.Param(0)
		b := n.buffers[fold(target)]
		if b == nil || !n.isChannel(target) {
			if fold(target) == fold(n.nick) { // our own user modes: bot (+B) and oper (-o) badges follow
				n.selfUserModes(m.Param(1))
			}
			n.addMsg(srv, &store.Message{Time: t, Type: "mode", Nick: from, Text: strings.Join(m.Params, " ")})
			return
		}
		n.applyModes(b, m.Params[1:])
		n.addMsg(b, &store.Message{Time: t, Type: "mode", Nick: from, Text: strings.Join(m.Params[1:], " ")})
		n.sendUsers(b)
	case "375", "372", "376":
		n.addMsg(srv, &store.Message{Time: t, Type: "motd", Text: m.Trailing()})
	case "381": // RPL_YOUREOPER: our own oper badge, without waiting for a WHO
		n.setOper(n.nick, true)
		n.addMsg(srv, &store.Message{Time: t, Type: "status", Text: m.Trailing()})
	case "ERROR":
		n.addMsg(srv, &store.Message{Time: t, Type: "error", Text: m.Trailing()})
	case "311", "314", "312", "313", "317", "318", "319", "301", "307", "320", "330", "335", "338", "378", "379", "671", "276", "310", "369", "401", "402", "344", "350", "569":
		if m.Command == "311" && len(m.Params) >= 6 { // nick user host * :realname
			n.notePerson(m.Param(1), m.Trailing(), "", false)
		}
		if m.Command == "330" { // RPL_WHOISACCOUNT <me> <nick> <account>
			n.notePerson(m.Param(1), "", m.Param(2), true)
		}
		if m.Command == "335" { // RPL_WHOISBOT
			n.markBot(m.Param(1))
		}
		if m.Command == "313" { // RPL_WHOISOPERATOR
			n.setOper(m.Param(1), true)
		}
		if m.Command == "301" && n.caps["extended-monitor"] { // also the answer to a message
			n.setAway(m.Param(1), true, true)
		}
		if n.whoisLine(m, t) {
			return
		}
		if m.Command == "301" && len(m.Params) >= 2 { // the answer to a message
			am := msgL("status", "{nick} is away: {message}", "nick", m.Param(1), "message", m.Trailing())
			if len(m.Params) < 3 || m.Trailing() == "*" || m.Trailing() == "" {
				am = msgL("status", "{nick} is away", "nick", m.Param(1))
			}
			am.Time = t
			if q := n.buffers[fold(m.Param(1))]; q != nil {
				srv = q
			}
			n.addMsg(srv, am)
			return
		}
		fallthrough
	default:
		// numerics and anything else: show in the server buffer
		params := m.Params
		if len(params) > 0 && len(m.Command) == 3 && m.Command[0] >= '0' && m.Command[0] <= '9' {
			params = dropEchoedCounts(params[1:]) // drop our own nick
		}
		typ := "status"
		if m.Command[0] == '4' || m.Command[0] == '5' {
			typ = "error"
		}
		n.addMsg(srv, &store.Message{Time: t, Type: typ, Text: strings.Join(params, " ")})
	}
}

// setTopicSeen remembers the topic shown in b, also across restarts.
// Caller holds n.mu.
func (n *NetConn) setTopicSeen(b *bufState) {
	k := fold(b.Name)
	if n.topicSeen[k] == b.Topic {
		return
	}
	n.topicSeen[k] = b.Topic
	b.TopicSeen = b.Topic
	n.u.m.store.SetTopicSeen(context.Background(), b.ID, b.Topic)
}

// person: what LoungeChat knows about a nick beyond user@host.
type person struct {
	Realname, Account string
}

// notePerson records a real name and/or account ("" = unknown, "*" or "0"
// account = not logged in). setAccount says the account value is known.
// Caller holds n.mu.
func (n *NetConn) notePerson(nick, realname, account string, setAccount bool) {
	if nick == "" {
		return
	}
	if n.people == nil || len(n.people) > 50000 {
		n.people = map[string]*person{}
	}
	p := n.people[fold(nick)]
	if p == nil {
		p = &person{}
		n.people[strings.Clone(fold(nick))] = p
	}
	if realname != "" && p.Realname != realname {
		realname = strings.Clone(realname) // kept: not the whole line with it
		p.Realname = realname
		// the Extended layout shows it beside the nick
		if n.rnWho != nil {
			n.rnWho[fold(nick)] = realname
		} else {
			n.u.broadcast(Event{Type: "realname", NetworkID: n.cfg.ID, Nick: nick, Realname: realname})
		}
	}
	if setAccount {
		if account == "*" || account == "0" {
			account = ""
		}
		p.Account = strings.Clone(account)
	}
}

// personLine adds a line about someone (host or account change) to every
// channel they share with us and to their query; our own changes with no
// channel to show them in go to the server buffer.
func (n *NetConn) personLine(nick string, self bool, m *store.Message) {
	shown := false
	for _, b := range n.buffers {
		if b.Users[fold(nick)] != nil || (b.Kind == "query" && fold(b.Name) == fold(nick)) {
			c := *m
			n.addMsg(b, &c)
			shown = true
		}
	}
	if !shown && self {
		if srv := n.buffers["*"]; srv != nil {
			n.addMsg(srv, m)
		}
	}
}

// UserInfo is what the nick card shows: user@host, real name, account.
func (u *UserState) UserInfo(networkID int64, nick string) (*Event, error) {
	n := u.net(networkID)
	if n == nil {
		return nil, errors.New(i18n.T("no such network"))
	}
	ev := &Event{Type: "user_info", NetworkID: networkID, Nick: nick, Host: n.knownHost(nick)}
	n.mu.Lock()
	defer n.mu.Unlock()
	if p := n.people[fold(nick)]; p != nil {
		ev.Realname, ev.Account = p.Realname, p.Account
	}
	return ev, nil
}

// whoToken marks the WHOX replies to LoungeChat's own WHO.
const whoToken = "152"

// markBot records a bot (IRCv3 bot mode), shown with a BOT badge.
// Caller holds n.mu.
// selfUserModes applies a change to our own user modes ("+B", "-o"…).
func (n *NetConn) selfUserModes(modes string) {
	on := true
	for i := 0; i < len(modes); i++ {
		switch c := modes[i]; {
		case c == '+' || c == '-':
			on = c == '+'
		case n.botMode != 0 && c == n.botMode:
			if on {
				n.markBot(n.nick)
			} else {
				n.unmarkBot(n.nick)
			}
		case c == 'o' && !on: // +o comes with 381/WHO; losing it only shows here
			n.setOper(n.nick, false)
		}
	}
}

func (n *NetConn) unmarkBot(nick string) {
	k := fold(nick)
	if !n.bots[k] {
		return
	}
	delete(n.bots, k)
	off := false
	n.u.broadcast(Event{Type: "bot", NetworkID: n.cfg.ID, Nick: nick, Connected: &off})
}

func (n *NetConn) markBot(nick string) {
	k := fold(nick)
	if nick == "" || n.bots[k] {
		return
	}
	if n.bots == nil {
		n.bots = map[string]bool{}
	}
	n.bots[k] = true
	n.u.broadcast(Event{Type: "bot", NetworkID: n.cfg.ID, Nick: nick})
}

func (n *NetConn) partSelf(b *bufState) {
	b.Joined, b.In = false, false
	n.u.m.store.SetBufferJoined(context.Background(), b.ID, false, b.ChanKey)
	n.u.broadcast(Event{Type: "buffer_new", NetworkID: n.cfg.ID, Buffer: n.bufferInfo(b)})
}

// applyModes updates member prefixes for +o/+v style modes; other modes are only displayed.
func (n *NetConn) applyModes(b *bufState, params []string) {
	if len(params) == 0 {
		return
	}
	args := params[1:]
	add := true
	for _, c := range params[0] {
		switch {
		case c == '+':
			add = true
		case c == '-':
			add = false
		case strings.ContainsRune(n.prefixes, c):
			if len(args) == 0 {
				return
			}
			nick := args[0]
			args = args[1:]
			cu := b.Users[fold(nick)]
			if cu == nil {
				continue
			}
			sym := n.prefixSym[strings.IndexRune(n.prefixes, c)]
			has := strings.IndexByte(cu.Prefix, sym) >= 0
			if add && !has {
				cu.Prefix += string(sym)
			} else if !add && has {
				cu.Prefix = strings.ReplaceAll(cu.Prefix, string(sym), "")
			}
			// keep prefixes in rank order
			var sorted []byte
			for i := 0; i < len(n.prefixSym); i++ {
				if strings.IndexByte(cu.Prefix, n.prefixSym[i]) >= 0 {
					sorted = append(sorted, n.prefixSym[i])
				}
			}
			cu.Prefix = string(sorted)
		case strings.ContainsRune("beIkfljLqahyH", c): // modes that commonly take args (approximation; CHANMODES not parsed yet)
			if (add || c != 'l') && len(args) > 0 {
				args = args[1:]
			}
		}
	}
}

func (n *NetConn) handleCap(m *irc.Message) {
	sub := m.Param(1)
	if n.connected && (sub == "LS" || sub == "LIST") { // the user's own /cap ls, /cap list: show the answer
		if m.Param(2) == "*" {
			n.lsCaps = append(n.lsCaps, strings.Fields(m.Trailing())...)
			return
		}
		all := append(n.lsCaps, strings.Fields(m.Trailing())...)
		n.lsCaps = nil
		n.addMsg(n.buffers["*"], &store.Message{Time: msgTime(m), Type: "status", Text: "CAP " + sub + ": " + strings.Join(all, " ")})
		return
	}
	switch sub {
	case "LS":
		if m.Param(2) == "*" { // multiline LS: wait for the last chunk
			n.lsCaps = append(n.lsCaps, strings.Fields(m.Trailing())...)
			return
		}
		all := append(n.lsCaps, strings.Fields(m.Trailing())...)
		n.lsCaps = nil
		n.serverCaps = all
		if n.stsCap(all) {
			n.addMsg(n.buffers["*"], msgL("status", "The network asks for a secure connection (STS): reconnecting with TLS on port {port}…", "port", strconv.Itoa(n.stsUpgrade)))
			n.raw.Close()
			return
		}
		var req []string
		for _, c := range all {
			name, val, _ := strings.Cut(c, "=")
			for _, w := range wantedCaps {
				if name != w {
					continue
				}
				if w == "sasl" {
					if !n.pickSASL(val) {
						continue
					}
				}
				req = append(req, name)
			}
		}
		if len(req) > 0 {
			n.conn.Writef("CAP REQ :%s", strings.Join(req, " "))
		} else if !n.connected {
			n.capEnd()
		}
	case "ACK":
		sasl := false
		for _, c := range strings.Fields(m.Trailing()) {
			if strings.HasPrefix(c, "-") {
				delete(n.caps, c[1:])
				continue
			}
			n.caps[c] = true
			if c == "sasl" {
				sasl = true
			}
		}
		if n.connected {
			n.addMsg(n.buffers["*"], &store.Message{Time: msgTime(m), Type: "status", Text: "CAP ACK: " + m.Trailing()})
			n.syncDownCaps()
			n.regSync()
			if sasl && !n.saslOK { // services are back
				n.startSASL()
			}
			return
		}
		if !sasl || !n.startSASL() {
			n.capEnd()
		}
	case "NAK":
		if !n.connected {
			n.capEnd()
		} else {
			n.addMsg(n.buffers["*"], &store.Message{Time: msgTime(m), Type: "status", Text: "CAP NAK: " + m.Trailing()})
		}
	case "NEW":
		n.stsCap(strings.Fields(m.Trailing()))
		if n.connected { // during registration it's part of the setup, not news
			n.addMsg(n.buffers["*"], &store.Message{Time: msgTime(m), Type: "status", Text: "CAP NEW: " + m.Trailing()})
		}
		for _, c := range strings.Fields(m.Trailing()) { // replaces an older value of the same cap
			name, _, _ := strings.Cut(c, "=")
			n.serverCaps = slices.DeleteFunc(n.serverCaps, func(x string) bool { xn, _, _ := strings.Cut(x, "="); return xn == name })
			n.serverCaps = append(n.serverCaps, c)
		}
		var req []string
		for _, c := range strings.Fields(m.Trailing()) {
			name, val, _ := strings.Cut(c, "=")
			for _, w := range wantedCaps {
				if name == w && (w != "sasl" || !n.saslOK && n.pickSASL(val)) {
					req = append(req, name)
				}
			}
		}
		if len(req) > 0 {
			n.conn.Writef("CAP REQ :%s", strings.Join(req, " "))
		}
	case "DEL":
		if n.connected {
			n.addMsg(n.buffers["*"], &store.Message{Time: msgTime(m), Type: "status", Text: "CAP DEL: " + m.Trailing()})
		}
		for _, c := range strings.Fields(m.Trailing()) {
			delete(n.caps, c)
			n.serverCaps = slices.DeleteFunc(n.serverCaps, func(x string) bool { name, _, _ := strings.Cut(x, "="); return name == c })
		}
		n.syncDownCaps()
		n.regSync()
	}
}

// pickSASL chooses how to log in from the mechanisms the server lists ("" =
// it doesn't say); false = it can't be done. Caller holds n.mu.
func (n *NetConn) pickSASL(mechs string) bool {
	has := func(m string) bool { return mechs == "" || slices.Contains(strings.Split(mechs, ","), m) }
	n.saslNext = nil
	if n.hasCert && has("EXTERNAL") {
		n.saslNext = append(n.saslNext, "EXTERNAL")
	}
	if n.cfg.SASLUser != "" {
		if mechs != "" && has("SCRAM-SHA-256") {
			n.saslNext = append(n.saslNext, "SCRAM-SHA-256")
		}
		if has("PLAIN") { // also where an account has no SCRAM password yet
			n.saslNext = append(n.saslNext, "PLAIN")
		}
	}
	return len(n.saslNext) > 0
}

// saslParts cuts an AUTHENTICATE payload into the 400 bytes a line may have;
// a last full part is followed by "+".
func saslParts(s string) []string {
	var out []string
	for len(s) >= 400 {
		out = append(out, s[:400])
		s = s[400:]
	}
	if s == "" {
		s = "+"
	}
	return append(out, s)
}

// identify logs in through the services alias (never PRIVMSG). Caller holds n.mu.
func (n *NetConn) identify() {
	if n.nsAlias == "none" {
		return
	}
	if n.nsAlias == "" {
		n.nsAlias = "NS"
	}
	n.conn.Writef("%s IDENTIFY %s", n.nsAlias, n.cfg.ServicesPass)
}

// keepnick reclaims the configured nick when its holder changes nick or
// quits, and identifies again once we have it. To never loop against
// services (reclaim -> no identify -> renamed to Guest -> reclaim ...),
// losing the configured nick to anything but our own reclaim (services
// rename, SVSNICK, the user's /nick) stops keepnick until the next
// reconnect: at most one attempt. Caller holds n.mu.
func (n *NetConn) keepnick(from, newNick string, self bool) {
	want := n.cfg.Nick
	if !n.connected || want == "" {
		return
	}
	if self {
		switch {
		case fold(newNick) == fold(want):
			if n.cfg.ServicesPass != "" && !n.saslOK {
				n.identify()
			}
		case fold(from) == fold(want):
			// we had it and were moved off it
			if !n.keepOff {
				n.keepOff = true
				nm := msgL("status", "Nick changed away from {nick}; not reclaiming it again until the next reconnect", "nick", want)
				nm.Time = time.Now().UnixMilli()
				n.addMsg(n.buffers["*"], nm)
			}
		}
		return
	}
	if n.keepOff {
		return
	}
	if fold(from) == fold(want) && fold(n.nick) != fold(want) && fold(newNick) != fold(want) {
		n.conn.Writef("NICK %s", want)
	}
}

// runPerform sends the perform lines through the normal input path, so
// "/cmd" works as typed; lines without a slash are sent raw.
func (n *NetConn) runPerform(text string) {
	time.Sleep(time.Second) // let IDENTIFY land first
	n.mu.Lock()
	srv := n.buffers["*"]
	n.mu.Unlock()
	if srv == nil {
		return
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") && !strings.Contains(line, " ") {
			continue
		}
		n.mu.Lock()
		line = strings.ReplaceAll(line, "$nick", n.nick)
		n.mu.Unlock()
		if !strings.HasPrefix(line, "/") {
			line = "/quote " + line
		}
		if err := n.u.Input(srv.ID, line, ""); err != nil {
			n.statusL("Perform: {error}", "error", err.Error())
		}
	}
}

// topicAsk marks the channel's next topic reply as wanted. Caller holds n.mu.
// to is the tab that asked; the reply is shown there, or in the server
// tab for a channel we are not in.
func (n *NetConn) topicAsk(name string, to *bufState) {
	if c := n.buffers[fold(name)]; c == nil || !c.Joined { // not in it: the server tab
		to = n.buffers["*"]
	}
	n.topicQ[fold(name)] = true
	n.topicTo[fold(name)] = to
}

// addrIP returns the IP in a dialRotating address ("host:port (ip)"), or
// "" when the server was given as an IP or reached over WebSocket.
func addrIP(addr string) string {
	if i := strings.LastIndex(addr, " ("); i >= 0 && strings.HasSuffix(addr, ")") {
		return addr[i+2 : len(addr)-1]
	}
	return ""
}

// forgetIP drops the saved server address if it is still ip.
func (n *NetConn) forgetIP(ip string) {
	if ip == "" {
		return
	}
	n.mu.Lock()
	if n.lastIP != ip {
		n.mu.Unlock()
		return
	}
	n.lastIP = ""
	id := n.cfg.ID
	n.mu.Unlock()
	_ = n.u.m.store.SetLastIP(context.Background(), id, "")
}

// reactTags reads an IRCv3 reaction: +draft/react (or +draft/unreact) with
// +draft/reply naming the message.
func reactTags(tags irc.Tags) (emoji, ref string, remove bool) {
	ref = replyTag(tags)
	if e := tags["+draft/react"]; e != "" {
		return e, ref, false
	}
	if e := tags["+react"]; e != "" {
		return e, ref, false
	}
	if e := tags["+draft/unreact"]; e != "" {
		return e, ref, true
	}
	if e := tags["+unreact"]; e != "" { // the name once the spec is final
		return e, ref, true
	}
	return "", ref, false
}

// react stores a reaction and tells the browsers. Called with n.mu held.
func (n *NetConn) react(b *bufState, ref, nick, emoji string, remove bool) {
	if len(emoji) > 64 {
		return
	}
	changed, err := n.u.m.store.React(context.Background(), b.ID, ref, nick, emoji, time.Now().UnixMilli(), remove)
	if err != nil || !changed {
		return
	}
	n.u.broadcast(Event{Type: "react", NetworkID: n.cfg.ID, BufferID: b.ID, Ref: ref, Nick: nick, Emoji: emoji, Remove: remove})
}

// React sends the user's reaction to a message (msgid) in a buffer.
func (u *UserState) React(bufferID int64, ref, emoji string, remove bool) error {
	n, b := u.findBuffer(bufferID)
	if b == nil || b.Kind == "server" {
		return fmt.Errorf("no such buffer")
	}
	if ref == "" || emoji == "" || len(emoji) > 64 || strings.ContainsAny(ref+emoji, " ;\\\r\n") {
		return fmt.Errorf("bad reaction")
	}
	n.mu.Lock()
	ok, echo := n.caps["message-tags"], n.caps["echo-message"]
	n.mu.Unlock()
	if !ok {
		return fmt.Errorf("this network doesn't support reactions")
	}
	tag := "+draft/react="
	if remove {
		tag = "+draft/unreact="
	}
	if err := n.send("@+draft/reply=" + ref + ";" + tag + emoji + " TAGMSG " + b.Name); err != nil {
		return err
	}
	if !echo {
		n.mu.Lock()
		n.react(b, ref, n.nick, emoji, remove)
		n.mu.Unlock()
	}
	return nil
}

// tagDenied reports whether ISUPPORT CLIENTTAGDENY blocks a client tag
// (without its "+"), as IRCCloud's clients read it.
func (n *NetConn) tagDenied(name string) bool {
	denied := false
	for _, t := range strings.Split(n.tagDeny, ",") {
		if t == "*" || t == name {
			denied = true
		}
		if t == "-"+name {
			denied = false
		}
	}
	return denied
}

// tagBlocks: whether replies and reactions can't be sent on this network.
// Called with n.mu held.
func (n *NetConn) tagBlocks() (noReply, noReact bool) {
	if !n.caps["message-tags"] {
		return true, true
	}
	noReply = n.tagDenied("reply") && n.tagDenied("draft/reply")
	return noReply, noReply || n.tagDenied("draft/react")
}

// setAway records whether a nick is away; with notify, the channels they're
// in get their user list again (the list is sent after WHO anyway).
func (n *NetConn) setAway(nick string, away, notify bool) {
	k := strings.Clone(fold(nick))
	if nick == "" || n.away[k] == away {
		return
	}
	if n.away == nil {
		n.away = map[string]bool{}
	}
	if away {
		n.away[k] = true
	} else {
		delete(n.away, k)
	}
	if notify {
		n.sendPresence(k)
		for _, b := range n.buffers {
			if b.Users[k] != nil {
				n.sendUsers(b)
			}
		}
	}
}

// dropEchoedCounts keeps only the text when every parameter before it is a
// number the text repeats, e.g. 265/266 on UnrealIRCd, Solanum and Ergo:
// "53 134 :Current local users 53, max 134".
func dropEchoedCounts(params []string) []string {
	if len(params) < 2 {
		return params
	}
	text := params[len(params)-1]
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r < '0' || r > '9' }) {
		words[w] = true
	}
	for _, p := range params[:len(params)-1] {
		if _, err := strconv.Atoi(p); err != nil || !words[p] {
			return params
		}
	}
	return params[len(params)-1:]
}

// selfQuitLines shows our own QUIT in every channel we're in: the server
// tells everyone else, but not us (the connection is gone by then).
// Channels stay marked joined, so they're rejoined on the next connect.
// Caller holds n.mu.
func (n *NetConn) selfQuitLines(reason string) {
	if !n.connected {
		return
	}
	text := "Quit: " + reason // as ircds show a client's quit reason
	if uh := n.hosts[fold(n.nick)]; uh != "" {
		text = uh + "\x1f" + text
	}
	for _, b := range n.buffers {
		if b.Kind == "channel" && b.Joined && b.Users[fold(n.nick)] != nil {
			n.addMsg(b, &store.Message{Type: "quit", Nick: n.nick, Text: text, Self: true})
		}
	}
}

// joinText is a join line's text: user@host, then the account ("" = not
// logged in) and the real name from extended-join, split by \x1f.
func joinText(host, account, realname string) string {
	if account == "*" || account == "0" {
		account = ""
	}
	if account == "" && realname == "" {
		return host
	}
	return host + "\x1f" + account + "\x1f" + realname
}

// contextChan is the channel a private message says it belongs in (IRCv3
// channel-context: a bot's private reply to a command typed there), or nil:
// the other person has to be in that channel with us, and allowed to write
// to us in private. Caller holds n.mu.
func (n *NetConn) contextChan(m *irc.Message, self bool) *bufState {
	name := m.Tags["+channel-context"]
	if name == "" {
		name = m.Tags["+draft/channel-context"]
	}
	if name == "" || m.Prefix == nil || !n.isChannel(name) {
		return nil
	}
	who := m.Prefix.Name
	if self {
		who = m.Param(0)
	}
	b := n.buffers[fold(name)]
	if b == nil || b.Kind != "channel" || !b.In || b.Users[fold(who)] == nil {
		return nil
	}
	if !self && m.Command == "PRIVMSG" && !n.pmAllowed(who) {
		return nil
	}
	return b
}

// withHost puts user@host before a part/quit reason, split by \x1f (never
// sent on IRC), so the client can show "nick (user@host) quit (reason)".
func withHost(p *irc.Prefix, reason string) string {
	if p == nil || p.User == "" || p.Host == "" {
		return reason
	}
	return p.User + "@" + p.Host + "\x1f" + reason
}

// shares says whether a folded nick is in one of our channels or has an
// open query. Caller holds n.mu.
func (n *NetConn) shares(k string) bool {
	for _, b := range n.buffers {
		if b.Users[k] != nil || (b.Kind == "query" && fold(b.Name) == k) {
			return true
		}
	}
	return false
}

// isupportValue undoes ISUPPORT value escapes (\x20, \x5C, \x3D).
func isupportValue(v string) string {
	if !strings.Contains(v, `\x`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+3 < len(v) && v[i+1] == 'x' {
			if c, err := strconv.ParseUint(v[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(c))
				i += 3
				continue
			}
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

// setIcon records the network's icon (an http(s) URL) and tells browsers.
// Caller holds n.mu.
func (n *NetConn) setIcon(url string) {
	if (!strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://")) || len(url) > 400 {
		url = ""
	}
	if url == n.icon {
		return
	}
	n.icon = url
	n.u.broadcast(Event{Type: "network_icon", NetworkID: n.cfg.ID, Avatar: url})
}

// setOper records whether a nick is an IRC operator and tells browsers
// (the user list and nick card show a badge). Caller holds n.mu.
func (n *NetConn) setOper(nick string, on bool) {
	k := fold(nick)
	if nick == "" || n.opers[k] == on {
		return
	}
	if on {
		if n.opers == nil {
			n.opers = map[string]bool{}
		}
		n.opers[k] = true
	} else {
		delete(n.opers, k)
	}
	n.u.broadcast(Event{Type: "oper", NetworkID: n.cfg.ID, Nick: nick, Connected: &on})
}

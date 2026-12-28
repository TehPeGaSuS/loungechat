package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"loungechat/internal/preview"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"loungechat/internal/store"
)

// Web Push: highlights and private messages reach installed apps / browsers
// even when LoungeChat isn't open. While you're using it, only the device
// you're on gets them, for the conversations not on its screen (see pushTo).

var vapidMu sync.Mutex

// VAPID returns the server's VAPID key pair, creating and storing it on
// first use. Keys that couldn't be stored aren't used (they'd change at the
// next restart and invalidate every subscription); it's retried next time.
func (m *Manager) VAPID() (pub, priv string) {
	vapidMu.Lock()
	defer vapidMu.Unlock()
	if m.vapidPub != "" {
		return m.vapidPub, m.vapidPriv
	}
	ctx := context.Background()
	p1, ok1 := m.store.ServerKV(ctx, "vapid_public")
	p2, ok2 := m.store.ServerKV(ctx, "vapid_private")
	if !ok1 || !ok2 {
		priv, pub, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			log.Printf("push: VAPID keys: %v", err)
			return "", ""
		}
		if err := m.store.SetServerKV(ctx, "vapid_private", priv); err != nil {
			log.Printf("push: storing VAPID keys: %v", err)
			return "", ""
		}
		if err := m.store.SetServerKV(ctx, "vapid_public", pub); err != nil {
			log.Printf("push: storing VAPID keys: %v", err)
			return "", ""
		}
		p1, ok1 = m.store.ServerKV(ctx, "vapid_public")
		p2, ok2 = m.store.ServerKV(ctx, "vapid_private")
		if !ok1 || !ok2 {
			return "", ""
		}
	}
	m.vapidPub, m.vapidPriv = p1, p2
	return p1, p2
}

// focusTTL: a window reporting focus re-reports every minute; a focus
// that isn't refreshed (sleeping laptop, dead connection) stops counting.
const focusTTL = 2 * time.Minute

// Focus is what a window in use says about itself.
type Focus struct {
	BufferID int64  // the conversation on its screen
	Session  string // its login, which ties it to the device's push subscription
	Popups   bool   // it shows notifications for the other conversations itself
	at       time.Time
}

// SetFocus records that one of the user's windows has focus; nil = lost it.
func (u *UserState) SetFocus(c *Client, f *Focus) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.clients[c]; !ok {
		return
	}
	if u.focused == nil {
		u.focused = map[*Client]Focus{}
	}
	if f != nil {
		f.at = time.Now()
		u.focused[c] = *f
	} else {
		delete(u.focused, c)
	}
}

// pushTo says where a push about a conversation goes (0 = about none): to
// every device while no window has focus, else only to the logins in use, and
// nowhere if one of them has it on the screen.
func (u *UserState) pushTo(bufferID int64) (all bool, sessions map[string]bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	sessions = map[string]bool{}
	inUse, seen := false, bufferID == 0
	popups := map[string]bool{}
	for c, f := range u.focused {
		if _, live := u.clients[c]; !live || time.Since(f.at) > focusTTL {
			delete(u.focused, c)
			continue
		}
		inUse = true
		seen = seen || f.BufferID == bufferID
		if f.Popups {
			popups[f.Session] = true
		} else if f.Session != "" {
			sessions[f.Session] = true
		}
	}
	if !inUse {
		return true, nil
	}
	if seen {
		return false, nil
	}
	for s := range popups {
		delete(sessions, s)
	}
	return false, sessions
}

type pushPayload struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	BufferID int64  `json:"bufferId"`
	Tag      string `json:"tag"`
	Logs     bool   `json:"logs,omitempty"`   // a log ZIP is ready, see export.go
	Failed   bool   `json:"failed,omitempty"` // or couldn't be made
	Unread   int    `json:"unread,omitempty"` // for the number on the app's icon
	// The device takes away its older notifications (sent before At) of
	// conversations not in Waiting: they were read on another device. nil =
	// unknown, takes none away. iPhones allow no push that shows nothing, so
	// this can only come along with a new notification.
	Waiting []int64 `json:"waiting"`
	At      int64   `json:"at"`
}

// maxWaiting keeps the payload under the push services' 4 KB.
const maxWaiting = 100

// pushClient only reaches public addresses on 443 (checked on the resolved
// address of every connection, so DNS tricks don't help): subscriptions
// come from users and mustn't become a way to probe internal services.
var pushClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout: 6 * time.Second,
			Control: func(network, address string, _ syscall.RawConn) error {
				ap, err := netip.ParseAddrPort(address)
				if err != nil || !preview.PublicAddr(ap.Addr()) || ap.Port() != 443 {
					return fmt.Errorf("refusing to connect to %s", address)
				}
				return nil
			},
		}).DialContext,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       60 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// maybePush is called for every stored line (caller holds n.mu).
func (n *NetConn) maybePush(b *bufState, m *store.Message) {
	if !m.Highlight || m.Ignored != "" || m.Self || b.Muted {
		return
	}
	if time.Since(time.UnixMilli(m.Time)) > 2*time.Minute {
		return // history backfill, not news
	}
	title := m.Nick
	if b.Kind == "channel" {
		title = m.Nick + " in " + b.Name
	}
	title += " (" + n.cfg.Name + ")"
	body := stripCodes(m.Text)
	if m.Type == "action" {
		body = "* " + m.Nick + " " + body
	}
	if r := []rune(body); len(r) > 200 {
		body = string(r[:200]) + "…"
	}
	p := pushPayload{Title: title, Body: body, BufferID: b.ID, Tag: "lc-" + strconv.FormatInt(b.ID, 10)}
	n.u.queuePush(p)
}

// queuePush hands a notification to the user's push worker; when the queue
// is full (highlight flood, slow push service) it's dropped.
func (u *UserState) queuePush(p pushPayload) {
	u.mu.Lock()
	if u.pushQ == nil {
		u.pushQ = make(chan pushPayload, 16)
		go func(q chan pushPayload) {
			for p := range q {
				u.push(p)
			}
		}(u.pushQ)
	}
	q := u.pushQ
	u.mu.Unlock()
	select {
	case q <- p:
	default:
	}
}

func (u *UserState) push(p pushPayload) {
	all, sessions := u.pushTo(p.BufferID)
	if !all && len(sessions) == 0 {
		return
	}
	pub, priv := u.m.VAPID()
	if pub == "" {
		return
	}
	ctx := context.Background()
	subs, err := u.m.store.PushSubs(ctx, u.User.ID)
	if !all {
		subs = slices.DeleteFunc(subs, func(s store.PushSub) bool { return !sessions[s.Session] })
	}
	if err != nil || len(subs) == 0 {
		return
	}
	p.At = time.Now().UnixMilli()
	if p.Unread, p.Waiting, err = u.m.store.UnreadHighlights(ctx, u.User.ID); err != nil {
		log.Printf("push: unread count: %v", err)
	}
	if len(p.Waiting) > maxWaiting {
		p.Waiting = nil
	}
	data, _ := json.Marshal(p)
	for _, s := range subs {
		resp, err := webpush.SendNotification(data, &webpush.Subscription{Endpoint: s.Endpoint, Keys: webpush.Keys{P256dh: s.P256dh, Auth: s.Auth}},
			&webpush.Options{HTTPClient: pushClient, Subscriber: "https://github.com/loungechat", VAPIDPublicKey: pub, VAPIDPrivateKey: priv, TTL: 3600, Urgency: webpush.UrgencyHigh})
		if err != nil {
			log.Printf("push to %s: %v", short(s.Endpoint), err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound {
			u.m.store.DeletePushSub(ctx, 0, s.Endpoint) // unsubscribed / expired
		} else if resp.StatusCode >= 400 {
			log.Printf("push to %s: %s", short(s.Endpoint), resp.Status)
		}
	}
}

func short(endpoint string) string {
	if i := strings.Index(endpoint, "://"); i >= 0 {
		endpoint = endpoint[i+3:]
	}
	if i := strings.IndexByte(endpoint, '/'); i >= 0 {
		endpoint = endpoint[:i]
	}
	return endpoint
}

func stripCodes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0x03: // colour: up to 2 digits, optional ,2 digits
			j := i + 1
			for k := 0; k < 2 && j < len(s) && s[j] >= '0' && s[j] <= '9'; k++ {
				j++
			}
			if j > i+1 && j+1 < len(s) && s[j] == ',' && s[j+1] >= '0' && s[j+1] <= '9' {
				j += 2
				if j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
			}
			i = j - 1
		case c == 0x04: // hex colour
			j := i + 1
			if j+6 <= len(s) {
				j += 6
				if j+7 <= len(s) && s[j] == ',' {
					j += 7
				}
			}
			i = j - 1
		case c < 0x20 && c != '\n':
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

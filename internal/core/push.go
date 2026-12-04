package core

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"loungechat/internal/store"
)

// Web Push: highlights and private messages reach installed apps / browsers
// even when LoungeChat isn't open. Sent only while none of the user's
// windows has focus, so the device you're reading on doesn't buzz.

var vapidOnce sync.Once

// VAPID returns the server's VAPID key pair, creating it on first use.
func (m *Manager) VAPID() (pub, priv string) {
	vapidOnce.Do(func() {
		ctx := context.Background()
		p1, ok1 := m.store.ServerKV(ctx, "vapid_public")
		p2, ok2 := m.store.ServerKV(ctx, "vapid_private")
		if !ok1 || !ok2 {
			var err error
			p2, p1, err = webpush.GenerateVAPIDKeys()
			if err != nil {
				log.Printf("push: VAPID keys: %v", err)
				return
			}
			m.store.SetServerKV(ctx, "vapid_public", p1)
			m.store.SetServerKV(ctx, "vapid_private", p2)
		}
		m.vapidPub, m.vapidPriv = p1, p2
	})
	return m.vapidPub, m.vapidPriv
}

// SetFocus records whether one of the user's windows has focus.
func (u *UserState) SetFocus(c *Client, focused bool) {
	u.mu.Lock()
	if u.focused == nil {
		u.focused = map[*Client]bool{}
	}
	if focused {
		u.focused[c] = true
	} else {
		delete(u.focused, c)
	}
	u.mu.Unlock()
}

func (u *UserState) anyFocused() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	for c := range u.focused {
		if _, ok := u.clients[c]; ok {
			return true
		}
	}
	return false
}

type pushPayload struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	BufferID int64  `json:"bufferId"`
	Tag      string `json:"tag"`
}

var pushClient = &http.Client{Timeout: 15 * time.Second}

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
	if len(n.u.netList()) > 1 {
		title += " (" + n.cfg.Name + ")"
	}
	body := stripCodes(m.Text)
	if m.Type == "action" {
		body = "* " + m.Nick + " " + body
	}
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	p := pushPayload{Title: title, Body: body, BufferID: b.ID, Tag: "lc-" + strconv.FormatInt(b.ID, 10)}
	go n.u.push(p)
}

func (u *UserState) push(p pushPayload) {
	if u.anyFocused() {
		return
	}
	pub, priv := u.m.VAPID()
	if pub == "" {
		return
	}
	ctx := context.Background()
	subs, err := u.m.store.PushSubs(ctx, u.User.ID)
	if err != nil || len(subs) == 0 {
		return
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
		case c < 0x20:
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

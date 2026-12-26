package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// Account requests: people type !request on IRC, where the account named in
// [requests] sees it, and an admin answers in Settings → Requests. The bot
// is an ordinary LoungeChat account; this only adds the part that answers.

const (
	requestCommand  = "!request"
	requestInvite   = 7                // days the link is valid
	requestsShown   = 100              // decided ones in the list
	requestCooldown = 15 * time.Second // per person
	requestQueue    = 10               // waiting to be looked up, per network
)

// RequestInfo is what Settings → Requests shows.
type RequestInfo struct {
	On    bool            `json:"on"`
	Open  int             `json:"open"`
	Items []store.Request `json:"items"`         // null when only the number changed
	Bot   *BotInfo        `json:"bot,omitempty"` // with items
}

// BotInfo tells admins whether anybody answers !request.
type BotInfo struct {
	Name     string   `json:"name"`
	Exists   bool     `json:"exists"`
	Networks []string `json:"networks"` // connected ones
}

func (m *Manager) botInfo(ctx context.Context) (*BotInfo, error) {
	b := &BotInfo{Name: m.cfg.Now().Requests.Account, Networks: []string{}}
	usr, err := m.store.UserByName(ctx, b.Name)
	if errors.Is(err, store.ErrNotFound) {
		return b, nil
	} else if err != nil {
		return nil, err
	}
	b.Name, b.Exists = usr.Username, true
	if us := m.requestBot(); us != nil {
		for _, n := range us.netList() {
			n.mu.Lock()
			if n.connected {
				b.Networks = append(b.Networks, n.cfg.Name)
			}
			n.mu.Unlock()
		}
	}
	return b, nil
}

// reqBot is the request bot's state on one network.
type reqBot struct {
	turn sync.Mutex // one lookup at a time
	// under n.mu
	waiting int
	last    map[string]time.Time // user@host → last !request
	tap     chan *irc.Message    // everything received, during a lookup
}

func (m *Manager) requestsOn() bool {
	c := m.cfg.Now()
	return c.Private.Enabled && c.Requests.Account != ""
}

func (u *UserState) isRequestBot() bool {
	return u.m != nil && u.m.cfg != nil && u.m.requestsOn() && strings.EqualFold(u.m.cfg.Now().Requests.Account, u.User.Username)
}

// requestLine sees every line first. True = it holds an invite link we sent,
// which mustn't be kept anywhere. Caller holds n.mu.
func (n *NetConn) requestLine(m *irc.Message, self bool) (secret bool) {
	if !n.u.isRequestBot() {
		return false
	}
	if n.rb.tap != nil {
		select {
		case n.rb.tap <- m:
		default:
		}
	}
	if m.Command != "PRIVMSG" && m.Command != "NOTICE" {
		return false
	}
	if self {
		return strings.Contains(m.Trailing(), "/invite#")
	}
	word, rest, _ := strings.Cut(strings.TrimSpace(stripFormatting(m.Trailing())), " ")
	if m.Command != "PRIVMSG" || !strings.EqualFold(word, requestCommand) || m.Prefix == nil || m.Prefix.User == "" {
		return false
	}
	nick, uh := m.Prefix.Name, m.Prefix.User+"@"+m.Prefix.Host
	if bi := n.batches[m.Tags["batch"]]; bi != nil && bi.typ == "chathistory" {
		return false // from before, replayed
	}
	if old := time.Since(time.UnixMilli(msgTime(m))); old > time.Hour { // replayed without a batch; an hour, as clocks differ
		log.Printf("requests: ignored %s from %s on %s: it's %s old", requestCommand, nick, n.cfg.Name, old.Round(time.Minute))
		return false
	}
	if n.ignoredBy(nick, uh, m.Param(0)) != "" || n.rb.waiting >= requestQueue || time.Since(n.rb.last[uh]) < requestCooldown {
		return false
	}
	if n.rb.last == nil || len(n.rb.last) > 1000 {
		n.rb.last = map[string]time.Time{}
	}
	n.rb.last[uh] = time.Now()
	n.rb.waiting++
	go func() {
		n.rb.turn.Lock()
		defer n.rb.turn.Unlock()
		if err := n.requestFrom(nick, uh, oneLine(rest)); err != nil {
			log.Printf("requests: %s on %s: %v", nick, n.netName(), err)
			n.notice(nick, "Something went wrong here. Try again later, or ask an admin.")
		}
		n.mu.Lock()
		n.rb.waiting--
		n.mu.Unlock()
	}()
	return false
}

func (n *NetConn) netName() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg.Name
}

func (n *NetConn) notice(nick, text string) { n.send("NOTICE " + ircWord(nick) + " :" + text) }

// lookup sends a line and hands every line received to see, until that
// returns true, nothing came for quiet after something matched, or the time
// is over. The caller holds rb.turn.
func (n *NetConn) lookup(line string, most, quiet time.Duration, see func(*irc.Message) (mine, done bool)) (done bool) {
	tap := make(chan *irc.Message, 512)
	n.mu.Lock()
	n.rb.tap = tap
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.rb.tap = nil
		n.mu.Unlock()
	}()
	if n.send(line) != nil {
		return false
	}
	end := time.After(most)
	var still <-chan time.Time
	for {
		select {
		case m := <-tap:
			mine, done := see(m)
			if done {
				return true
			}
			if mine && quiet > 0 {
				still = time.After(quiet)
			}
		case <-still:
			return true
		case <-end:
			return false
		}
	}
}

// accountOf asks the network who a nick is logged in as; "" = nobody. here is
// false when the nick isn't online or nothing came back.
func (n *NetConn) accountOf(nick string) (account string, here bool) {
	registered := false
	here = n.lookup("WHOIS "+ircWord(nick), 20*time.Second, 0, func(m *irc.Message) (mine, done bool) {
		if fold(m.Param(1)) != fold(nick) {
			return false, false
		}
		switch m.Command {
		case "330": // <me> <nick> <account> :is logged in as
			account = m.Param(2)
		case "307": // older services: only that the nick is identified
			registered = true
		case "401":
			nick = "" // offline
			return true, true
		case "318":
			return true, true
		}
		return true, false
	}) && nick != ""
	if account == "" && registered {
		account = nick
	}
	return account, here
}

// lineNames: the account is one of the words of a line.
func lineNames(line, account string) bool {
	for _, w := range strings.Fields(line) {
		if fold(w) == fold(account) || fold(strings.Trim(w, ":;,.()\"'")) == fold(account) {
			return true
		}
	}
	return false
}

// accountInfo is what NickServ says about an account, "" when the network
// has none. Only through the services alias, never by message. It counts from
// the line that names the account: before that it can be a late answer about
// somebody else.
func (n *NetConn) accountInfo(account string) string {
	for _, alias := range []string{"NS", "NICKSERV"} {
		var lines []string
		none := false
		n.lookup(alias+" INFO "+ircWord(account), 10*time.Second, 1500*time.Millisecond, func(m *irc.Message) (mine, done bool) {
			if m.Command == "421" && fold(m.Param(1)) == fold(alias) {
				none = true
				return true, true
			}
			if (m.Command != "NOTICE" && m.Command != "PRIVMSG") || m.Prefix == nil || fold(m.Prefix.Name) != "nickserv" || n.isChannel(m.Param(0)) {
				return false, false
			}
			l := strings.TrimSpace(stripFormatting(m.Trailing()))
			if len(lines) == 0 && !lineNames(l, account) {
				return false, false
			}
			if l != "" && len(lines) < 30 {
				lines = append(lines, l)
			}
			return true, false
		})
		if !none {
			return strings.Join(lines, "\n")
		}
	}
	return ""
}

var (
	regLine  = regexp.MustCompile(`(?i)\breg(istered|\.|istration)`)
	isoT     = regexp.MustCompile(`(\d)T(\d)`)
	regDates = []struct {
		re     *regexp.Regexp
		layout string
	}{
		{regexp.MustCompile(`\b([A-Z][a-z]{2} \d{1,2} \d\d:\d\d:\d\d \d{4})\b`), "Jan 2 15:04:05 2006"}, // Anope, Atheme
		{regexp.MustCompile(`\b(\d{1,2} [A-Z][a-z]{2} \d{4} \d\d:\d\d:\d\d)\b`), "2 Jan 2006 15:04:05"}, // Ergo
		{regexp.MustCompile(`\b(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)\b`), "2006-01-02 15:04:05"},
		{regexp.MustCompile(`\b(\d{4}-\d\d-\d\d)\b`), "2006-01-02"},
	}
)

// registeredAt finds when the account was registered in NickServ's INFO, as
// unix ms; 0 = not there, or in a language or format we don't know. Anope has
// a date for the account and one for the nick, Atheme "User reg." and
// "Registered": the account's wins.
func registeredAt(info string, now time.Time) int64 {
	var found int64
	for _, l := range strings.Split(info, "\n") {
		label, val, ok := strings.Cut(l, ":")
		if !ok || !regLine.MatchString(label) {
			continue
		}
		val = isoT.ReplaceAllString(strings.Join(strings.Fields(val), " "), "$1 $2")
		for _, d := range regDates {
			s := d.re.FindString(val)
			if s == "" {
				continue
			}
			t, err := time.Parse(d.layout, s)
			if err != nil || t.After(now.Add(24*time.Hour)) || t.Year() < 1990 {
				continue
			}
			lab := strings.ToLower(label)
			if found == 0 || strings.Contains(lab, "account") || strings.Contains(lab, "user") {
				found = t.UnixMilli()
			}
			break
		}
	}
	return found
}

func age(ms int64) string {
	if ms == 0 {
		return "registration date unknown"
	}
	d := int(time.Since(time.UnixMilli(ms)).Hours() / 24)
	if d == 1 {
		return "registered 1 day ago"
	}
	return fmt.Sprintf("registered %d days ago", max(d, 0))
}

// requestFrom answers one !request.
func (n *NetConn) requestFrom(nick, uh, message string) error {
	ctx, st := context.Background(), n.u.m.store
	account, here := n.accountOf(nick)
	switch {
	case !here:
		n.notice(nick, "I couldn't check your services account. Try again in a minute.")
		return nil
	case account == "":
		n.notice(nick, "Log in to your services account on this network first, then type "+requestCommand+" again.")
		return nil
	}
	n.mu.Lock()
	network, netID := n.cfg.Name, n.cfg.ID
	n.mu.Unlock()
	r, err := st.LastRequest(ctx, netID, network, account)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err == nil {
		switch {
		case r.Status == store.RequestOpen:
			n.notice(nick, "Your request is already with the admins. You'll get the answer here.")
			return nil
		case r.Status == store.RequestApproved && r.Username != "":
			n.notice(nick, "You already have an account here: "+r.Username+". If you can't log in, ask an admin.")
			return nil
		case r.Status == store.RequestApproved:
			known, err := st.InviteExists(ctx, r.InviteID)
			if err != nil {
				return err
			}
			if known || r.ToldAt == 0 {
				return n.answer(r, nick)
			}
			// the account was deleted since: the admins decide again
		case r.Block || r.ToldAt == 0 || time.Now().Before(n.u.m.askAgain(r)):
			return n.answer(r, nick)
		}
	}
	info := n.accountInfo(account)
	r = &store.Request{Network: network, NetworkID: netID, Nick: nick, Userhost: uh, Account: account, Info: info, Registered: registeredAt(info, time.Now()), Message: message}
	if err := st.CreateRequest(ctx, r); err != nil {
		return err
	}
	n.notice(nick, "Your request was sent to the admins. You'll get the answer here; if you're away then, type "+requestCommand+" again later.")
	who := r.Nick
	if fold(r.Account) != fold(r.Nick) {
		who += " (account " + r.Account + ")"
	}
	n.u.m.tellStaff(fmt.Sprintf("Request #%d on %s: %s, %s. See Settings → Requests.", r.ID, r.Network, who, age(r.Registered)))
	n.u.m.requestsChanged()
	return nil
}

// askAgain is when someone who was denied can ask again.
func (m *Manager) askAgain(r *store.Request) time.Time {
	return time.UnixMilli(r.DecidedAt).Add(m.cfg.Now().Requests.AskAgain.Duration)
}

// inTime says how long until t, for people: "in 30 days".
func inTime(t time.Time) string {
	n, unit := int(math.Ceil(time.Until(t).Hours())), "hour"
	if n <= 0 {
		return "now"
	}
	if n > 48 {
		n, unit = int(math.Ceil(float64(n)/24)), "day"
	}
	if n > 1 {
		unit += "s"
	}
	return fmt.Sprintf("in %d %s", n, unit)
}

// answer sends the decision to a nick that is known to be the right person.
func (n *NetConn) answer(r *store.Request, nick string) error {
	ctx, m := context.Background(), n.u.m
	if r.Status == store.RequestDenied {
		text := "Your request for an account was denied."
		if r.Reason != "" {
			text += " Reason: " + strings.TrimRight(r.Reason, ".") + "."
		}
		if !r.Block {
			text += " You can ask again " + inTime(m.askAgain(r)) + "."
		}
		n.notice(nick, text)
		return m.store.RequestTold(ctx, r.ID, 0)
	}
	if r.InviteID != 0 { // an earlier link they didn't use
		if err := m.store.RevokeInvite(ctx, r.InviteID); err != nil {
			return err
		}
	}
	token, id, err := m.newInvite(r.Network+" / "+r.Account, requestInvite)
	if err != nil {
		return err
	}
	if err := m.store.RequestTold(ctx, r.ID, id); err != nil {
		return err
	}
	n.notice(nick, fmt.Sprintf("Your request was approved! Create your account here: %s/invite#%s (works once, for %d days)", strings.TrimRight(m.cfg.Now().Requests.URL, "/"), token, requestInvite))
	return nil
}

// requestBot is the bot's loaded account, nil when it's off.
func (m *Manager) requestBot() *UserState {
	if !m.requestsOn() {
		return nil
	}
	usr, err := m.store.UserByName(context.Background(), m.cfg.Now().Requests.Account)
	if err != nil {
		return nil
	}
	return m.loaded(usr.ID)
}

// botNet is the bot's connection to a network by id, or by name if there's
// none with that id (0, or removed and added again). nil when it isn't on it.
func (m *Manager) botNet(id int64, name string) *NetConn {
	us := m.requestBot()
	if us == nil {
		return nil
	}
	var found *NetConn
	for _, n := range us.netList() {
		n.mu.Lock()
		on, byID, byName := n.connected, n.cfg.ID == id, strings.EqualFold(n.cfg.Name, name)
		n.mu.Unlock()
		if byID || byName && found == nil {
			if found = nil; on {
				found = n
			}
		}
		if byID {
			break
		}
	}
	return found
}

func (m *Manager) tellStaff(text string) {
	network, channel, ok := config.StaffChannel(m.cfg.Now().Requests.StaffChannel)
	if !ok {
		return
	}
	if n := m.botNet(0, network); n != nil {
		n.send("PRIVMSG " + channel + " :" + text)
	}
}

// requestsChanged updates the number on the admins' screens.
func (m *Manager) requestsChanged() {
	info := m.requestCount()
	m.mu.Lock()
	var users []*UserState
	for _, us := range m.users {
		users = append(users, us)
	}
	m.mu.Unlock()
	for _, us := range users {
		if us.user().Admin {
			us.broadcast(Event{Type: "requests_open", Requests: info})
		}
	}
}

func (m *Manager) requestCount() *RequestInfo {
	n, err := m.store.CountOpenRequests(context.Background())
	if err != nil {
		log.Printf("requests: %v", err)
	}
	return &RequestInfo{On: m.requestsOn(), Open: n}
}

// Requests is the list for admins; callers have checked that.
func (m *Manager) Requests() (*RequestInfo, error) {
	info := m.requestCount()
	var err error
	if info.Bot, err = m.botInfo(context.Background()); err != nil {
		return nil, err
	}
	info.Items, err = m.store.Requests(context.Background(), requestsShown)
	return info, err
}

// DecideRequest approves or denies one and tells the person, if they're
// still there; else they get the answer with the next !request.
func (m *Manager) DecideRequest(id int64, approve bool, by, reason string, block bool) error {
	reason = strings.Join(strings.Fields(reason), " ") // one line, for IRC
	ctx := context.Background()
	status := store.RequestDenied
	if approve {
		status, reason, block = store.RequestApproved, "", false
	}
	ok, err := m.store.DecideRequest(ctx, id, status, by, adminNote(reason), block)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New(i18n.T("Another admin already answered this request."))
	}
	r, err := m.store.Request(ctx, id)
	if err != nil {
		return err
	}
	m.requestsChanged()
	go func() {
		text := fmt.Sprintf("Request #%d (%s on %s) was %s by %s.", r.ID, r.Nick, r.Network, r.Status, by)
		if r.Reason != "" {
			text += " Reason: " + r.Reason
		}
		m.tellStaff(text)
		n := m.botNet(r.NetworkID, r.Network)
		if n == nil {
			return
		}
		n.rb.turn.Lock()
		defer n.rb.turn.Unlock()
		for _, nick := range n.nicksOf(r) {
			if acct, here := n.accountOf(nick); here && acct != "" && fold(acct) == fold(r.Account) {
				// they may have typed !request meanwhile and have the answer
				if now, err := m.store.Request(ctx, id); err != nil || now.ToldAt > 0 {
					return
				}
				if err := n.answer(r, nick); err != nil {
					log.Printf("requests: answer to %s: %v", nick, err)
				}
				m.requestsChanged()
				return
			}
		}
	}()
	return nil
}

// nicksOf are the nicks to try: the one they asked with, and one seen logged
// in to the same account since.
func (n *NetConn) nicksOf(r *store.Request) []string {
	out := []string{r.Nick}
	n.mu.Lock()
	defer n.mu.Unlock()
	for nick, p := range n.people {
		if fold(p.Account) == fold(r.Account) && nick != fold(r.Nick) {
			return append(out, nick)
		}
	}
	return out
}

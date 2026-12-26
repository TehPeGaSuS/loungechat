package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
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
	checkCommand    = "!check"        // the answer again; never makes a request
	memoEvery       = 5 * time.Second // MemoServ refuses memos sent too quickly
	memoAgain       = 4 * time.Minute // then: try again after this
	memoTries       = 5
	memoOnConnect   = 30 * time.Second   // the bot has to log in to services first
	memoWithin      = 7 * 24 * time.Hour // no memos about older answers
	memoMax         = 280                // bytes; Atheme takes 300
	tagFresh        = 5 * time.Second    // how long an account tag is believed
	requestInvite   = 7                  // days the link is valid
	requestsShown   = 100                // decided ones in the list
	requestCooldown = 15 * time.Second   // per person
	requestQueue    = 10                 // waiting to be looked up, per network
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
	Networks []string `json:"networks"` // connected ones, or with channels set, "Net/#channel" it's in
	Channels bool     `json:"channels"` // !request only in some channels
}

func (m *Manager) botInfo(ctx context.Context) (*BotInfo, error) {
	b := &BotInfo{Name: m.cfg.Now().Requests.Account, Networks: []string{}, Channels: len(m.cfg.Now().Requests.Channels) > 0}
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
			places, everywhere := m.requestPlaces(n.cfg.Name)
			if n.connected && everywhere {
				b.Networks = append(b.Networks, n.cfg.Name)
			}
			for _, c := range places {
				if buf := n.buffers[fold(c)]; n.connected && buf != nil && buf.In {
					b.Networks = append(b.Networks, n.cfg.Name+"/"+c)
				}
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

	memoTurn  sync.Mutex // one memo at a time; taken before turn
	memoAt    time.Time  // the last one, under memoTurn
	memoTries map[int64]int
	memoNext  *time.Timer // the next deliverMemos, under n.mu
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
	word = strings.ToLower(word)
	if m.Command != "PRIVMSG" || word != requestCommand && word != checkCommand || m.Prefix == nil || m.Prefix.User == "" {
		return false
	}
	nick, uh := m.Prefix.Name, m.Prefix.User+"@"+m.Prefix.Host
	if bi := n.batches[m.Tags["batch"]]; bi != nil && bi.typ == "chathistory" {
		return false // from before, replayed
	}
	if old := time.Since(time.UnixMilli(msgTime(m))); old > time.Hour { // replayed without a batch; an hour, as clocks differ
		log.Printf("requests: ignored %s from %s on %s: it's %s old", word, nick, n.cfg.Name, old.Round(time.Minute))
		return false
	}
	key := uh + word // in private apart: the bot may send them to a channel
	if !n.isChannel(m.Param(0)) {
		key += " private"
	}
	places, everywhere := n.u.m.requestPlaces(n.cfg.Name)
	if word == requestCommand && !everywhere {
		here := func(c string) bool { return fold(c) == fold(m.Param(0)) }
		if len(places) == 0 || n.isChannel(m.Param(0)) && !slices.ContainsFunc(places, here) {
			return false
		}
	}
	if n.ignoredBy(nick, uh, m.Param(0)) != "" || n.rb.waiting >= requestQueue || time.Since(n.rb.last[key]) < requestCooldown {
		return false
	}
	if n.rb.last == nil || len(n.rb.last) > 1000 {
		n.rb.last = map[string]time.Time{}
	}
	n.rb.last[key] = time.Now()
	sent := time.UnixMilli(msgTime(m)) // may be long ago, if a bouncer replays it
	if sent.After(time.Now()) {
		sent = time.Now()
	}
	n.rb.waiting++
	ask := &asked{command: word, nick: nick, userhost: uh, message: oneLine(rest), at: sent}
	if n.caps["account-tag"] {
		ask.account = m.Tags["account"]
	}
	if n.isChannel(m.Param(0)) {
		ask.channel = m.Param(0)
	}
	ask.places, ask.nowhere = strings.Join(places, " or "), !everywhere && len(places) == 0
	go func() {
		n.rb.turn.Lock()
		defer n.rb.turn.Unlock()
		if err := n.requestFrom(ask); err != nil {
			log.Printf("requests: %s on %s: %v", nick, n.netName(), err)
			n.notice(nick, "Something went wrong here. Try again later, or ask an admin.")
		}
		n.mu.Lock()
		n.rb.waiting--
		n.mu.Unlock()
	}()
	return false
}

// requestPlaces are the channels for !request on a network; all: everywhere.
func (m *Manager) requestPlaces(network string) (channels []string, all bool) {
	list := m.cfg.Now().Requests.Channels
	for _, p := range list {
		if name, channel, ok := config.SplitPlace(p); ok && strings.EqualFold(name, network) {
			channels = append(channels, channel)
		}
	}
	return channels, len(list) == 0
}

// asked is one !request or !check.
type asked struct {
	command, nick, userhost, message string
	places                           string    // the only channels for !request, "" = everywhere
	nowhere                          bool      // no !request on this network
	channel                          string    // "" = in private
	account                          string    // from the account tag, "" = none
	at                               time.Time // when it was sent, by the server's clock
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
	account, here, _ = n.whoisAccount(nick)
	return account, here
}

func (n *NetConn) whoisAccount(nick string) (account string, here bool, userhost string) {
	registered := false
	here = n.lookup("WHOIS "+ircWord(nick), 20*time.Second, 0, func(m *irc.Message) (mine, done bool) {
		if fold(m.Param(1)) != fold(nick) {
			return false, false
		}
		switch m.Command {
		case "311": // <me> <nick> <user> <host> * :<real name>
			userhost = m.Param(2) + "@" + m.Param(3)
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
	if account == "" && here { // some networks hide it in WHOIS, but tell those in the same channel
		n.mu.Lock()
		if p := n.people[fold(nick)]; p != nil && n.caps["account-notify"] && n.caps["extended-join"] && n.sharesChannel(nick) {
			account = p.Account
		}
		n.mu.Unlock()
	}
	return account, here, userhost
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

// sharesChannel: the nick is in a channel with us. Caller holds n.mu.
func (n *NetConn) sharesChannel(nick string) bool {
	for _, b := range n.buffers {
		if b.Kind == "channel" && b.Users[fold(nick)] != nil {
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
		if lines, none := n.service(alias, "nickserv", "INFO "+ircWord(account), func(l string, first bool) bool { return !first || lineNames(l, account) }); !none {
			return strings.Join(lines, "\n")
		}
	}
	return ""
}

// service sends a command through a services alias and returns what the
// service says, without the lines that want refuses (first: none taken yet):
// late answers about somebody else. none: the network doesn't have that alias.
func (n *NetConn) service(alias, from, command string, want func(l string, first bool) bool) (lines []string, none bool) {
	n.lookup(alias+" "+command, 10*time.Second, 1500*time.Millisecond, func(m *irc.Message) (mine, done bool) {
		if m.Command == "421" && fold(m.Param(1)) == fold(alias) {
			none = true
			return true, true
		}
		if m.Command == "440" { // services are down
			return true, true
		}
		if (m.Command != "NOTICE" && m.Command != "PRIVMSG") || m.Prefix == nil || fold(m.Prefix.Name) != from || n.isChannel(m.Param(0)) {
			return false, false
		}
		l := strings.TrimSpace(stripFormatting(m.Trailing()))
		if !want(l, len(lines) == 0) {
			return false, false
		}
		if l != "" && len(lines) < 30 {
			lines = append(lines, l)
		}
		return true, false
	})
	return lines, none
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

// age is written like NickServ does: "10 years, 296 days ago".
func age(ms int64) string {
	if ms == 0 {
		return "registration date unknown"
	}
	d := max(0, int(time.Since(time.UnixMilli(ms)).Hours()/24))
	text := count(d%365, "day")
	if y := d / 365; y > 0 && d%365 == 0 {
		text = count(y, "year")
	} else if y > 0 {
		text = count(y, "year") + ", " + text
	}
	return "registered " + text + " ago"
}

// requestFrom answers one !request.
func (n *NetConn) requestFrom(q *asked) error {
	ctx, st, nick, check := context.Background(), n.u.m.store, q.nick, q.command == checkCommand
	where := ""
	if q.places != "" {
		where = " in " + q.places
	}
	if !check && q.channel == "" && where != "" {
		n.notice(nick, "Type "+requestCommand+where+" to ask for an account.")
		return nil
	}
	account, here := q.account, true
	if account == "" || time.Since(q.at) > tagFresh { // no tag, or somebody else may have the nick by now
		uh := ""
		account, here, uh = n.whoisAccount(nick)
		if account == "" && here && strings.EqualFold(uh, q.userhost) {
			account = q.account // WHOIS doesn't show accounts, but it's still the same person
		}
	}
	switch {
	case !here:
		n.notice(nick, "I couldn't check your services account. Try again in a minute.")
		return nil
	case account == "":
		n.notice(nick, "Log in to your services account on this network first, then type "+q.command+" again.")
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
				return n.answer(r, nick, q.command)
			}
			// the account was deleted since: the admins decide again
		case check || r.Block || r.ToldAt == 0 || time.Now().Before(n.u.m.askAgain(r)):
			return n.answer(r, nick, q.command)
		}
	}
	if check {
		text := "You have no request here."
		if !q.nowhere {
			text += " Type " + requestCommand + where + " to ask for an account."
		}
		n.notice(nick, text)
		return nil
	}
	info := n.accountInfo(account)
	r = &store.Request{Network: network, NetworkID: netID, Nick: nick, Userhost: q.userhost, Channel: q.channel, Account: account, Info: info, Registered: registeredAt(info, time.Now()), Message: q.message}
	if err := st.CreateRequest(ctx, r); err != nil {
		return err
	}
	n.notice(nick, "Your request was sent to the admins. You'll get the answer here; if you're away then, type "+checkCommand+" later.")
	who := r.Nick
	if fold(r.Account) != fold(r.Nick) {
		who += " (account " + r.Account + ")"
	}
	n.u.m.tellStaff(fmt.Sprintf("Request %d on %s: %s, %s. See Settings → Requests.", r.ID, r.Network, who, age(r.Registered)))
	n.u.m.requestsChanged()
	return nil
}

// askAgain is when someone who was denied can ask again.
func (m *Manager) askAgain(r *store.Request) time.Time {
	return time.UnixMilli(r.DecidedAt).Add(m.cfg.Now().Requests.AskAgain.Duration)
}

// span writes a time in its two largest units: "6 days, 23 hours".
func span(d time.Duration) string {
	units := []struct {
		name string
		d    time.Duration
	}{{"day", 24 * time.Hour}, {"hour", time.Hour}, {"minute", time.Minute}}
	for i, u := range units {
		if d < u.d {
			continue
		}
		text := count(int(d/u.d), u.name)
		if i+1 < len(units) {
			if n := int(d % u.d / units[i+1].d); n > 0 {
				text += ", " + count(n, units[i+1].name)
			}
		}
		return text
	}
	return "less than a minute"
}

func count(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// inTime says how long until t, for people: "in 6 days, 23 hours".
func inTime(t time.Time) string {
	d := time.Until(t)
	if d <= 0 {
		return "now"
	}
	return "in " + span((d + time.Minute - 1).Truncate(time.Minute)) // up, so it's never too early
}

// answer sends the decision to a nick that is known to be the right person.
// command is what they typed, "" when it's sent by itself.
func (n *NetConn) answer(r *store.Request, nick, command string) error {
	ctx, m := context.Background(), n.u.m
	if r.Status == store.RequestDenied {
		text := "Your request for an account was denied."
		if r.Block {
			text = "You have been banned from requesting accounts."
		} else if command != "" && r.ToldAt > 0 { // they know, so it mustn't look like a new one
			text = "Your last request was denied " + span(time.Since(time.UnixMilli(r.DecidedAt))) + " ago."
			if command == requestCommand {
				text = "You can't ask again yet: your" + strings.TrimPrefix(text, "Your")
			}
		}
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

// What became of a memo, when MemoServ didn't say. Its own words are shown as
// they are when they aren't known: they may be a "sent" in another language.
var (
	errNoMemoServ = i18n.T("this network has none")
	errMemoSilent = i18n.T("no answer")
	memoBusy      = regexp.MustCompile(`(?i)too many times|please wait|try again later|aguard[ae]\b`)
	memoOK        = regexp.MustCompile(`(?i)\b(sent to|enviad[oa])\b`)
)

// memoPending: nothing sent yet, or worth trying again.
func memoPending(memo string) bool {
	return memo == "" || memo == errMemoSilent || memoBusy.MatchString(memo)
}

// sendMemo leaves the answer with MemoServ for someone who isn't here. No
// invite link: memos are short, and stored by services. again: MemoServ wants
// us to wait, or is away. The caller holds rb.memoTurn and rb.turn.
func (n *NetConn) sendMemo(r *store.Request) (again bool, err error) {
	ctx, m := context.Background(), n.u.m
	n.mu.Lock()
	where := checkCommand + " in " + r.Channel
	if r.Channel == "" {
		where = "/msg " + n.cfg.Nick + " " + checkCommand
	}
	n.mu.Unlock()
	cut := false
	text := m.brandName() + " account request approved. Type " + where + " to get your link."
	if r.Status == store.RequestDenied {
		text = m.brandName() + " account request denied"
		if r.Block {
			text = "You have been banned from requesting " + m.brandName() + " accounts"
		}
		end := ""
		if !r.Block {
			end = " You can ask again " + inTime(m.askAgain(r)) + "."
		}
		reason, more := strings.TrimRight(r.Reason, "."), "… Type "+where+" to read it all."
		if reason != "" && len(text)+len(reason)+len(end)+3 > memoMax {
			cut = true
			reason = strings.TrimSpace(strings.ToValidUTF8(reason[:max(0, min(len(reason), memoMax-len(text)-len(end)-len(more)-2))], ""))
			end = more + end
		} else {
			end = "." + end
		}
		if reason != "" {
			text += ": " + reason
		}
		text += end
	}
	n.rb.memoAt = time.Now()
	result := errNoMemoServ
	for _, alias := range []string{"MS", "MEMOSERV"} {
		lines, none := n.service(alias, "memoserv", "SEND "+ircWord(r.Account)+" "+text, func(l string, _ bool) bool {
			return !memoOK.MatchString(l) || lineNames(l, r.Account)
		})
		if none {
			continue
		}
		result = strings.Join(lines, " ")
		if result == "" {
			result = errMemoSilent
		} else if memoOK.MatchString(result) {
			result = store.MemoSent
		}
		break
	}
	if err := m.store.RequestMemo(ctx, r.ID, result); err != nil {
		return false, err
	}
	if result != store.MemoSent {
		log.Printf("requests: memo to %s on %s: %s", r.Account, r.Network, result)
		return memoPending(result), nil
	}
	if r.Status == store.RequestDenied && !cut { // that was the answer; a link or the whole reason they still have to get
		return false, m.store.RequestTold(ctx, r.ID, 0)
	}
	return false, nil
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
	for _, p := range m.cfg.Now().Requests.StaffChannel {
		network, channel, _ := config.SplitPlace(p)
		if n := m.botNet(0, network); n != nil {
			n.send("PRIVMSG " + channel + " :" + text)
		}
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
		text := fmt.Sprintf("Request %d (%s on %s) was %s by %s.", r.ID, r.Nick, r.Network, r.Status, by)
		if r.Reason != "" {
			text += " Reason: " + r.Reason
		}
		m.tellStaff(text)
		n := m.botNet(r.NetworkID, r.Network)
		if n == nil {
			return
		}
		n.deliver(id)
		if m.cfg.Now().Requests.Memo {
			n.deliverMemo(id)
		}
	}()
	return nil
}

// deliver gives the answer to someone who's here.
func (n *NetConn) deliver(id int64) {
	ctx, m := context.Background(), n.u.m
	n.rb.turn.Lock()
	defer n.rb.turn.Unlock()
	r, err := m.store.Request(ctx, id)
	if err != nil {
		return // deleted meanwhile
	}
	for _, nick := range n.nicksOf(r) {
		if acct, here := n.accountOf(nick); here && acct != "" && fold(acct) == fold(r.Account) {
			// they may have typed !check meanwhile and have the answer
			if r, err = m.store.Request(ctx, id); err != nil || r.ToldAt > 0 {
				return
			}
			if err := n.answer(r, nick, ""); err != nil {
				log.Printf("requests: answer to %s: %v", nick, err)
			}
			m.requestsChanged()
			return
		}
	}
}

// deliverMemo sends the memo about a request, if one is still needed. It
// waits its turn without keeping anybody's !request waiting.
func (n *NetConn) deliverMemo(id int64) {
	m := n.u.m
	n.rb.memoTurn.Lock()
	defer n.rb.memoTurn.Unlock()
	if n.rb.memoTries[id] >= memoTries {
		return
	}
	needed := func() *store.Request {
		r, err := m.store.Request(context.Background(), id)
		if err != nil || r.Status == store.RequestOpen || r.ToldAt > 0 || !memoPending(r.Memo) || !m.cfg.Now().Requests.Memo {
			return nil
		}
		return r
	}
	if needed() == nil {
		return
	}
	time.Sleep(time.Until(n.rb.memoAt.Add(memoEvery)))
	n.rb.turn.Lock()
	defer n.rb.turn.Unlock()
	n.mu.Lock()
	connected := n.connected
	n.mu.Unlock()
	r := needed()
	if r == nil || !connected { // when it's back: see memosAfter
		return
	}
	if n.rb.memoTries == nil {
		n.rb.memoTries = map[int64]int{}
	}
	n.rb.memoTries[id]++
	again, err := n.sendMemo(r)
	if err != nil {
		log.Printf("requests: memo to %s: %v", r.Account, err)
	}
	if again {
		n.mu.Lock()
		n.memosAfter(memoAgain)
		n.mu.Unlock()
	}
	m.requestsChanged()
}

// memosAfter looks for memos that still have to be sent, after a while: when
// MemoServ asked to wait, and when the bot connects. Caller holds n.mu.
func (n *NetConn) memosAfter(d time.Duration) {
	if n.rb.memoNext != nil {
		n.rb.memoNext.Stop()
	}
	n.rb.memoNext = time.AfterFunc(d, func() {
		m := n.u.m
		if !m.cfg.Now().Requests.Memo || !n.u.isRequestBot() {
			return
		}
		list, err := m.store.UntoldRequests(context.Background(), time.Now().Add(-memoWithin))
		if err != nil {
			log.Printf("requests: %v", err)
			return
		}
		for _, r := range list {
			if memoPending(r.Memo) && m.botNet(r.NetworkID, r.Network) == n {
				n.deliver(r.ID) // they may be here now
				n.deliverMemo(r.ID)
			}
		}
	})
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

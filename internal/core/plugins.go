package core

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"loungechat/internal/i18n"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/irc.v4"
	"loungechat/internal/config"
	"loungechat/internal/store"
)

// Plugins, ZNC style: the admin installs them in config.toml with the
// scopes they may use; users opt in (Settings → Plugins). Each plugin is a
// separate process speaking JSON lines on stdin/stdout (docs/PLUGINS.md).
//
// What a plugin can never reach: passwords, client certificates, bind
// addresses, the database, other users' data, or users who haven't enabled
// it. Everything it sends goes through the same paths as the user's own
// input (paced send queue, no registration commands).

const pluginAPI = 1

var allScopes = []string{"events", "raw", "commands", "send", "print", "filter_in", "filter_out", "storage", "http"}

var pluginNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type PluginCommand struct {
	Name  string `json:"name"`
	Usage string `json:"usage,omitempty"`
	Help  string `json:"help,omitempty"`
}

type PluginSetting struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // text | password | bool | number | select | textarea
	Default any      `json:"default,omitempty"`
	Options []string `json:"options,omitempty"`
	Help    string   `json:"help,omitempty"`
}

type pluginReg struct {
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Scopes      []string        `json:"scopes"` // asked for
	Commands    []PluginCommand `json:"commands"`
	Settings    []PluginSetting `json:"settings"`
	HTTPPublic  bool            `json:"http_public"` // pages reachable without logging in
}

type pluginProc struct {
	m   *Manager
	cfg config.Plugin

	mu      sync.Mutex
	in      chan []byte // to the plugin's stdin
	reg     pluginReg
	granted map[string]bool
	running bool
	slowTil time.Time // filter_in skipped until then after a timeout
	global  bool      // config's global, overridden by the admin in the web UI
	pending map[string]chan map[string]json.RawMessage
	proc    *os.Process   // the running process, nil between runs
	out     io.Closer     // its stdout
	stop    chan struct{} // closed by shutdown: don't restart
	exited  chan struct{} // closed when supervise returns

	stopOnce sync.Once
	seq      atomic.Int64
	dropped  atomic.Int64
}

// ---------- process management ----------

func (m *Manager) startPlugins() { m.syncPlugins() }

// plugin returns a running (or starting) plugin by name, or nil.
func (m *Manager) plugin(name string) *pluginProc {
	m.plugMu.RLock()
	defer m.plugMu.RUnlock()
	return m.plugins[name]
}

// syncPlugins makes the running plugins match the config: new ones start,
// removed ones stop, and changed ones restart. Unchanged plugins keep
// running untouched. Users' opt-in, settings and storage are in the
// database under the plugin's name, so they're there again after a restart.
func (m *Manager) syncPlugins() (added, removed, restarted []string) {
	m.plugReload.Lock()
	defer m.plugReload.Unlock()
	globals, _ := m.store.PluginGlobals(context.Background())
	want := map[string]config.Plugin{}
	for _, c := range m.cfg.Now().Plugins {
		if !pluginNameRe.MatchString(c.Name) || len(c.Command) == 0 {
			log.Printf("plugin %q: needs a name (a-z, 0-9, _ -) and a command; skipped", c.Name)
			continue
		}
		if _, dup := want[c.Name]; dup {
			log.Printf("plugin %q: duplicate name; skipped", c.Name)
			continue
		}
		want[c.Name] = c
	}
	m.plugMu.Lock()
	old := m.plugins
	next := make(map[string]*pluginProc, len(want))
	var stop, start []*pluginProc
	for name, c := range want {
		if p := old[name]; p != nil {
			if reflect.DeepEqual(p.cfg, c) {
				next[name] = p
				continue
			}
			stop = append(stop, p)
			restarted = append(restarted, name)
		} else {
			added = append(added, name)
		}
		p := newPluginProc(m, c)
		if g, ok := globals[c.Name]; ok {
			p.global = g
		}
		next[name] = p
		start = append(start, p)
	}
	for name, p := range old {
		if _, ok := want[name]; !ok {
			stop = append(stop, p)
			removed = append(removed, name)
		}
	}
	m.plugins = next
	m.plugMu.Unlock()
	stopAll(stop) // the old copy is gone before the new one starts
	for _, p := range start {
		go p.supervise()
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(restarted)
	if old != nil && len(added)+len(removed)+len(restarted) > 0 {
		m.refreshPluginLists()
	}
	return added, removed, restarted
}

// StopPlugins stops every plugin (shutdown).
func (m *Manager) StopPlugins() {
	m.plugReload.Lock()
	defer m.plugReload.Unlock()
	m.plugMu.Lock()
	var all []*pluginProc
	for _, p := range m.plugins {
		all = append(all, p)
	}
	m.plugins = map[string]*pluginProc{}
	m.plugMu.Unlock()
	stopAll(all)
}

func stopAll(ps []*pluginProc) {
	var wg sync.WaitGroup
	for _, p := range ps {
		wg.Add(1)
		go func() { defer wg.Done(); p.shutdown(3 * time.Second) }()
	}
	wg.Wait()
}

// refreshPluginLists sends every user a fresh plugin list (open Settings
// panes and the command list follow).
func (m *Manager) refreshPluginLists() {
	m.mu.Lock()
	users := make([]*UserState, 0, len(m.users))
	for _, u := range m.users {
		users = append(users, u)
	}
	m.mu.Unlock()
	for _, u := range users {
		if ev := u.PluginList(); ev != nil {
			u.broadcast(*ev)
		}
	}
}

func newPluginProc(m *Manager, c config.Plugin) *pluginProc {
	return &pluginProc{m: m, cfg: c, global: c.Global, pending: map[string]chan map[string]json.RawMessage{},
		stop: make(chan struct{}), exited: make(chan struct{})}
}

func (p *pluginProc) stopped() bool {
	select {
	case <-p.stop:
		return true
	default:
		return false
	}
}

// shutdown stops the plugin for good: SIGTERM to its process group, then
// SIGKILL after grace, and waits for supervise to end.
func (p *pluginProc) shutdown(grace time.Duration) {
	p.stopOnce.Do(func() { close(p.stop) })
	p.mu.Lock()
	proc := p.proc
	p.mu.Unlock()
	if proc != nil {
		signalGroup(proc, false)
	}
	select {
	case <-p.exited:
		return
	case <-time.After(grace):
	}
	p.mu.Lock()
	proc, out := p.proc, p.out
	p.mu.Unlock()
	if proc != nil {
		signalGroup(proc, true)
	}
	if out != nil {
		out.Close() // a child that left the group can't keep us reading
	}
	select {
	case <-p.exited:
	case <-time.After(grace):
		p.logf("didn't stop in time")
	}
}

func (p *pluginProc) logf(format string, a ...any) {
	log.Printf("plugin %s: "+format, append([]any{p.cfg.Name}, a...)...)
}

func (p *pluginProc) supervise() {
	defer close(p.exited)
	backoff := time.Second
	for !p.stopped() {
		start := time.Now()
		err := p.run()
		p.mu.Lock()
		p.running, p.proc, p.out = false, nil, nil
		for id, ch := range p.pending {
			close(ch)
			delete(p.pending, id)
		}
		p.mu.Unlock()
		if p.stopped() {
			p.logf("stopped")
			return
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		p.logf("exited (%v); restarting in %s", err, backoff)
		select {
		case <-time.After(backoff):
		case <-p.stop:
			p.logf("stopped")
			return
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (p *pluginProc) run() error {
	cmd := exec.Command(p.cfg.Command[0], p.cfg.Command[1:]...)
	cmd.Dir = p.cfg.Dir
	// minimal environment: nothing of LoungeChat's own leaks in
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=C.UTF-8", "PYTHONUNBUFFERED=1"}
	for k, v := range p.cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	setProcGroup(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	in := make(chan []byte, 4096)
	p.mu.Lock()
	p.proc, p.out = cmd.Process, stdout
	p.in, p.running = in, true
	p.granted = map[string]bool{}
	p.reg = pluginReg{}
	p.mu.Unlock()
	if p.stopped() { // shutdown came while starting
		signalGroup(cmd.Process, true)
	}
	// Wait closes stdout when the plugin exits, so a child it left behind
	// holding stdout open doesn't keep us reading (and it gets killed below)
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	done := make(chan struct{})
	go func() { // writer
		w := bufio.NewWriter(stdin)
		for {
			select {
			case b := <-in:
				w.Write(b)
				w.WriteByte('\n')
				if len(in) == 0 && w.Flush() != nil {
					signalGroup(cmd.Process, true)
					return
				}
			case <-done:
				stdin.Close()
				return
			}
		}
	}()
	go func() { // stderr -> log
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			p.logf("%s", sc.Text())
		}
	}()
	p.write(map[string]any{"type": "hello", "api": pluginAPI, "name": p.cfg.Name, "config": p.cfg.Config, "scopes": p.cfg.Scopes})
	r := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, err := readLimited(r, 1<<20)
		if err != nil {
			close(done)
			signalGroup(cmd.Process, true)
			<-waited
			return err
		}
		p.dispatch(line)
	}
}

// readLimited reads one line, discarding lines longer than max.
func readLimited(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		if len(buf)+len(chunk) <= max {
			buf = append(buf, chunk...)
		} else {
			buf = buf[:0:0]
			max = -1 // poisoned: drop the rest
		}
		if !isPrefix {
			if max < 0 {
				return []byte("{}"), nil
			}
			return buf, nil
		}
	}
}

// write queues a message for the plugin (dropped if it can't keep up).
func (p *pluginProc) write(v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	p.mu.Lock()
	in, ok := p.in, p.running
	p.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case in <- b:
		return true
	default:
		if p.dropped.Add(1)%100 == 1 {
			p.logf("not reading its input fast enough; dropping messages")
		}
		return false
	}
}

// call sends a request and waits for {"type":"reply","id":…}.
func (p *pluginProc) call(v map[string]any, timeout time.Duration) (map[string]json.RawMessage, error) {
	id := strconv.FormatInt(p.seq.Add(1), 36)
	v["id"] = id
	ch := make(chan map[string]json.RawMessage, 1)
	p.mu.Lock()
	p.pending[id] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}()
	if !p.write(v) {
		return nil, errors.New(i18n.T("plugin not running"))
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errors.New(i18n.T("plugin exited"))
		}
		if e := jsonStr(r["error"]); e != "" {
			return r, errors.New(e)
		}
		return r, nil
	case <-time.After(timeout):
		return nil, errors.New(i18n.T("plugin timed out"))
	}
}

func jsonStr(r json.RawMessage) string {
	var s string
	json.Unmarshal(r, &s)
	return s
}

func (p *pluginProc) has(scope string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running && p.granted[scope]
}

// ---------- per-user opt-in ----------

// pluginState returns the user's enabled flag and settings for a plugin.
func (u *UserState) pluginState(name string) (bool, map[string]any) {
	u.mu.Lock()
	if u.pluginRows == nil {
		rows, err := u.m.store.PluginUsers(context.Background(), u.User.ID)
		if err != nil {
			rows = map[string]store.PluginUser{}
		}
		u.pluginRows = rows
	}
	row, touched := u.pluginRows[name]
	u.mu.Unlock()
	p := u.m.plugin(name)
	if p == nil {
		return false, nil
	}
	p.mu.Lock()
	global := p.global
	p.mu.Unlock()
	enabled := global || row.Enabled || (!touched && p.cfg.DefaultOn)
	settings := map[string]any{}
	json.Unmarshal([]byte(row.Settings), &settings)
	p.mu.Lock()
	for _, s := range p.reg.Settings {
		if _, ok := settings[s.Key]; !ok && s.Default != nil {
			settings[s.Key] = s.Default
		}
	}
	p.mu.Unlock()
	return enabled, settings
}

// activePlugins lists the user's enabled plugins holding a scope.
// pluginNets returns the networks a plugin may act on for this user
// (nil = all of them).
func (u *UserState) pluginNets(name string) map[int64]bool {
	u.mu.Lock()
	rows := u.pluginRows
	u.mu.Unlock()
	if rows == nil { // never treat "not loaded" as "unrestricted"
		r, err := u.m.store.PluginUsers(context.Background(), u.User.ID)
		if err != nil {
			return map[int64]bool{} // fail closed
		}
		u.mu.Lock()
		u.pluginRows = r
		u.mu.Unlock()
		rows = r
	}
	row := rows[name]
	if row.Networks == "" {
		return nil
	}
	out := map[int64]bool{}
	for _, f := range strings.Split(row.Networks, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64); err == nil {
			out[id] = true
		}
	}
	return out
}

// pluginOn reports whether a plugin is on for this user on network n.
func (u *UserState) pluginOn(name string, n *NetConn) bool {
	if on, _ := u.pluginState(name); !on {
		return false
	}
	nets := u.pluginNets(name)
	return nets == nil || (n != nil && nets[n.cfg.ID])
}

// activePluginsOn is activePlugins limited to the plugins allowed on n.
func (u *UserState) activePluginsOn(n *NetConn, scope string) []*pluginProc {
	var out []*pluginProc
	for _, p := range u.activePlugins(scope) {
		if nets := u.pluginNets(p.cfg.Name); nets == nil || nets[n.cfg.ID] {
			out = append(out, p)
		}
	}
	return out
}

func (u *UserState) activePlugins(scope string) []*pluginProc {
	var out []*pluginProc
	for _, name := range u.m.pluginNames() {
		p := u.m.plugin(name)
		if p == nil || !p.has(scope) {
			continue
		}
		if on, _ := u.pluginState(name); on {
			out = append(out, p)
		}
	}
	return out
}

func (m *Manager) pluginNames() []string {
	m.plugMu.RLock()
	defer m.plugMu.RUnlock()
	names := make([]string, 0, len(m.plugins))
	for n := range m.plugins {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// userByName finds a loaded user.
func (m *Manager) userByName(name string) *UserState {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if strings.EqualFold(u.User.Username, name) {
			return u
		}
	}
	return nil
}

// ---------- what plugins see ----------

func netJSON(n *NetConn) map[string]any {
	return map[string]any{"id": n.cfg.ID, "name": n.cfg.Name, "nick": n.nick}
}

func bufJSON(b *bufState) map[string]any {
	if b == nil {
		return nil
	}
	return map[string]any{"id": b.ID, "name": b.Name, "kind": b.Kind}
}

// pluginLine sends a stored line to the user's "events" plugins.
// Caller holds n.mu.
func (n *NetConn) pluginLine(b *bufState, m *store.Message) {
	if m.Type == "plugin" || m.Ignored != "" || m.Type == "blocked" {
		return
	}
	for _, p := range n.u.activePluginsOn(n, "events") {
		p.write(map[string]any{"type": "event", "event": "line", "user": n.u.User.Username,
			"network": netJSON(n), "buffer": bufJSON(b), "msg": lineMsg(m)})
	}
}

// lineMsg is a line as plugins get it: a join's account and real name (see
// joinText) have fields of their own, its text is the user@host.
func lineMsg(m *store.Message) any {
	f := strings.SplitN(m.Text, "\x1f", 3)
	if m.Type != "join" || len(f) < 3 {
		return m
	}
	c := *m
	c.Text = f[0]
	return struct {
		*store.Message
		Account  string `json:"account,omitempty"`
		Realname string `json:"realname,omitempty"`
	}{&c, f[1], f[2]}
}

// pluginRaw sends a raw upstream line to "raw" plugins. Caller holds n.mu.
func (n *NetConn) pluginRaw(m *irc.Message) {
	if n.dropDown {
		return // ignored sender / blocked PM: hidden from plugins too
	}
	ps := n.u.activePluginsOn(n, "raw")
	if len(ps) == 0 {
		return
	}
	for _, l := range n.singleLines(m) {
		line := l.String()
		for _, p := range ps {
			p.write(map[string]any{"type": "event", "event": "raw", "user": n.u.User.Username, "network": netJSON(n), "line": line})
		}
	}
}

// pluginStatus tells "events" plugins about connects/disconnects.
func (n *NetConn) pluginStatus(connected bool, nj map[string]any) {
	ev := "disconnected"
	if connected {
		ev = "connected"
	}
	for _, p := range n.u.activePluginsOn(n, "events") {
		p.write(map[string]any{"type": "event", "event": ev, "user": n.u.User.Username, "network": nj})
	}
}

// filterIn lets "filter_in" plugins rewrite or drop an incoming chat line.
// Caller holds n.mu, so the wait is short.
func (n *NetConn) filterIn(m *irc.Message, target string) (drop bool) {
	if m.Command != "PRIVMSG" && m.Command != "NOTICE" || len(m.Params) < 2 {
		return false
	}
	ps := n.u.activePluginsOn(n, "filter_in")
	if len(ps) == 0 {
		return false
	}
	from := ""
	if m.Prefix != nil {
		from = m.Prefix.String()
	}
	deadline := time.Now().Add(400 * time.Millisecond) // for all filters of one line
	for _, p := range ps {
		p.mu.Lock()
		slow := time.Now().Before(p.slowTil)
		p.mu.Unlock()
		left := time.Until(deadline)
		if slow || left <= 0 {
			continue
		}
		r, err := p.call(map[string]any{"type": "filter_in", "user": n.u.User.Username, "network": netJSON(n),
			"target": target, "from": from, "command": m.Command, "text": m.Trailing(), "tags": m.Tags}, min(left, 300*time.Millisecond))
		if err != nil && err.Error() == "plugin timed out" {
			p.mu.Lock()
			p.slowTil = time.Now().Add(time.Minute)
			p.mu.Unlock()
			p.logf("filter_in timed out; skipping its filter for a minute")
		}
		if err != nil || r == nil {
			continue
		}
		if string(r["drop"]) == "true" {
			return true
		}
		if t, ok := r["text"]; ok {
			if s := jsonStr(t); s != "" {
				if n.multiNow != nil { // may have line breaks
					ls := strings.Split(s, "\n")
					for i := range ls {
						ls[i] = cleanLine(ls[i])
					}
					s = strings.Trim(strings.Join(ls, "\n"), "\n")
				} else {
					s = cleanLine(s)
				}
				m.Params[len(m.Params)-1] = s
			}
		}
	}
	return false
}

// filterOut lets "filter_out" plugins rewrite or drop text the user sends.
func (u *UserState) filterOut(n *NetConn, target, text string) (string, bool) {
	for _, p := range u.activePluginsOn(n, "filter_out") {
		r, err := p.call(map[string]any{"type": "filter_out", "user": u.User.Username, "network": netJSON(n),
			"target": target, "text": text}, 2*time.Second)
		if err != nil || r == nil {
			continue
		}
		if string(r["drop"]) == "true" {
			return "", true
		}
		if t, ok := r["text"]; ok {
			if s := jsonStr(t); s != "" {
				text = cleanLine(s)
			}
		}
	}
	return text, false
}

// pluginCommand runs /cmd if an enabled plugin registered it.
func (n *NetConn) pluginCommand(b *bufState, cmd, args string) (bool, error) {
	for _, p := range n.u.activePluginsOn(n, "commands") {
		p.mu.Lock()
		found := false
		for _, c := range p.reg.Commands {
			if strings.EqualFold(c.Name, cmd) {
				found = true
			}
		}
		p.mu.Unlock()
		if !found {
			continue
		}
		n.mu.Lock()
		bj := bufJSON(b)
		nj := netJSON(n)
		n.mu.Unlock()
		_, err := p.call(map[string]any{"type": "command", "user": n.u.User.Username, "network": nj,
			"buffer": bj, "command": strings.ToLower(cmd), "args": args}, 10*time.Second)
		return true, err
	}
	return false, nil
}

func cleanLine(s string) string {
	s = strings.NewReplacer("\r", "", "\n", " ", "\x00", "").Replace(s)
	if len(s) > 4096 {
		s = s[:4096]
	}
	return s
}

// ---------- what plugins can do ----------

// blocked upstream commands: registration, connection control, anything
// that would leak or break the session.
var pluginBlocked = map[string]bool{"PASS": true, "USER": true, "CAP": true, "AUTHENTICATE": true,
	"QUIT": true, "WEBIRC": true, "SERVER": true, "PONG": true, "PING": true, "OPER": true}

type pluginMsg struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	User    string          `json:"user"`
	Network int64           `json:"network"`
	Buffer  int64           `json:"buffer"`
	Target  string          `json:"target"`
	Line    string          `json:"line"`
	Text    string          `json:"text"`
	Action  bool            `json:"action"`
	Key     string          `json:"key"`
	Value   *string         `json:"value"`
	Prefix  string          `json:"prefix"`
	Reg     json.RawMessage `json:"-"`
}

func (p *pluginProc) dispatch(line []byte) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(line, &raw) != nil {
		return
	}
	typ := jsonStr(raw["type"])
	if typ == "reply" {
		id := jsonStr(raw["id"])
		p.mu.Lock()
		ch := p.pending[id]
		p.mu.Unlock()
		if ch != nil {
			select {
			case ch <- raw:
			default:
			}
		}
		return
	}
	if typ == "register" {
		p.register(line)
		return
	}
	var msg pluginMsg
	json.Unmarshal(line, &msg)
	// actions run on their own goroutine: one may wait for a network lock
	// while a filter on that network waits for this plugin's reply
	go func() {
		res, err := p.act(&msg)
		if msg.ID == "" {
			if err != nil {
				p.write(map[string]any{"type": "error", "error": err.Error(), "for": msg.Type})
			}
			return
		}
		out := map[string]any{"type": "result", "id": msg.ID}
		for k, v := range res {
			out[k] = v
		}
		if err != nil {
			out["error"] = err.Error()
		}
		p.write(out)
	}()
}

func (p *pluginProc) register(line []byte) {
	var reg pluginReg
	if err := json.Unmarshal(line, &reg); err != nil {
		p.logf("bad register: %v", err)
		return
	}
	adminOK := map[string]bool{}
	for _, s := range p.cfg.Scopes {
		adminOK[s] = true
	}
	granted := map[string]bool{}
	var refused []string
	for _, s := range reg.Scopes {
		if adminOK[s] {
			granted[s] = true
		} else {
			refused = append(refused, s)
		}
	}
	var cmds []PluginCommand
	for _, c := range reg.Commands {
		c.Name = strings.ToLower(strings.TrimPrefix(c.Name, "/"))
		if pluginNameRe.MatchString(c.Name) {
			cmds = append(cmds, c)
		}
	}
	reg.Commands = cmds
	p.mu.Lock()
	p.reg, p.granted = reg, granted
	p.mu.Unlock()
	var g []string
	for s := range granted {
		g = append(g, s)
	}
	sort.Strings(g)
	p.logf("registered %s (scopes: %s)", reg.Version, strings.Join(g, " "))
	if len(refused) > 0 {
		p.logf("scopes not granted by the admin: %s", strings.Join(refused, " "))
	}
	p.write(map[string]any{"type": "registered", "scopes": g, "refused": refused})
}

// act performs one plugin request on behalf of a user who enabled it.
func (p *pluginProc) act(msg *pluginMsg) (map[string]any, error) {
	if msg.Type == "log" {
		p.logf("%s", cleanLine(msg.Text))
		return nil, nil
	}
	if msg.Type == "users" { // who enabled me (names only)
		var names []string
		p.m.mu.Lock()
		users := make([]*UserState, 0, len(p.m.users))
		for _, u := range p.m.users {
			users = append(users, u)
		}
		p.m.mu.Unlock()
		for _, u := range users {
			if on, _ := u.pluginState(p.cfg.Name); on {
				names = append(names, u.User.Username)
			}
		}
		sort.Strings(names)
		return map[string]any{"users": names}, nil
	}
	u := p.m.userByName(msg.User)
	if u == nil {
		return nil, errors.New(i18n.T("unknown user"))
	}
	on, settings := u.pluginState(p.cfg.Name)
	if !on {
		return nil, errors.New(i18n.T("plugin not enabled by this user"))
	}
	need := map[string]string{"send": "send", "say": "send", "print": "print", "state": "events",
		"kv_get": "storage", "kv_set": "storage", "kv_delete": "storage", "kv_keys": "storage", "settings": ""}
	scope, known := need[msg.Type]
	if !known {
		return nil, fmt.Errorf("unknown request %q", msg.Type)
	}
	if scope != "" && !p.has(scope) {
		return nil, fmt.Errorf("scope %q not granted", scope)
	}
	ctx := context.Background()
	switch msg.Type {
	case "settings":
		return map[string]any{"settings": settings}, nil
	case "state":
		return map[string]any{"networks": u.pluginState2(p.cfg.Name)}, nil
	case "send":
		n := u.net(msg.Network)
		if n == nil || !u.pluginOn(p.cfg.Name, n) {
			return nil, errors.New(i18n.T("no such network"))
		}
		m, err := irc.ParseMessage(cleanLine(msg.Line))
		if err != nil {
			return nil, errors.New(i18n.T("bad IRC line"))
		}
		if pluginBlocked[strings.ToUpper(m.Command)] {
			return nil, fmt.Errorf("%s isn't allowed", m.Command)
		}
		m.Prefix = nil
		return nil, n.send(m.String())
	case "say":
		n, b := u.findBuffer(msg.Buffer)
		if b == nil || b.Kind == "server" || !u.pluginOn(p.cfg.Name, n) {
			return nil, errors.New(i18n.T("no such channel or query"))
		}
		typ, verb := "message", "PRIVMSG"
		if msg.Action {
			typ = "action"
		}
		return nil, n.say(b, b.Name, verb, typ, cleanLine(msg.Text))
	case "print":
		n, b := u.findBuffer(msg.Buffer)
		if b == nil {
			n = u.net(msg.Network)
			if n == nil {
				return nil, errors.New(i18n.T("no such buffer or network"))
			}
		}
		if !u.pluginOn(p.cfg.Name, n) {
			return nil, errors.New(i18n.T("no such buffer or network"))
		}
		if !u.printAllowed(p.cfg.Name) {
			return nil, errors.New(i18n.T("slow down"))
		}
		n.mu.Lock()
		if b == nil {
			b = n.buffers["*"]
		}
		n.addMsg(b, &store.Message{Type: "plugin", Nick: p.cfg.Name, Text: cleanLine(msg.Text)})
		n.mu.Unlock()
		return nil, nil
	case "kv_get":
		v, found, err := p.m.store.PluginKVGet(ctx, u.User.ID, p.cfg.Name, msg.Key)
		return map[string]any{"value": v, "found": found}, err
	case "kv_set":
		if msg.Key == "" || len(msg.Key) > 200 || msg.Value == nil {
			return nil, errors.New(i18n.T("need key (≤200 bytes) and value"))
		}
		if int64(len(*msg.Value))+p.m.store.PluginKVSize(ctx, u.User.ID, p.cfg.Name) > 5<<20 {
			return nil, errors.New(i18n.T("storage quota (5 MiB per user) exceeded"))
		}
		return nil, p.m.store.PluginKVSet(ctx, u.User.ID, p.cfg.Name, msg.Key, *msg.Value)
	case "kv_delete":
		return nil, p.m.store.PluginKVDelete(ctx, u.User.ID, p.cfg.Name, msg.Key)
	case "kv_keys":
		keys, err := p.m.store.PluginKVKeys(ctx, u.User.ID, p.cfg.Name, msg.Prefix)
		return map[string]any{"keys": keys}, err
	}
	return nil, nil
}

// pluginState2 is the user's networks and buffers as plugins see them.
func (u *UserState) pluginState2(plugin string) []map[string]any {
	var out []map[string]any
	nets := u.pluginNets(plugin)
	for _, n := range u.netList() {
		if nets != nil && !nets[n.cfg.ID] {
			continue
		}
		n.mu.Lock()
		nj := netJSON(n)
		nj["connected"] = n.connected
		var bufs []map[string]any
		for _, b := range n.buffers {
			bj := bufJSON(b)
			bj["joined"] = b.Joined
			if b.Kind == "channel" {
				bj["topic"] = b.Topic
				var users []string
				for _, cu := range b.Users {
					users = append(users, cu.Prefix+cu.Nick)
				}
				sort.Strings(users)
				bj["users"] = users
			}
			bufs = append(bufs, bj)
		}
		n.mu.Unlock()
		sort.Slice(bufs, func(i, j int) bool { return bufs[i]["name"].(string) < bufs[j]["name"].(string) })
		nj["buffers"] = bufs
		out = append(out, nj)
	}
	return out
}

// printAllowed rate-limits print to 20 lines per 10 s per plugin and user.
func (u *UserState) printAllowed(plugin string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.printLog == nil {
		u.printLog = map[string][]time.Time{}
	}
	cut := time.Now().Add(-10 * time.Second)
	l := u.printLog[plugin][:0]
	for _, t := range u.printLog[plugin] {
		if t.After(cut) {
			l = append(l, t)
		}
	}
	if len(l) >= 20 {
		u.printLog[plugin] = l
		return false
	}
	u.printLog[plugin] = append(l, time.Now())
	return true
}

// ---------- settings UI ----------

type PluginInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Running     bool            `json:"running"`
	Scopes      []string        `json:"scopes"`
	Commands    []PluginCommand `json:"commands"`
	Settings    []PluginSetting `json:"settings"`
	Values      map[string]any  `json:"values"`
	Enabled     bool            `json:"enabled"`
	Global      bool            `json:"global"`
	HTTP        bool            `json:"http"`
	Networks    []int64         `json:"networks"` // empty = all networks
}

func (u *UserState) PluginList() *Event {
	out := []PluginInfo{}
	for _, name := range u.m.pluginNames() {
		p := u.m.plugin(name)
		if p == nil { // removed meanwhile
			continue
		}
		on, vals := u.pluginState(name)
		p.mu.Lock()
		info := PluginInfo{Name: name, Description: p.reg.Description, Version: p.reg.Version, Running: p.running,
			Commands: p.reg.Commands, Settings: p.reg.Settings, Enabled: on, Global: p.global, HTTP: p.granted["http"]}
		for s := range p.granted {
			info.Scopes = append(info.Scopes, s)
		}
		for _, s := range p.reg.Settings {
			if s.Type == "password" {
				if v, _ := vals[s.Key].(string); v != "" {
					vals[s.Key] = "\x00set" // never sent back; "" keeps it
				}
			}
		}
		p.mu.Unlock()
		sort.Strings(info.Scopes)
		info.Values = vals
		info.Networks = []int64{}
		for id := range u.pluginNets(name) {
			info.Networks = append(info.Networks, id)
		}
		sort.Slice(info.Networks, func(i, j int) bool { return info.Networks[i] < info.Networks[j] })
		out = append(out, info)
	}
	return &Event{Type: "plugin_list", Plugins: out}
}

// SetPlugin stores a user's opt-in and settings and tells the plugin.
func (u *UserState) SetPlugin(name string, enabled bool, settings map[string]any, networks []int64) error {
	p := u.m.plugin(name)
	if p == nil {
		return errors.New(i18n.T("no such plugin"))
	}
	_, old := u.pluginState(name)
	u.mu.Lock()
	row, touched := u.pluginRows[name]
	u.mu.Unlock()
	p.mu.Lock()
	global, registered := p.global, len(p.reg.Settings) > 0
	if global {
		// saving settings of a Global plugin isn't an opt-in: keep the
		// user's own choice for when it goes back to per user
		enabled = touched && row.Enabled
	}
	clean := map[string]any{}
	if !registered && touched {
		// not running / not registered yet: we don't know its settings,
		// keep what's stored instead of wiping it
		json.Unmarshal([]byte(row.Settings), &clean)
	}
	for _, s := range p.reg.Settings {
		v, ok := settings[s.Key]
		if !ok {
			v = old[s.Key]
		}
		if s.Type == "password" {
			if str, _ := v.(string); str == "" || str == "\x00set" {
				v = old[s.Key]
			}
		}
		if str, ok := v.(string); ok && len(str) > 8192 {
			v = str[:8192]
		}
		if v != nil {
			clean[s.Key] = v
		}
	}
	p.mu.Unlock()
	b, _ := json.Marshal(clean)
	// only this user's own networks; none listed = all
	var ids []string
	for _, id := range networks {
		if u.net(id) != nil {
			ids = append(ids, strconv.FormatInt(id, 10))
		}
	}
	if len(networks) > 0 && len(ids) == 0 {
		return errors.New(i18n.T("none of those networks exist any more"))
	}
	nets := strings.Join(ids, ",")
	if networks == nil && touched {
		nets = row.Networks // not part of this request: keep it
	}
	if err := u.m.store.SetPluginUser(context.Background(), u.User.ID, store.PluginUser{Plugin: name, Enabled: enabled, Settings: string(b), Networks: nets}); err != nil {
		return err
	}
	u.mu.Lock()
	u.pluginRows = nil
	u.mu.Unlock()
	ev := "user_disabled"
	if enabled || global {
		ev = "user_enabled"
	}
	p.write(map[string]any{"type": "event", "event": ev, "user": u.User.Username, "settings": clean})
	return nil
}

// ---------- HTTP pages ----------

type PluginHTTPResponse struct {
	Status      int
	ContentType string
	Cache       string
	Location    string
	Body        []byte
}

// PluginHTTP forwards a request to a plugin's pages. u may be nil (public).
func (m *Manager) PluginHTTP(name string, u *UserState, method, path, query string, body []byte) (*PluginHTTPResponse, error) {
	p := m.plugin(name)
	if p == nil || !p.has("http") {
		return nil, errors.New(i18n.T("not found"))
	}
	p.mu.Lock()
	public := p.reg.HTTPPublic
	p.mu.Unlock()
	user := ""
	if u != nil {
		if on, _ := u.pluginState(name); on {
			user = u.User.Username
		}
	}
	if user == "" && !public {
		return nil, errors.New(i18n.T("forbidden"))
	}
	r, err := p.call(map[string]any{"type": "http", "user": user, "method": method, "path": "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"),
		"query": query, "body": string(body)}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	resp := &PluginHTTPResponse{Status: 200, ContentType: "text/html; charset=utf-8"}
	json.Unmarshal(r["status"], &resp.Status)
	if ct := jsonStr(r["content_type"]); ct != "" {
		resp.ContentType = ct
	}
	resp.Cache = jsonStr(r["cache_control"])
	resp.Location = jsonStr(r["location"])
	resp.Body = []byte(jsonStr(r["body"]))
	if len(resp.Body) > 8<<20 {
		resp.Body = resp.Body[:8<<20]
	}
	return resp, nil
}

// SetPluginGlobal switches a plugin between Global (on for everyone) and
// per user. Admin only; checked by the caller.
func (m *Manager) SetPluginGlobal(name string, global bool) error {
	p := m.plugin(name)
	if p == nil {
		return errors.New(i18n.T("no such plugin"))
	}
	if err := m.store.SetPluginGlobal(context.Background(), name, global); err != nil {
		return err
	}
	m.mu.Lock()
	users := make([]*UserState, 0, len(m.users))
	for _, u := range m.users {
		users = append(users, u)
	}
	m.mu.Unlock()
	before := map[*UserState]bool{}
	for _, u := range users {
		before[u], _ = u.pluginState(name)
	}
	p.mu.Lock()
	p.global = global
	p.mu.Unlock()
	for _, u := range users {
		now, settings := u.pluginState(name)
		if now != before[u] {
			ev := "user_disabled"
			if now {
				ev = "user_enabled"
			}
			p.write(map[string]any{"type": "event", "event": ev, "user": u.User.Username, "settings": settings})
		}
		if ev := u.PluginList(); ev != nil {
			u.broadcast(*ev) // open Settings panes refresh
		}
	}
	p.logf("set to %s by an admin", map[bool]string{true: "global", false: "per user"}[global])
	return nil
}

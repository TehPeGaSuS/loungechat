package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/irc.v4"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

type parityStep struct {
	Name string   `json:"name"`
	Line string   `json:"line"`
	Out  []string `json:"out"`
}

type queueWriter chan string

func (q queueWriter) Read([]byte) (int, error) { select {} }
func (q queueWriter) Write(p []byte) (int, error) {
	q <- strings.TrimRight(string(p), "\r\n")
	return len(p), nil
}

// TestParity: what accounts show for testdata/parity.txt. Guests run the same
// file in web/test/parity.mjs, so a change made on one side only is noticed.
func TestParity(t *testing.T) {
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.UTC
	data, err := os.ReadFile("testdata/parity.txt")
	if err != nil {
		t.Fatal(err)
	}
	var steps, want []parityStep
	var r *parityRig
	var skip bool
	for i, l := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(l, "== "):
			f := strings.Split(l[3:], " +")
			r = newParityRig(t, f[0], f[1:])
		case strings.HasPrefix(l, "~ "):
			r.tab = l[2:]
		case strings.HasPrefix(l, "> "), strings.HasPrefix(l, "< "):
			steps = append(steps, parityStep{r.name, l, r.step(t, l)})
			want = append(want, parityStep{Name: fmt.Sprintf("line %d (%s)", i+1, r.name), Line: l})
		case strings.HasPrefix(l, "    "), strings.HasPrefix(l, "  A "):
			want[len(want)-1].Out = append(want[len(want)-1].Out, l[4:])
		}
	}
	if out := os.Getenv("PARITY_OUT"); out != "" { // "npm run parity -- --update"
		b, _ := json.Marshal(steps)
		if err := os.WriteFile(out, b, 0o644); err != nil {
			t.Fatal(err)
		}
		skip = true
	}
	for i, w := range want {
		got := slices.Clone(steps[i].Out)
		slices.Sort(got) // A lines come after the common ones
		slices.Sort(w.Out)
		if !skip && !slices.Equal(got, w.Out) {
			t.Errorf("parity.txt %s: %s\n got:  %s\n want: %s\nIf it's meant to change: npm run parity -- --update (in web/)",
				w.Name, w.Line, strings.Join(got, "\n       "), strings.Join(w.Out, "\n       "))
		}
	}
}

type parityRig struct {
	name, tab, label string
	n                *NetConn
	c                *Client
	sent             queueWriter
	seen             map[string]string // the last state shown, to leave out repeats
}

func newParityRig(t *testing.T, name string, caps []string) *parityRig {
	ctx := context.Background()
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), &config.Config{})
	uid, err := m.store.CreateUser(ctx, "tester", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &store.Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697, Nick: "me"}
	if err := m.store.CreateNetwork(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	r := &parityRig{name: name, tab: "#c", n: u.net(cfg.ID), sent: make(queueWriter, 100), seen: map[string]string{}}
	r.c = u.Attach("192.0.2.1")
	n := r.n
	n.mu.Lock()
	n.nick, n.connected, n.outq, n.conn = "me", true, r.sent, irc.NewConn(r.sent)
	n.caps = map[string]bool{}
	for _, c := range caps {
		n.caps[c] = true
	}
	n.serverCaps = slices.Clone(caps)
	n.batches, n.hosts, n.whoisTo, n.pmReplied = map[string]*batchInfo{}, map[string]string{}, map[string]whoisReq{}, map[string]bool{}
	n.gapAsked, n.remoteDone, n.olderPending = map[*bufState]bool{}, map[*bufState]bool{}, map[string]bool{}
	n.done = make(chan struct{}) // as when connected: new tabs are announced
	n.getBuffer("*", "server")
	n.mu.Unlock()
	for _, l := range []string{":s 005 me CHANTYPES=# PREFIX=(ov)@+ :are supported", ":me!u@h JOIN #c", ":s 353 me = #c :@bob me alice", ":s 366 me #c :End"} {
		r.step(t, "< "+l)
	}
	return r
}

func (r *parityRig) step(t *testing.T, l string) []string {
	var out []string
	text := strings.NewReplacer("{label}", r.label, `\x01`, "\x01").Replace(l[2:])
	if l[0] == '<' {
		m, err := irc.ParseMessage(text)
		if err == nil {
			r.n.handle(m)
		}
	} else {
		r.n.mu.Lock()
		b := r.n.buffers[fold(r.tab)]
		r.n.mu.Unlock()
		if err := r.n.u.Input(b.ID, text, ""); err != nil {
			out = append(out, "error "+err.Error())
		}
	}
	for len(r.sent) > 0 {
		s := <-r.sent
		if tags, rest, ok := strings.Cut(s, " "); ok && strings.HasPrefix(tags, "@label=") {
			r.label, s = tags[7:], rest
		}
		out = append(out, "-> "+s)
	}
	names := map[int64]string{}
	r.n.mu.Lock()
	for id, b := range r.n.byID {
		names[id] = b.Name
		if b.Kind == "server" {
			names[id] = "*"
		}
	}
	r.n.mu.Unlock()
	state := func(k, v string) {
		if old, ok := r.seen[k]; old != v || !ok && strings.HasPrefix(k, "tab ") {
			r.seen[k] = v
			out = append(out, strings.TrimSpace(k+" "+v))
		}
	}
	for {
		var e Event
		select {
		case e = <-r.c.C:
		case <-time.After(3 * time.Millisecond): // some events come from goroutines
			slices.Sort(out)
			for i := range out {
				out[i] = strings.ReplaceAll(out[i], "\x01", `\x01`)
				out[i] = strings.ReplaceAll(out[i], "\x1f", `\x1f`)
			}
			return out
		}
		tab := names[e.BufferID]
		switch e.Type {
		case "msg":
			m := e.Msg
			s := fmt.Sprintf("[%s] %s", names[m.BufferID], m.Type)
			if m.Nick != "" {
				s += " <" + m.Nick + ">"
			}
			s += " " + m.Text
			for _, f := range []struct {
				on   bool
				name string
			}{{m.Self, "self"}, {m.Highlight, "highlight"}, {m.Target != "", "target=" + m.Target}, {m.MsgID != "", "msgid=" + m.MsgID}, {m.Thread != "", "thread=" + m.Thread}} {
				if f.on {
					s += " {" + f.name + "}"
				}
			}
			out = append(out, s)
		case "users":
			var l []string
			for _, u := range e.Users {
				s := u.Prefix + u.Nick
				if u.Away {
					s += "(away)"
				}
				l = append(l, s)
			}
			slices.Sort(l)
			state("users "+tab, strings.Join(l, " "))
		case "buffer_new":
			state("tab "+e.Buffer.Name, map[bool]string{true: "joined"}[e.Buffer.Joined])
		case "topic":
			state("topic "+tab, e.Topic)
		case "network_status":
			state("nick", e.Nick)
		case "realname", "presence":
			state(e.Type+" "+e.Nick+tab, e.Realname+e.Topic)
		case "bot", "oper":
			state(e.Type+" "+e.Nick, fmt.Sprint(e.Connected == nil || *e.Connected))
		case "chan_modes":
			out = append(out, "chan_modes "+tab+" "+e.Modes)
		case "typing":
			out = append(out, "typing "+tab+" "+e.Nick+" "+e.Topic)
		case "react":
			out = append(out, fmt.Sprintf("react %s %s %s %s %v", tab, e.Ref, e.Nick, e.Emoji, e.Remove))
		case "bans":
			b, _ := json.Marshal(e.Bans)
			out = append(out, "bans "+tab+" "+sortedJSON(b))
		case "whois":
			b, _ := json.Marshal(e.Whois)
			out = append(out, "whois "+sortedJSON(b))
		}
	}
}

// sortedJSON: the same on both sides, without empty values.
func sortedJSON(b []byte) string {
	var m map[string]any
	json.Unmarshal(b, &m)
	for k, v := range m {
		if v == nil || v == "" || v == false || v == 0.0 {
			delete(m, k)
		}
	}
	b, _ = json.Marshal(m)
	return string(b)
}

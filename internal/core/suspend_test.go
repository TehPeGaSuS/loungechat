package core

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"loungechat/internal/config"
	"loungechat/internal/store"
)

// fakeIRC accepts connections and welcomes them; quits get every QUIT line.
func fakeIRC(t *testing.T) (port int, joined, quits chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	joined, quits = make(chan string, 20), make(chan string, 20)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewScanner(c)
				for r.Scan() {
					f := strings.Fields(r.Text())
					switch {
					case len(f) > 1 && f[0] == "CAP" && f[1] == "LS":
						io.WriteString(c, ":s CAP * LS :\r\n")
					case len(f) > 1 && f[0] == "USER":
						io.WriteString(c, ":s 001 nick :hi\r\n:s 422 nick :no motd\r\n")
						joined <- f[1]
					case len(f) > 0 && f[0] == "QUIT":
						quits <- r.Text()
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, joined, quits
}

func recv(t *testing.T, what string, c chan string) string {
	t.Helper()
	select {
	case s := <-c:
		return s
	case <-time.After(15 * time.Second):
		t.Fatalf("no %s", what)
		return ""
	}
}

// ircApp logs in through the listener code; it returns what the server said
// up to the end of the login.
func ircApp(t *testing.T, m *Manager, login, pw string) (*bufio.Reader, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	srv, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	go m.serveDown(srv)
	c.SetDeadline(time.Now().Add(20 * time.Second))
	auth := base64.StdEncoding.EncodeToString([]byte("\x00" + login + "\x00" + pw))
	io.WriteString(c, "CAP LS 302\r\nCAP REQ :sasl\r\nNICK x\r\nUSER x 0 * :x\r\nAUTHENTICATE PLAIN\r\nAUTHENTICATE "+auth+"\r\nCAP END\r\n")
	r, got := bufio.NewReader(c), ""
	for {
		l, err := r.ReadString('\n')
		got += l
		if err != nil || strings.Contains(l, " 904 ") || strings.Contains(l, " 422 ") {
			return r, got
		}
	}
}

// oldName gives an account a name with capitals, as old servers have next
// to the lower-case one.
func oldName(t *testing.T, db string, id int64, name string) {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Exec(`UPDATE users SET username = ? WHERE id = ?`, name, id); err != nil {
		t.Fatal(err)
	}
}

func suspendSetup(t *testing.T) (*Manager, func(name string, admin bool) int64, func(id int64, host string, port int) error) {
	cfg := &config.Config{}
	cfg.Private.Enabled = true
	cfg.Upstream.AllowPrivate = true
	cfg.Database.DSN = filepath.Join(t.TempDir(), "t.db")
	m := guestManager(t, cfg.Database.DSN, cfg)
	hash, _ := bcrypt.GenerateFromPassword([]byte("password1"), bcrypt.MinCost)
	ctx := context.Background()
	mk := func(name string, admin bool) int64 {
		if err := m.CreateUser(name, string(hash), admin); err != nil {
			t.Fatal(err)
		}
		u, _ := m.store.UserByName(ctx, name)
		return u.ID
	}
	add := func(id int64, host string, port int) error {
		return m.loaded(id).AddNetwork(&store.Network{Name: "Net", Host: host, Port: port, Nick: "nick"}, "")
	}
	t.Cleanup(func() {
		m.mu.Lock()
		var ids []int64
		for id := range m.users {
			ids = append(ids, id)
		}
		m.mu.Unlock()
		for _, id := range ids {
			m.unload(id, "end")
		}
	})
	return m, mk, add
}

func TestSuspend(t *testing.T) {
	m, mk, add := suspendSetup(t)
	ctx := context.Background()
	port, joined, quits := fakeIRC(t)
	boss, alice := mk("boss", true), mk("alice", false)
	if err := add(alice, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	m.store.CreateSession(ctx, "tok", alice, "", "")
	u := m.loaded(alice)
	browser := u.Attach("")
	app, got := ircApp(t, m, "alice/Net", "password1")
	if !strings.Contains(got, " 903 ") {
		t.Fatalf("IRC app login: %s", got)
	}

	if err := m.Suspend(alice, " spam\r\nQUIT "); err != nil {
		t.Fatal(err)
	}
	if q := recv(t, "QUIT", quits); strings.Contains(strings.ToLower(q), "suspend") {
		t.Errorf("the network was told: %q", q)
	}
	select {
	case <-browser.Closed:
	default:
		t.Error("browser still attached")
	}
	if b, err := io.ReadAll(app); err != nil || !strings.Contains(string(b), "ERROR :This account is suspended") {
		t.Errorf("IRC app not closed: %q %v", b, err)
	}
	if _, err := m.store.SessionUser(ctx, "tok"); err == nil {
		t.Error("session still valid")
	}
	if _, err := m.User(&store.User{ID: alice}); !errors.Is(err, ErrSuspended) {
		t.Errorf("load: %v", err)
	}
	// something still holding the old state can't start or attach
	for _, n := range u.netList() {
		if n.start(); n.running() {
			t.Error("network started while suspended")
		}
	}
	select {
	case <-u.Attach("").Closed:
	default:
		t.Error("attached while suspended")
	}
	if _, got := ircApp(t, m, "alice/Net", "password1"); !strings.Contains(got, "904") || !strings.Contains(got, "suspended: spamQUIT") {
		t.Errorf("suspended login: %q", got)
	}
	if _, got := ircApp(t, m, "alice/Net", "wrong"); strings.Contains(got, "suspended") {
		t.Errorf("wrong password learns about the suspension: %q", got)
	}
	info, err := m.AdminInfo()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range info.Users {
		if x.ID == alice && (x.SuspAt == 0 || x.SuspWhy != "spamQUIT" || len(x.Networks) != 1) {
			t.Errorf("admin list: %+v", x)
		}
	}

	// a restart leaves them out, and doesn't stop at them
	m2, err := NewManager(m.cfg, m.store)
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Start(); err != nil {
		t.Fatalf("start with a suspended user: %v", err)
	}
	if m2.loaded(alice) != nil || m2.loaded(boss) == nil {
		t.Error("wrong users loaded at start")
	}
	m2.unload(boss, "end")

	if err := m.Unsuspend(alice); err != nil {
		t.Fatal(err)
	}
	recv(t, "reconnection after unsuspending", joined)
	if _, got := ircApp(t, m, "alice/Net", "password1"); !strings.Contains(got, " 903 ") {
		t.Errorf("login after unsuspending: %q", got)
	}
}

func TestLastAdmin(t *testing.T) {
	m, mk, _ := suspendSetup(t)
	a, b := mk("a", true), mk("b", true)
	if err := m.Suspend(b, ""); err != nil {
		t.Fatal(err)
	}
	if m.Suspend(a, "") == nil || m.SetAdmin(a, false) == nil || m.DeleteUser(a) == nil {
		t.Error("the only admin who can log in was suspended, demoted or deleted")
	}
	if err := m.DeleteUser(b); err != nil {
		t.Errorf("deleting a suspended admin: %v", err)
	}
}

func TestDeletedOutside(t *testing.T) {
	m, mk, add := suspendSetup(t)
	ctx := context.Background()
	port, joined, quits := fakeIRC(t)
	keep, gone := mk("keep", false), mk("gone", false)
	if err := add(gone, "127.0.0.1", port); err != nil {
		t.Fatal(err)
	}
	recv(t, "connection", joined)
	app, _ := ircApp(t, m, "gone/Net", "password1")
	if err := m.store.DeleteUser(ctx, gone); err != nil { // loungechat deluser
		t.Fatal(err)
	}
	m.syncUsers(ctx)
	recv(t, "QUIT", quits)
	if b, _ := io.ReadAll(app); !strings.Contains(string(b), "ERROR :This account was removed") {
		t.Errorf("IRC app: %q", b)
	}
	if m.loaded(gone) != nil || m.loaded(keep) == nil {
		t.Error("wrong user taken off")
	}
}

func TestAdminRemoveNetwork(t *testing.T) {
	m, mk, add := suspendSetup(t)
	port, joined, quits := fakeIRC(t)
	alice, bob := mk("alice", false), mk("bob", false)
	netID := func(id int64) int64 { return m.loaded(id).netList()[0].cfg.ID }
	blocked := func(id int64) []store.NetworkBlock {
		b, err := m.store.NetworkBlocks(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(add(alice, "127.0.0.1", port))
	recv(t, "connection", joined)
	app, _ := ircApp(t, m, "alice/Net", "password1")

	if m.AdminRemoveNetwork(bob, netID(alice), true) == nil {
		t.Error("removed through the wrong user")
	}
	// without the checkbox they can add it again
	must(m.AdminRemoveNetwork(alice, netID(alice), false))
	recv(t, "QUIT", quits)
	if b, _ := io.ReadAll(app); !strings.Contains(string(b), "ERROR :This network was removed") {
		t.Errorf("IRC app: %q", b)
	}
	must(add(alice, "127.0.0.1", port))
	recv(t, "connection", joined)
	// with it they can't: not by adding, nor by editing another network
	must(m.AdminRemoveNetwork(alice, netID(alice), true))
	for _, h := range []string{"127.0.0.1", " 127.0.0.1 ", "127.0.0.1.", "ws://127.0.0.1:80/x"} {
		if add(alice, h, port) == nil {
			t.Errorf("blocked network added as %q", h)
		}
	}
	must(add(alice, "127.0.0.2", 1))
	n := *m.loaded(alice).netList()[0].cfg
	n.Host = "127.0.0.1"
	if m.loaded(alice).EditNetwork(&n) == nil {
		t.Error("blocked network through an edit")
	}
	must(add(bob, "127.0.0.1", port)) // only alice is blocked
	recv(t, "connection", joined)

	b := blocked(alice)
	if len(b) != 1 || m.UnblockNetwork(bob, b[0].ID) != nil || len(blocked(alice)) != 1 {
		t.Fatalf("blocks: %+v", b)
	}
	must(m.UnblockNetwork(alice, b[0].ID))
	must(add(alice, "127.0.0.1", port))
	recv(t, "connection", joined)

	// also while suspended
	id := netID(bob)
	must(m.Suspend(bob, ""))
	must(m.AdminRemoveNetwork(bob, id, true))
	must(m.Unsuspend(bob))
	if len(m.loaded(bob).netList()) != 0 || add(bob, "127.0.0.1", port) == nil {
		t.Error("removing and blocking while suspended")
	}
}

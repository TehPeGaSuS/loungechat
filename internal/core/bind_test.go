package core

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

type noConn struct{}

func (noConn) Control(func(uintptr)) error    { return nil }
func (noConn) Read(func(uintptr) bool) error  { return nil }
func (noConn) Write(func(uintptr) bool) error { return nil }

var _ syscall.RawConn = noConn{}

// With an IPv6 pool nobody connects over IPv4, unless the admin says so.
func TestPoolLocksFamily(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.toml")
	plan := func(extra string, u store.User) *bindPlan {
		t.Helper()
		if err := os.WriteFile(file, []byte("[upstream]\nuser_ip = [\"2001:db8:1::/64\"]\nallow_private = true\n"+extra), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(file)
		if err != nil {
			t.Fatal(err)
		}
		m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), cfg)
		pl, err := m.planFor(u, store.Network{})
		if err != nil {
			t.Fatal(err)
		}
		return pl
	}
	const v4, v6 = "192.0.2.5:6697", "[2001:db8:9::1]:6697"
	pl := plan("", store.User{ID: 7})
	if pl.v6.String() != "2001:db8:1::7" {
		t.Errorf("pool address %s", pl.v6)
	}
	if err := pl.control("tcp4", v4, noConn{}); !errors.Is(err, errNoFamily) {
		t.Errorf("IPv4 with an IPv6 pool: %v", err)
	}
	if err := pl.control("tcp6", v6, noConn{}); err != nil {
		t.Errorf("IPv6: %v", err)
	}
	if err := pl.control("tcp4", "127.0.0.1:6667", noConn{}); err != nil {
		t.Errorf("an ircd on this host: %v", err)
	}
	if err := plan("strict_pools = false\n", store.User{ID: 7}).control("tcp4", v4, noConn{}); err != nil {
		t.Errorf("strict_pools = false: %v", err)
	}
	// a pinned IPv4 address still works next to the pool
	pin := plan("", store.User{ID: 7, BindIP: "192.0.2.1"})
	if err := pin.control("tcp4", v4, noConn{}); err != nil {
		t.Errorf("pinned IPv4: %v", err)
	}
	if err := pin.control("tcp6", v6, noConn{}); !errors.Is(err, errNoFamily) {
		t.Errorf("pinned IPv4 over IPv6: %v", err)
	}

	// the message says what's wrong, but a real IPv6 failure comes first
	err := error(&net.OpError{Op: "dial", Net: "tcp4", Err: errNoFamily})
	if s := disconnectText(err); s == "" || s[:13] != "Can't connect" {
		t.Errorf("message %q", s)
	}
	down := errors.New("refused")
	fail := func(_ context.Context, _, addr string) (net.Conn, error) {
		if h, _, _ := net.SplitHostPort(addr); net.ParseIP(h).To4() != nil {
			return nil, err
		}
		return nil, down
	}
	for try := 0; try < 2; try++ { // localhost has both families on most systems
		ips, _ := net.LookupIP("localhost")
		if len(ips) < 2 {
			t.Skip("localhost has one address family here")
		}
		if _, _, e := dialRotating(context.Background(), fail, "localhost", 1, try, ""); !errors.Is(e, down) {
			t.Errorf("try %d: %v", try, e)
		}
	}
}

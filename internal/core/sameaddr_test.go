package core

import (
	"context"
	"testing"
	"time"
)

func TestSameAddr(t *testing.T) {
	for ip, want := range map[string]string{
		"203.0.113.7": "203.0.113.7", "::ffff:203.0.113.7": "203.0.113.7",
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64", "2001:db8:1:2::ffff%eth0": "2001:db8:1:2::/64",
		"127.0.0.1": "", "::1": "", "192.168.1.5": "", "fd00::1": "", "fe80::1": "", "100.64.3.4": "", "": "", "x": "",
	} {
		if got := addrKey(ip); got != want {
			t.Errorf("%s: %q, want %q", ip, got, want)
		}
	}
	m, mk, _ := suspendSetup(t)
	ctx := context.Background()
	m.cfg.Private.AddressHistory.Duration = 90 * 24 * time.Hour
	boss, a, b, c := mk("boss", true), mk("alice", false), mk("bob", false), mk("carol", false)
	come := func(id int64, ip string) { us := m.loaded(id); us.Detach(us.Attach(ip)) }
	come(boss, "127.0.0.1")
	come(a, "127.0.0.1")
	come(a, "2001:db8:1:2::1")
	come(a, "203.0.113.7")
	come(b, "2001:db8:1:2:ffff::9")
	come(b, "203.0.113.7")
	come(c, "2001:db8:1:3::1")
	shared := func(id int64) (names []string, ok bool) {
		t.Helper()
		info, err := m.AdminInfo()
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range info.Users {
			if u.ID == id {
				for _, s := range u.Shared {
					names, ok = append(names, s.Name), s.OK
				}
			}
		}
		return
	}
	check := func(what string, id int64, name string, ok bool) {
		t.Helper()
		got, fine := shared(id)
		if name == "" && len(got) != 0 || name != "" && (len(got) != 1 || got[0] != name || fine != ok) {
			t.Errorf("%s: %v ok=%v, want %q ok=%v", what, got, fine, name, ok)
		}
	}
	check("alice", a, "bob", false)
	check("bob", b, "alice", false)
	check("carol", c, "", false)
	check("boss", boss, "", false)
	if err := m.store.SetAddrOK(ctx, b, a, true); err != nil { // either order
		t.Fatal(err)
	}
	check("fine", a, "bob", true)
	check("fine", b, "alice", true)
	m.store.SetAddrOK(ctx, a, b, false)
	if err := m.Suspend(b, ""); err != nil {
		t.Fatal(err)
	}
	check("suspended", a, "bob", false)
	if err := m.DeleteUser(b); err != nil {
		t.Fatal(err)
	}
	check("deleted", a, "", false)
	come(c, "203.0.113.7")
	check("carol now", a, "carol", false)
	// connected longer than addresses are kept
	stay := m.loaded(a).Attach("203.0.113.7")
	m.store.PruneAddrs(ctx, time.Now().Add(time.Hour))
	check("pruned", a, "", false)
	m.removeUnused(ctx, time.Now())
	come(c, "203.0.113.7")
	check("still attached", c, "alice", false)
	m.loaded(a).Detach(stay)
	m.cfg.Private.AddressHistory.Duration = 0
	m.pruneAddrs(ctx)
	check("off", a, "", false)
	come(a, "203.0.113.7")
	come(c, "203.0.113.7")
	check("off", a, "", false)
}

package core

import (
	"testing"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

// With locked networks the form only sends the name.
func TestAddLockedNetwork(t *testing.T) {
	m, mk, _ := suspendSetup(t)
	id := mk("alice", false)
	usr, err := m.store.UserByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	us, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	if err := us.AddNetwork(&store.Network{Name: "Net", Nick: "alice"}, ""); err == nil {
		t.Error("not locked: added without a host")
	}
	port, _, _ := fakeIRC(t)
	m.cfg.Networks.Lock = true
	m.cfg.Networks.Allowed = []config.LockedNetwork{{Name: "Net", Host: "127.0.0.1", Port: port}}
	if err := us.AddNetwork(&store.Network{Name: "other", Host: "irc.example.org", Nick: "alice"}, ""); err == nil {
		t.Error("added a network that isn't allowed")
	}
	if err := us.AddNetwork(&store.Network{Name: "net", Nick: "alice"}, ""); err != nil {
		t.Fatal(err)
	}
	if n := us.netList()[0].cfg; n.Host != "127.0.0.1" || n.Port != port || n.Name != "Net" {
		t.Errorf("%+v", n)
	}
}

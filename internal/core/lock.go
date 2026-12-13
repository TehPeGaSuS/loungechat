package core

import (
	"fmt"
	"strings"

	"loungechat/internal/store"
)

// applyLock enforces [networks] lock: the network must be one of the
// allowed ones (matched by name), and its server, port and TLS settings are
// taken from that entry, whatever the browser sent.
func (m *Manager) applyLock(cfg *store.Network) error {
	if !m.cfg.Now().Networks.Lock {
		return nil
	}
	a := m.cfg.Now().LockedNetwork(cfg.Name)
	if a == nil {
		names := make([]string, len(m.cfg.Now().Networks.Allowed))
		for i, x := range m.cfg.Now().Networks.Allowed {
			names[i] = x.Name
		}
		return fmt.Errorf("this server only allows these networks: %s", strings.Join(names, ", "))
	}
	cfg.Name, cfg.Host, cfg.Port, cfg.TLS, cfg.TLSInsecure = a.Name, a.Host, a.Port, a.TLS, a.TLSInsecure
	return nil
}

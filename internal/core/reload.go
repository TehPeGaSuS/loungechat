package core

import (
	"context"
	"log"
	"net/netip"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"loungechat/internal/config"
)

// Sections of config.toml that a reload (SIGHUP) applies while running.
// Everything else (listen, database, secure_cookies, trust_proxy, identd,
// plugins, uploads enabled/dir) only changes on a restart.
var liveSections = map[string]bool{
	"History": true, "Retention": true, "Logs": true, "Branding": true, "Uploads": true,
	"Previews": true, "Slap": true, "WebIRC": true, "Upstream": true, "Listener": true,
	"Networks": true, "Public": true, "Private": true, "DefaultNetwork": true,
}

const textLogDrain = 5 * time.Second

func (m *Manager) pools() []netip.Prefix { return *m.poolsP.Load() }

type listenerRun struct {
	mu   sync.Mutex
	stop context.CancelFunc
}

// StartListener (re)starts the IRC listener with the current [listener]
// settings, stopping a previous one first.
func (m *Manager) StartListener() {
	m.lst.mu.Lock()
	defer m.lst.mu.Unlock()
	if m.lst.stop != nil {
		m.lst.stop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.lst.stop = cancel
	go func() {
		if err := m.RunListener(ctx); err != nil {
			log.Printf("IRC listener: %v", err)
		}
	}()
}

// Reload applies a freshly loaded config. It returns the sections that
// changed and were applied, and those that changed but need a restart.
func (m *Manager) Reload(nc *config.Config) (applied, restart []string, err error) {
	pools, err := parsePools(nc.Upstream.UserIP)
	if err != nil {
		return nil, nil, err
	}
	cur := reflect.ValueOf(m.cfg).Elem()
	next := reflect.ValueOf(nc).Elem()
	typ := cur.Type()
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		if reflect.DeepEqual(cur.Field(i).Interface(), next.Field(i).Interface()) {
			continue
		}
		key := tomlName(typ.Field(i))
		if !liveSections[name] {
			restart = append(restart, key)
			continue
		}
		if name == "Uploads" { // turning uploads on/off or moving them needs a restart
			if nc.Uploads.Enabled != m.cfg.Uploads.Enabled || nc.Uploads.Dir != m.cfg.Uploads.Dir {
				restart = append(restart, "uploads.enabled/dir")
				nc.Uploads.Enabled, nc.Uploads.Dir = m.cfg.Uploads.Enabled, m.cfg.Uploads.Dir
				if reflect.DeepEqual(m.cfg.Uploads, nc.Uploads) {
					continue
				}
			}
		}
		applied = append(applied, key)
	}
	logsChanged := m.cfg.Logs != nc.Logs
	listenerChanged := !reflect.DeepEqual(m.cfg.Listener, nc.Listener)
	privateOff := m.cfg.Private.Enabled && !nc.Private.Enabled
	privateOn := !m.cfg.Private.Enabled && nc.Private.Enabled
	for i := 0; i < typ.NumField(); i++ {
		if liveSections[typ.Field(i).Name] {
			cur.Field(i).Set(next.Field(i))
		}
	}
	m.poolsP.Store(&pools)
	if logsChanged {
		var tl *textLog
		if m.cfg.Logs.Text {
			dir, err := filepath.Abs(m.cfg.Logs.Dir)
			if err != nil {
				return applied, restart, err
			}
			tl = newTextLog(dir)
		}
		if old := m.textlog.Swap(tl); old != nil {
			go old.close(textLogDrain)
		}
	}
	if listenerChanged {
		m.StartListener()
	}
	if privateOff {
		m.stopUsers()
	}
	if privateOn {
		if users, err := m.store.Users(context.Background()); err == nil {
			for _, usr := range users {
				m.load(usr)
			}
		}
	}
	return applied, restart, nil
}

func tomlName(f reflect.StructField) string {
	if t, _, _ := strings.Cut(f.Tag.Get("toml"), ","); t != "" {
		return t
	}
	return strings.ToLower(f.Name)
}

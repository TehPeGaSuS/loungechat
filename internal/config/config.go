// Package config loads the LoungeChat TOML configuration.
package config

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

type Database struct {
	// Driver is "sqlite" or "postgres".
	Driver string `toml:"driver"`
	// DSN is a file path for sqlite, or a libpq/URL connection string for postgres.
	DSN string `toml:"dsn"`
}

type WebIRC struct {
	// Host matches the network host (or the host part of a ws:// / wss:// URL).
	Host     string `toml:"host"`
	Password string `toml:"password"`
	// Gateway is the gateway name sent in WEBIRC (default "loungechat").
	Gateway string `toml:"gateway"`
}

// WebIRCFor returns the WEBIRC block for host, if any.
func (c *Config) WebIRCFor(host string) *WebIRC {
	for i := range c.WebIRC {
		if strings.EqualFold(c.WebIRC[i].Host, host) {
			w := c.WebIRC[i]
			if w.Gateway == "" {
				w.Gateway = "loungechat"
			}
			return &w
		}
	}
	return nil
}

type History struct {
	// InitialLines is how many recent lines per buffer are sent on login /
	// reconnect; older lines are fetched from the database on demand.
	InitialLines int `toml:"initial_lines"`
	// PageLines is the most lines one "load older" request may return.
	PageLines int `toml:"page_lines"`
}

type Config struct {
	Listen   string   `toml:"listen"`
	Database Database `toml:"database"`
	// SecureCookies marks the session cookie Secure (set when served over HTTPS).
	SecureCookies bool    `toml:"secure_cookies"`
	History       History `toml:"history"`
	// TrustProxy takes the client IP from X-Forwarded-For (set when behind a reverse proxy).
	TrustProxy bool `toml:"trust_proxy"`
	// WebIRC lists ircds that accept WEBIRC from this gateway.
	WebIRC []WebIRC `toml:"webirc"`
	// DefaultNetwork pre-fills the "add network" form.
	DefaultNetwork struct {
		Name string `toml:"name" json:"name"`
		Host string `toml:"host" json:"host"`
		Port int    `toml:"port" json:"port"`
		TLS  bool   `toml:"tls" json:"tls"`
	} `toml:"default_network"`
}

func Load(path string) (*Config, error) {
	c := &Config{Listen: "127.0.0.1:9000"}
	c.History = History{InitialLines: 100, PageLines: 200}
	c.Database.Driver = "sqlite"
	c.Database.DSN = "loungechat.db"
	if path != "" {
		if _, err := toml.DecodeFile(path, c); err != nil {
			return nil, fmt.Errorf("config %s: %w", path, err)
		}
	}
	c.History.InitialLines = max(0, min(c.History.InitialLines, 2000))
	if c.History.PageLines <= 0 {
		c.History.PageLines = 200
	}
	c.History.PageLines = min(c.History.PageLines, 1000)
	switch c.Database.Driver {
	case "sqlite", "postgres":
	default:
		return nil, fmt.Errorf("database.driver must be sqlite or postgres, got %q", c.Database.Driver)
	}
	return c, nil
}

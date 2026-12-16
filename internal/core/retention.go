package core

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// shortDuration writes d as in the config: "180d", "12h", "90m".
func shortDuration(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// RunRetention prunes old history, expired third-party upload records and
// orphaned avatar files, at start and then every interval.
func (m *Manager) RunRetention(ctx context.Context, interval time.Duration, avatarDir string) {
	for {
		m.retentionPass(ctx, avatarDir)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (m *Manager) retentionPass(ctx context.Context, avatarDir string) {
	r := m.cfg.Now().Retention
	if r.Messages.Duration > 0 {
		cut := time.Now().Add(-r.Messages.Duration).UnixMilli()
		start := time.Now()
		n, err := m.store.PruneMessages(ctx, 0, cut, max(r.KeepLines, 0))
		if err != nil && ctx.Err() == nil {
			log.Printf("retention: messages: %v", err)
		}
		if n > 0 {
			kept := ""
			if r.KeepLines > 0 {
				kept = fmt.Sprintf(" (the newest %d per channel/query are always kept)", r.KeepLines)
			}
			log.Printf("retention: removed %d message(s) older than %s%s in %s", n, shortDuration(r.Messages.Duration), kept, time.Since(start).Round(time.Millisecond))
		}
	}
	if n, err := m.store.PruneRemoteUploads(ctx); err != nil {
		log.Printf("retention: remote uploads: %v", err)
	} else if n > 0 {
		log.Printf("retention: forgot %d expired third-party upload(s)", n)
	}
	if avatarDir != "" {
		m.pruneAvatars(ctx, avatarDir)
	}
}

// pruneAvatars removes avatar files no user points at (deleted users,
// interrupted changes). Files younger than an hour are left alone.
func (m *Manager) pruneAvatars(ctx context.Context, dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	urls, err := m.store.AvatarURLs(ctx)
	if err != nil {
		return
	}
	used := map[string]bool{}
	for _, u := range urls {
		if i := strings.LastIndex(u, "/avatar/"); i >= 0 {
			used[u[i+len("/avatar/"):]] = true
		}
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() || used[e.Name()] || !(strings.HasSuffix(e.Name(), ".jpg") || strings.HasSuffix(e.Name(), ".png")) {
			continue
		}
		if info, err := e.Info(); err != nil || time.Since(info.ModTime()) < time.Hour {
			continue
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil {
			n++
		}
	}
	if n > 0 {
		log.Printf("retention: removed %d orphaned avatar file(s)", n)
	}
}

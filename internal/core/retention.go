package core

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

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
	r := m.cfg.Retention
	if r.Messages.Duration > 0 {
		cut := time.Now().Add(-r.Messages.Duration).UnixMilli()
		start := time.Now()
		n, err := m.store.PruneMessages(ctx, cut, max(r.KeepLines, 0))
		if err != nil && ctx.Err() == nil {
			log.Printf("retention: messages: %v", err)
		}
		if n > 0 {
			log.Printf("retention: removed %d message(s) older than %s in %s", n, r.Messages.Duration, time.Since(start).Round(time.Millisecond))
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
		if e.IsDir() || used[e.Name()] || !strings.HasSuffix(e.Name(), ".jpg") {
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

package core

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"loungechat/internal/i18n"
)

// PurgeInfo: what deleting old history would remove, or (Done) removed.
type PurgeInfo struct {
	Days      int   `json:"days"`
	All       bool  `json:"all"` // every account, not just the user's own
	Messages  int64 `json:"messages"`
	Total     int64 `json:"total"`
	Bytes     int64 `json:"bytes"`
	Keep      int   `json:"keep"`     // [retention] keep_lines
	TextLogs  bool  `json:"textLogs"` // there are text logs to delete from
	Files     int   `json:"files"`
	FileBytes int64 `json:"fileBytes"`
	Done      bool  `json:"done,omitempty"`
}

// Purge previews or (del) deletes history older than days, of every account
// (all; the caller checks it's an admin) or the user's own. what is "db",
// "text" or "both"; a preview always covers both.
func (u *UserState) Purge(ctx context.Context, days int, what string, all, del bool) (*PurgeInfo, error) {
	if days < 1 || days > 36500 {
		return nil, errors.New(i18n.T("enter a number of days"))
	}
	if what != "db" && what != "text" && what != "both" {
		what = "both"
	}
	m, me := u.m, u.user()
	if del {
		if !m.purging.CompareAndSwap(false, true) {
			return nil, errors.New(i18n.T("old history is already being deleted, try again in a moment"))
		}
		defer m.purging.Store(false)
	}
	cfg := m.cfg.Now()
	cut := time.Now().AddDate(0, 0, -days)
	p := &PurgeInfo{Days: days, All: all, Keep: max(cfg.Retention.KeepLines, 0), Done: del}
	uid := me.ID
	if all {
		uid = 0
	}

	files, err := m.oldUserLogs(ctx, cfg.Logs.Dir, me.Username, all, cut)
	if err == nil {
		p.TextLogs = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if !del {
		for _, f := range files {
			p.Files++
			p.FileBytes += f.Size
		}
		p.Messages, p.Total, p.Bytes, err = m.store.CountPrunable(ctx, uid, cut.UnixMilli(), p.Keep)
		return p, err
	}
	if what != "text" {
		p.Messages, err = m.store.PruneMessages(ctx, uid, cut.UnixMilli(), p.Keep)
		m.dropExports(uid, 0) // ZIPs that still have those lines
		if err != nil {
			return nil, err
		}
	}
	if what != "db" {
		for _, f := range files {
			if err := os.Remove(f.Path); err == nil {
				p.Files++
				p.FileBytes += f.Size
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
	}
	who := "their own history"
	if all {
		who = "every account's history"
	}
	log.Printf("purge: %s deleted %s older than %dd: %d message(s), %d text log file(s)", me.Username, who, days, p.Messages, p.Files)
	return p, nil
}

// oldUserLogs lists the old text logs of one account, or of all.
// fs.ErrNotExist = there are none to manage.
func (m *Manager) oldUserLogs(ctx context.Context, dir, username string, all bool, cut time.Time) ([]TextLogFile, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if all {
		return OldTextLogs(dir, "", cut)
	}
	// "Bob" and "bob" are two accounts but share a directory: then neither
	// may delete the other's lines.
	users, err := m.store.Users(ctx)
	if err != nil {
		return nil, err
	}
	same := 0
	for _, o := range users {
		if pathPart(o.Username) == pathPart(username) {
			same++
		}
	}
	if same != 1 {
		return nil, fs.ErrNotExist
	}
	return OldTextLogs(dir, username, cut)
}

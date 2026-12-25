package core

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"loungechat/internal/store"
)

// TextLogFile is one day of one buffer's plain-text log.
type TextLogFile struct {
	Path string
	Size int64
}

// OldTextLogs lists the text logs in dir whose whole day is before cutoff,
// of one account ("" = all).
// Only <account>/<network>/<buffer>/YYYY-MM-DD.log counts: anything else in
// there isn't ours. Symlinks aren't followed.
func OldTextLogs(dir, account string, cutoff time.Time) ([]TextLogFile, error) {
	var out []TextLogFile
	root := dir
	if account != "" {
		root = filepath.Join(dir, pathPart(account))
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || strings.Count(rel, string(filepath.Separator)) != 3 {
			return nil
		}
		name, ok := strings.CutSuffix(d.Name(), ".log")
		day, perr := time.ParseInLocation("2006-01-02", name, time.Local)
		if !ok || perr != nil || day.AddDate(0, 0, 1).After(cutoff) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone meanwhile
		}
		out = append(out, TextLogFile{path, info.Size()})
		return nil
	})
	return out, err
}

// UserTextLogs lists every text log of an account that is going away, or
// only those of one of its networks (network != "").
// users are all accounts: "Bob" and "bob" share a directory, and while
// another account uses it too, nothing in it may be deleted.
func UserTextLogs(dir string, userID int64, username, network string, users []store.User) ([]TextLogFile, error) {
	if username == "" { // means every account to OldTextLogs
		return nil, nil
	}
	for _, o := range users {
		if o.ID != userID && pathPart(o.Username) == pathPart(username) {
			return nil, nil
		}
	}
	files, err := OldTextLogs(dir, username, time.Now().AddDate(100, 0, 0))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || network == "" {
		return files, err
	}
	in := filepath.Join(dir, pathPart(username), pathPart(network)) + string(filepath.Separator)
	var out []TextLogFile
	for _, f := range files {
		if strings.HasPrefix(f.Path, in) {
			out = append(out, f)
		}
	}
	return out, nil
}

// DeleteTextLogs deletes the files and the directories they leave empty,
// up to but not including dir.
func DeleteTextLogs(dir string, files []TextLogFile) (n int, err error) {
	dirs := map[string]bool{}
	for _, f := range files {
		if e := os.Remove(f.Path); e != nil && !errors.Is(e, fs.ErrNotExist) {
			err = e
			continue
		}
		n++
		dirs[filepath.Dir(f.Path)] = true
	}
	for d := range dirs {
		for d != dir && strings.HasPrefix(d, dir+string(filepath.Separator)) && os.Remove(d) == nil { // fails unless empty
			d = filepath.Dir(d)
		}
	}
	return n, err
}

// dropTextLogs deletes the text logs of a user who was deleted, or of a
// network that was removed from their account (network != ""). Call it when
// it's gone from the database and disconnected. It also works with logging
// off now: there may be files from before.
func (m *Manager) dropTextLogs(userID int64, username, network string) {
	ctx := context.Background()
	if t := m.textlog.Load(); t != nil {
		t.flush(5 * time.Second) // or the last lines would make the files again
	}
	dir, err := filepath.Abs(m.cfg.Now().Logs.Dir)
	if err != nil || m.cfg.Now().Logs.Dir == "" {
		return
	}
	users, err := m.store.Users(ctx)
	if err != nil {
		log.Printf("text log: not deleting the files of %s: %v", username, err)
		return
	}
	if network != "" { // two of their networks can have the same name
		nets, err := m.store.Networks(ctx, userID)
		if err != nil {
			log.Printf("text log: not deleting the files of %s: %v", username, err)
			return
		}
		for _, n := range nets {
			if pathPart(n.Name) == pathPart(network) {
				return
			}
		}
	}
	files, err := UserTextLogs(dir, userID, username, network, users)
	if err == nil {
		var n int
		if n, err = DeleteTextLogs(dir, files); n > 0 {
			log.Printf("text log: deleted %d file(s) of %s", n, strings.TrimSpace(username+" "+network))
		}
	}
	if err != nil {
		log.Printf("text log: deleting the files of %s: %v", username, err)
	}
}

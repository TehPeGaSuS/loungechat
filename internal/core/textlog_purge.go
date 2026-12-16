package core

import (
	"io/fs"
	"path/filepath"
	"strings"
	"time"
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

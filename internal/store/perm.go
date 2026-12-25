package store

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"runtime"
	"strings"
)

// privateFiles makes the SQLite files readable by their owner only: they
// hold network passwords and private messages. A new file is created that
// way (SQLite gives -wal and -shm the same permissions).
func privateFiles(path string) error {
	if path == "" || strings.Contains(path, "?") || strings.HasPrefix(path, ":") || runtime.GOOS == "windows" {
		return nil // in memory or with SQLite options, or no such permissions
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm()&0o077 == 0 {
			continue
		}
		if err := os.Chmod(p, st.Mode().Perm()&0o700); err != nil {
			log.Printf("database: other users of this computer may be able to read %s: %v", p, err)
			continue
		}
		log.Printf("database: %s is readable only by its owner now", p)
	}
	return nil
}

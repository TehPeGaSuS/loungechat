// Package fsutil holds small filesystem helpers.
package fsutil

import (
	"log"
	"os"
)

// EnsureDir creates dir (and its parents) when it doesn't exist yet, and
// says so in the log, so a fresh install starts without manual mkdirs.
func EnsureDir(dir string, perm os.FileMode) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	log.Printf("directory %s does not exist; creating it", dir)
	return os.MkdirAll(dir, perm)
}

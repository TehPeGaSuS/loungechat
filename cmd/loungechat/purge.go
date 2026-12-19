package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/core"
	"loungechat/internal/store"
)

// purge deletes history older than an age, once; [retention] does the same
// on a schedule (database only). It's safe while the server runs.
func purge(cfg *config.Config, st *store.Store, args []string) {
	what, yes := "", false
	var age config.Duration
	for i, a := range args {
		switch {
		case i == 0:
			if err := age.UnmarshalText([]byte(a)); err != nil || age.Duration <= 0 {
				log.Fatalf("purge: %q isn't an age like 90d or 12h", a)
			}
		case a == "-yes" || a == "--yes":
			yes = true
		case what == "" && (a == "db" || a == "text" || a == "both"):
			what = a
		default:
			usage()
		}
	}
	if age.Duration == 0 {
		usage()
	}
	if what == "" {
		what = "db"
	}
	ctx := context.Background()
	cut := time.Now().Add(-age.Duration)
	fmt.Printf("older than %s (before %s):\n", args[0], cut.Format("2006-01-02 15:04:05"))
	keep := max(cfg.Retention.KeepLines, 0)
	var found int64

	if what != "text" {
		n, all, size, err := st.CountPrunable(ctx, 0, cut.UnixMilli(), keep)
		if err != nil {
			log.Fatalf("purge: database: %v", err)
		}
		found += n
		fmt.Printf("  database:  %d of %d messages, about %s of text\n", n, all, megabytes(size))
		if keep > 0 {
			fmt.Printf("             (the newest %d per channel/query are kept: [retention] keep_lines)\n", keep)
		}
	}
	var files []core.TextLogFile
	if what != "db" {
		var err error
		dir := cfg.Logs.Dir
		if abs, aerr := filepath.Abs(dir); aerr == nil {
			dir = abs
		}
		files, err = core.OldTextLogs(dir, "", cut)
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Printf("  text logs: no directory %s\n", dir)
		} else if err != nil {
			log.Fatalf("purge: text logs: %v", err)
		} else {
			var size int64
			for _, f := range files {
				size += f.Size
			}
			found += int64(len(files))
			fmt.Printf("  text logs: %d daily file(s), %s, in %s\n", len(files), megabytes(size), dir)
		}
	}
	if found == 0 {
		fmt.Println("nothing to delete")
		return
	}
	if !yes {
		fmt.Println("nothing deleted yet: add -yes to delete this for good")
		return
	}

	if what != "text" {
		n, err := st.PruneMessages(ctx, 0, cut.UnixMilli(), keep)
		if err != nil {
			log.Fatalf("purge: database: %v (%d messages deleted before that)", err, n)
		}
		fmt.Printf("deleted %d message(s)\n", n)
		if n, err := core.RemoveExports(cfg.Uploads.Dir); err != nil { // they may still have those lines
			log.Printf("purge: log exports: %v", err)
		} else if n > 0 {
			fmt.Printf("deleted %d log export(s) waiting to be downloaded\n", n)
		}
		if n > 0 && cfg.Database.Driver != "postgres" {
			fmt.Println("the database file keeps its size and reuses the space; to shrink it, stop LoungeChat and run: sqlite3 <database> VACUUM")
		}
	}
	if what != "db" {
		gone, failed := 0, 0
		for _, f := range files {
			if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Printf("purge: %v", err)
				failed++
				continue
			}
			gone++
		}
		fmt.Printf("deleted %d daily file(s)\n", gone)
		if failed > 0 {
			log.Fatalf("purge: %d files could not be deleted", failed)
		}
	}
}

func megabytes(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/1e6) }

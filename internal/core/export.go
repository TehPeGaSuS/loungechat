package core

import (
	"archive/zip"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"loungechat/internal/store"
)

// Log export: a user's stored history as text files. One channel or query is
// written straight to the browser (WriteLog). Everything is a ZIP built in
// the background as <uploads dir>/exports/<user id>.zip: one per account,
// never behind a public link, and deleted exportAfter after a complete
// download or exportKeep after it was made. The file's mtime + exportKeep is
// when it goes, so that survives a restart.

const (
	exportKeep  = 24 * time.Hour
	exportAfter = time.Hour
	exportBatch = 1000 // messages read at a time: other queries get their turn in between
)

// exportMinFree: no ZIP is built (or finished) with less disk space left.
var exportMinFree uint64 = 256 << 20

// ExportInfo is the state of a user's ZIP.
type ExportInfo struct {
	State   string `json:"state"` // "" (none), "building", "ready", "failed"
	Size    int64  `json:"size,omitempty"`
	Expires int64  `json:"expires,omitempty"` // unix ms
}

type exportJob struct{ cancel context.CancelFunc }

func (m *Manager) exportDir() string { return filepath.Join(m.cfg.Now().Uploads.Dir, "exports") }

func (m *Manager) exportPath(userID int64) string {
	return filepath.Join(m.exportDir(), strconv.FormatInt(userID, 10)+".zip")
}

// ExportInfo tells whether the user's ZIP is being built or ready.
func (u *UserState) ExportInfo() ExportInfo {
	m, id := u.m, u.user().ID
	m.exportMu.Lock()
	defer m.exportMu.Unlock()
	return m.exportInfo(id)
}

// exportInfo: caller holds m.exportMu.
func (m *Manager) exportInfo(userID int64) ExportInfo {
	if m.exports[userID] != nil {
		return ExportInfo{State: "building"}
	}
	fi, err := os.Stat(m.exportPath(userID))
	if err != nil || time.Since(fi.ModTime()) >= exportKeep {
		return ExportInfo{}
	}
	return ExportInfo{State: "ready", Size: fi.Size(), Expires: fi.ModTime().Add(exportKeep).UnixMilli()}
}

func (u *UserState) sendExport(i ExportInfo) { u.broadcast(Event{Type: "export", Export: &i}) }

// PrepareExport starts building the user's ZIP, unless that's already going
// on. It goes on without any browser open; they're told when it's done.
func (u *UserState) PrepareExport() {
	m, usr := u.m, u.user()
	ctx, cancel := context.WithCancel(context.Background())
	job := &exportJob{cancel}
	m.exportMu.Lock()
	if m.exports[usr.ID] != nil {
		m.exportMu.Unlock()
		cancel()
		return
	}
	if m.exports == nil {
		m.exports = map[int64]*exportJob{}
	}
	m.exports[usr.ID] = job
	m.exportMu.Unlock()
	u.sendExport(ExportInfo{State: "building"})
	go func() {
		defer cancel()
		tmp, err := "", ctx.Err()
		select {
		case m.exportSlots <- struct{}{}: // a few at a time on the whole server
			tmp, err = m.buildExport(ctx, usr.ID)
			<-m.exportSlots
		case <-ctx.Done():
			err = ctx.Err()
		}
		m.exportMu.Lock()
		if m.exports[usr.ID] != job { // cancelled: the history or the account was deleted
			m.exportMu.Unlock()
			if tmp != "" {
				os.Remove(tmp)
			}
			return
		}
		delete(m.exports, usr.ID)
		if err == nil {
			err = os.Rename(tmp, m.exportPath(usr.ID))
		}
		info := m.exportInfo(usr.ID)
		m.exportMu.Unlock()
		if err != nil {
			if tmp != "" {
				os.Remove(tmp)
			}
			log.Printf("export: %s: %v", usr.Username, err)
			info = ExportInfo{State: "failed"}
		}
		u.sendExport(info)
	}()
}

// buildExport writes the ZIP to a temporary file and returns its path
// ("" when there's none to remove).
func (m *Manager) buildExport(ctx context.Context, userID int64) (string, error) {
	dir := m.exportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, strconv.FormatInt(userID, 10)+"-*.tmp") // 0600
	if err != nil {
		return "", err
	}
	err = m.writeExport(ctx, f, dir, userID)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return f.Name(), err
}

func (m *Manager) writeExport(ctx context.Context, w io.Writer, dir string, userID int64) error {
	nets, err := m.store.Networks(ctx, userID)
	if err != nil {
		return err
	}
	room := func() error {
		if free, ok := diskFree(dir); ok && free < exportMinFree {
			return errors.New("not enough free disk space")
		}
		return nil
	}
	now := time.Now()
	z := zip.NewWriter(w)
	netNames := exportNames{}
	for _, n := range nets {
		bufs, err := m.store.Buffers(ctx, n.ID)
		if err != nil {
			return err
		}
		folder, names := netNames.pick(n.Name), exportNames{}
		for _, b := range bufs {
			var out io.Writer // made with the first line: no empty files
			err := m.eachLogLine(ctx, b.ID, now, room, func(line string) error {
				if out == nil {
					h := &zip.FileHeader{Name: folder + "/" + names.pick(logFileName(b)) + ".txt", Method: zip.Deflate, Modified: now}
					var err error
					if out, err = z.CreateHeader(h); err != nil {
						return err
					}
				}
				_, err := io.WriteString(out, line)
				return err
			})
			if err != nil {
				return err
			}
		}
	}
	return z.Close()
}

// eachLogLine calls f with every line of a buffer up to until, oldest first,
// and (if not nil) room before every batch. Ignored lines are left out, as
// in the text logs.
func (m *Manager) eachLogLine(ctx context.Context, bufferID int64, until time.Time, room func() error, f func(string) error) error {
	t, id, end := int64(-1<<62), int64(0), until.UnixMilli()
	for {
		if room != nil {
			if err := room(); err != nil {
				return err
			}
		}
		msgs, err := m.store.MessagesAfter(ctx, bufferID, t, id, exportBatch)
		if err != nil {
			return err
		}
		for i := range msgs {
			msg := &msgs[i]
			if msg.Time > end { // said since the export began
				return nil
			}
			t, id = msg.Time, msg.ID
			if msg.Ignored != "" {
				continue
			}
			body := textLogBody(msg, "")
			if body == "" {
				continue
			}
			stamp := time.UnixMilli(msg.Time).Format("2006-01-02 15:04:05 ")
			if err := f(stamp + strings.ReplaceAll(body, "\n", "\n"+stamp+"| ") + "\n"); err != nil {
				return err
			}
		}
		if len(msgs) < exportBatch {
			return nil
		}
	}
}

// LogName is the file name for one of the user's buffers, without the
// extension; "" = not theirs.
func (u *UserState) LogName(bufferID int64) string {
	_, b := u.findBuffer(bufferID)
	if b == nil {
		return ""
	}
	return exportName(logFileName(b.Buffer))
}

// WriteLog writes one of the user's buffers as text.
func (u *UserState) WriteLog(ctx context.Context, w io.Writer, bufferID int64) error {
	if _, b := u.findBuffer(bufferID); b == nil {
		return errors.New("no such buffer")
	}
	bw := bufio.NewWriterSize(w, 32<<10)
	err := u.m.eachLogLine(ctx, bufferID, time.Now(), nil, func(line string) error {
		_, err := bw.WriteString(line)
		return err
	})
	if err != nil {
		return err
	}
	return bw.Flush()
}

// OpenExport opens the user's ZIP, or fails if there's none (any more).
func (u *UserState) OpenExport() (*os.File, os.FileInfo, error) {
	m, id := u.m, u.user().ID
	m.exportMu.Lock()
	defer m.exportMu.Unlock()
	if m.exportInfo(id).State != "ready" {
		return nil, nil, os.ErrNotExist
	}
	f, err := os.Open(m.exportPath(id))
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// ExportSent: all of the ZIP fi went out. It's deleted soon; not at once, as
// the server can't see whether the browser saved it.
func (u *UserState) ExportSent(fi os.FileInfo) {
	m, id := u.m, u.user().ID
	m.exportMu.Lock()
	path := m.exportPath(id)
	now, err := os.Stat(path)
	soon := time.Now().Add(exportAfter - exportKeep)
	if err != nil || !os.SameFile(now, fi) || now.ModTime().Before(soon) { // replaced, or going even sooner
		m.exportMu.Unlock()
		return
	}
	if err := os.Chtimes(path, soon, soon); err != nil {
		log.Printf("export: %v", err)
	}
	info := m.exportInfo(id)
	m.exportMu.Unlock()
	u.sendExport(info)
}

// dropExports deletes ZIPs, finished or being built: their history was
// deleted. userID 0 = everyone's.
func (m *Manager) dropExports(userID int64) {
	m.exportMu.Lock()
	gone := map[int64]bool{}
	for id, job := range m.exports {
		if userID == 0 || id == userID {
			job.cancel()
			delete(m.exports, id)
			gone[id] = true
		}
	}
	for _, f := range exportFiles(m.exportDir()) {
		if userID == 0 || f.user == userID {
			if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("export: %v", err)
			}
			gone[f.user] = true
		}
	}
	m.exportMu.Unlock()
	m.mu.Lock()
	var us []*UserState
	for id := range gone {
		if u := m.users[id]; u != nil {
			us = append(us, u)
		}
	}
	m.mu.Unlock()
	for _, u := range us {
		u.sendExport(ExportInfo{})
	}
}

type exportFile struct {
	path string
	user int64
}

func exportFiles(dir string) []exportFile {
	ents, _ := os.ReadDir(dir) // none yet: no files
	var out []exportFile
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".zip")
		if id, err := strconv.ParseInt(name, 10, 64); ok && err == nil {
			out = append(out, exportFile{filepath.Join(dir, e.Name()), id})
		}
	}
	return out
}

// RemoveExports deletes every account's finished ZIP (`loungechat purge`).
func RemoveExports(uploadsDir string) (n int, err error) {
	for _, f := range exportFiles(filepath.Join(uploadsDir, "exports")) {
		if e := os.Remove(f.path); e == nil {
			n++
		} else if !errors.Is(e, os.ErrNotExist) {
			err = e
		}
	}
	return n, err
}

// StartExports removes what an interrupted build left behind, then deletes
// ZIPs as they expire. Call it once, before the web server starts.
func (m *Manager) StartExports(ctx context.Context) {
	if left, err := filepath.Glob(filepath.Join(m.exportDir(), "*.tmp")); err == nil {
		for _, p := range left {
			os.Remove(p)
		}
	}
	m.expireExports()
	go func() {
		tick := time.NewTicker(5 * time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				m.expireExports()
			}
		}
	}()
}

func (m *Manager) expireExports() {
	m.exportMu.Lock()
	defer m.exportMu.Unlock()
	for _, f := range exportFiles(m.exportDir()) {
		if fi, err := os.Stat(f.path); err == nil && time.Since(fi.ModTime()) >= exportKeep {
			if err := os.Remove(f.path); err != nil {
				log.Printf("export: %v", err)
			}
		}
	}
}

func logFileName(b *store.Buffer) string {
	if b.Kind == "server" {
		return "-server" // as in the text logs
	}
	return b.Name
}

// exportNames hands out file names that differ on every system, also where
// "#Chan" and "#chan" are the same file.
type exportNames map[string]bool

func (e exportNames) pick(s string) string {
	s = exportName(s)
	name := s
	for i := 2; e[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s (%d)", s, i)
	}
	e[strings.ToLower(name)] = true
	return name
}

// exportName makes a name safe as a file or folder name on Linux, Windows
// and macOS.
func exportName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(s, "_"))
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	base, _, _ := strings.Cut(strings.ToLower(s), ".")
	switch base {
	case "", "con", "prn", "aux", "nul":
		return "_" + s
	}
	if len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) && base[3] >= '0' && base[3] <= '9' {
		return "_" + s
	}
	return s
}

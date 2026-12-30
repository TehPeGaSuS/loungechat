package core

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"loungechat/internal/store"
)

// Log export: a user's stored history as text files, of one network or of
// everything, in a ZIP built in the background as
//
//	<uploads dir>/exports/<user id>-<network id, 0 = all>-<unix time>_<date>-<time>.zip
//
// never behind a public link, where a new one replaces the last for the same
// choice. Each is deleted exportAfter after a complete download or exportKeep
// after it was made. The file's mtime + exportKeep is when it goes, so that
// survives a restart. The date and time in the name, like those in the logs,
// are in the user's time zone.

const (
	exportKeep  = 24 * time.Hour
	exportAfter = time.Hour
	exportBatch = 1000 // messages read at a time: other queries get their turn in between
)

// exportMinFree: no ZIP is built (or finished) with less disk space left.
var exportMinFree uint64 = 256 << 20

// ExportInfo lists a user's ZIPs.
type ExportInfo struct {
	Files  []ExportFile `json:"files"`
	Failed bool         `json:"failed,omitempty"` // one couldn't be made just now
	Done   string       `json:"done,omitempty"`   // ID of the one that just got ready
}

type ExportFile struct {
	ID      string `json:"id"` // "<network id>-<unix time>"
	Name    string `json:"name"`
	Ready   bool   `json:"ready,omitempty"` // else it's being built
	Size    int64  `json:"size,omitempty"`
	Expires int64  `json:"expires,omitempty"` // unix ms
}

// exportKey: one ZIP per user and choice (net 0 = every network).
type exportKey struct{ user, net int64 }

type exportJob struct {
	cancel context.CancelFunc
	start  int64  // unix seconds
	stamp  string // the same in the user's time zone, for the name
}

type exportFile struct {
	exportKey
	start int64
	stamp string
	path  string
}

func exportID(net, start int64) string { return fmt.Sprintf("%d-%d", net, start) }

func (m *Manager) exportDir() string { return filepath.Join(m.cfg.Now().Uploads.Dir, "exports") }

func (m *Manager) exportPath(k exportKey, start int64, stamp string) string {
	return filepath.Join(m.exportDir(), fmt.Sprintf("%d-%s_%s.zip", k.user, exportID(k.net, start), stamp))
}

// exportNetName is the network's part of a ZIP's name; "" = no such network.
func (u *UserState) exportNetName(net int64) string {
	if net == 0 {
		return "All"
	}
	n := u.net(net)
	if n == nil {
		return ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return exportName(n.cfg.Name)
}

// Exports lists the user's ZIPs, finished or being built, oldest first.
func (u *UserState) Exports() []ExportFile {
	m, id := u.m, u.user().ID
	type entry struct {
		ExportFile
		net, start int64
		stamp      string
	}
	var all []entry
	m.exportMu.Lock()
	for k, job := range m.exports {
		if k.user == id {
			all = append(all, entry{net: k.net, start: job.start, stamp: job.stamp})
		}
	}
	for _, f := range exportFiles(m.exportDir()) {
		if f.user != id {
			continue
		}
		if fi, err := os.Stat(f.path); err == nil && time.Since(fi.ModTime()) < exportKeep {
			all = append(all, entry{ExportFile{Ready: true, Size: fi.Size(), Expires: fi.ModTime().Add(exportKeep).UnixMilli()}, f.net, f.start, f.stamp})
		}
	}
	m.exportMu.Unlock()
	sort.Slice(all, func(i, j int) bool {
		if all[i].start != all[j].start {
			return all[i].start < all[j].start
		}
		return all[i].net < all[j].net
	})
	out := []ExportFile{}
	for _, e := range all {
		if name := u.exportNetName(e.net); name != "" {
			e.ID = exportID(e.net, e.start)
			e.Name = name + "-" + e.stamp + ".zip"
			out = append(out, e.ExportFile)
		}
	}
	return out
}

// SendExports tells the user's browsers about their ZIPs.
func (u *UserState) SendExports() { u.sendExports(false, "") }

func (u *UserState) sendExports(failed bool, done string) {
	u.m.exportSend.Lock() // an older list must not arrive after a newer one
	defer u.m.exportSend.Unlock()
	u.broadcast(Event{Type: "export", Export: &ExportInfo{Files: u.Exports(), Failed: failed, Done: done}})
}

// PrepareExport starts building a ZIP of one of the user's networks (0 = of
// all), unless that's already going on. It goes on without any browser open;
// they're told when it's done. tz is the browser's time zone ("Europe/Paris").
func (u *UserState) PrepareExport(net int64, tz string) error {
	if u.exportNetName(net) == "" {
		return errors.New("no such network")
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		loc = time.Local
	}
	m, usr := u.m, u.user()
	k := exportKey{usr.ID, net}
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().In(loc)
	job := &exportJob{cancel, now.Unix(), now.Format("20060102-150405")}
	m.exportMu.Lock()
	if m.exports[k] != nil {
		m.exportMu.Unlock()
		cancel()
		return nil
	}
	if m.exports == nil {
		m.exports = map[exportKey]*exportJob{}
	}
	m.exports[k] = job
	m.exportMu.Unlock()
	u.SendExports()
	go func() {
		defer cancel()
		tmp, err := "", ctx.Err()
		select {
		case m.exportSlots <- struct{}{}: // a few at a time on the whole server
			tmp, err = m.buildExport(ctx, k, loc)
			<-m.exportSlots
		case <-ctx.Done():
			err = ctx.Err()
		}
		m.exportMu.Lock()
		if m.exports[k] != job { // cancelled: the history or the account was deleted
			m.exportMu.Unlock()
			if tmp != "" {
				os.Remove(tmp)
			}
			return
		}
		delete(m.exports, k)
		if err == nil {
			path := m.exportPath(k, job.start, job.stamp)
			if err = os.Rename(tmp, path); err == nil {
				for _, f := range exportFiles(m.exportDir()) { // the one it replaces
					if f.exportKey == k && f.path != path {
						os.Remove(f.path)
					}
				}
			}
		}
		m.exportMu.Unlock()
		if err != nil {
			if tmp != "" {
				os.Remove(tmp)
			}
			log.Printf("export: %s: %v", usr.Username, err)
		}
		if err != nil {
			u.sendExports(true, "")
			u.queuePush(pushPayload{Title: "Couldn't prepare your logs. Try again later.", Body: u.exportNetName(net), Tag: "lc-logs", Logs: true, Failed: true})
			return
		}
		u.sendExports(false, exportID(k.net, job.start))
		// for when no LoungeChat is open or focused; the service worker has the title in the user's language
		u.queuePush(pushPayload{Title: "Your logs are ready to download", Body: u.exportNetName(net) + "-" + job.stamp + ".zip", Tag: "lc-logs", Logs: true})
	}()
	return nil
}

// buildExport writes the ZIP to a temporary file and returns its path
// ("" when there's none to remove).
func (m *Manager) buildExport(ctx context.Context, k exportKey, loc *time.Location) (string, error) {
	dir := m.exportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, strconv.FormatInt(k.user, 10)+"-*.tmp") // 0600
	if err != nil {
		return "", err
	}
	err = m.writeExport(ctx, f, dir, k, loc)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return f.Name(), err
}

func (m *Manager) writeExport(ctx context.Context, w io.Writer, dir string, k exportKey, loc *time.Location) error {
	nets, err := m.store.Networks(ctx, k.user)
	if err != nil {
		return err
	}
	room := func() error {
		if free, ok := diskFree(dir); ok && free < exportMinFree {
			return errors.New("not enough free disk space")
		}
		return nil
	}
	now := time.Now().In(loc)
	z := zip.NewWriter(w)
	netNames := exportNames{}
	for _, n := range nets {
		if k.net != 0 && n.ID != k.net {
			continue
		}
		bufs, err := m.store.Buffers(ctx, n.ID)
		if err != nil {
			return err
		}
		folder, names := netNames.pick(n.Name), exportNames{}
		for _, b := range bufs {
			var out io.Writer // made with the first line: no empty files
			err := m.eachLogLine(ctx, b, now, room, func(line string) error {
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

// eachLogLine calls f with every line of a buffer up to until (whose time
// zone the lines get), oldest first,
// and room before every batch. Ignored people's lines are there too; their
// private messages, kept in the server buffer, say what they are.
func (m *Manager) eachLogLine(ctx context.Context, b *store.Buffer, until time.Time, room func() error, f func(string) error) error {
	t, id, end := int64(-1<<62), int64(0), until.UnixMilli()
	for {
		if err := room(); err != nil {
			return err
		}
		msgs, err := m.store.MessagesAfter(ctx, b.ID, t, id, exportBatch)
		if err != nil {
			return err
		}
		for i := range msgs {
			msg := &msgs[i]
			if msg.Time > end { // said since the export began
				return nil
			}
			t, id = msg.Time, msg.ID
			body := textLogBody(msg, "")
			if body == "" {
				continue
			}
			if b.Kind == "server" && msg.Ignored != "" && (msg.Type == "message" || msg.Type == "action") {
				body = "(private message) " + body
			}
			stamp := time.UnixMilli(msg.Time).In(until.Location()).Format("2006-01-02 15:04:05 ")
			if err := f(stamp + strings.ReplaceAll(body, "\n", "\n"+stamp+"| ") + "\n"); err != nil {
				return err
			}
		}
		if len(msgs) < exportBatch {
			return nil
		}
	}
}

// findExport is the user's finished ZIP with that ID, nil if it's gone.
// Caller holds m.exportMu.
func (m *Manager) findExport(userID int64, id string) *exportFile {
	for _, f := range exportFiles(m.exportDir()) {
		if f.user == userID && exportID(f.net, f.start) == id {
			if fi, err := os.Stat(f.path); err != nil || time.Since(fi.ModTime()) >= exportKeep {
				return nil
			}
			return &f
		}
	}
	return nil
}

// OpenExport opens one of the user's ZIPs and gives its name, or fails if
// it's gone.
func (u *UserState) OpenExport(id string) (*os.File, string, error) {
	name := ""
	for _, e := range u.Exports() {
		if e.Ready && e.ID == id {
			name = e.Name
		}
	}
	m, uid := u.m, u.user().ID
	m.exportMu.Lock()
	defer m.exportMu.Unlock()
	e := m.findExport(uid, id)
	if e == nil || name == "" {
		return nil, "", os.ErrNotExist
	}
	f, err := os.Open(e.path)
	return f, name, err
}

// ExportSent: all of that ZIP went out. It's deleted soon; not at once, as
// the server can't see whether the browser saved it.
func (u *UserState) ExportSent(id string) {
	m, uid := u.m, u.user().ID
	soon := time.Now().Add(exportAfter - exportKeep)
	m.exportMu.Lock()
	if e := m.findExport(uid, id); e != nil {
		if fi, err := os.Stat(e.path); err == nil && fi.ModTime().After(soon) { // else it goes even sooner
			if err := os.Chtimes(e.path, soon, soon); err != nil {
				log.Printf("export: %v", err)
			}
		}
	}
	m.exportMu.Unlock()
	u.SendExports()
}

// DeleteExport deletes one of the user's finished ZIPs.
func (u *UserState) DeleteExport(id string) error {
	m, uid := u.m, u.user().ID
	m.exportMu.Lock()
	var err error
	if e := m.findExport(uid, id); e != nil {
		if err = os.Remove(e.path); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	m.exportMu.Unlock()
	u.SendExports()
	return err
}

// dropExports deletes the ZIPs, finished or being built, that can hold
// history that was just deleted: of one network (and those of all networks),
// or with net 0 every ZIP of the user. userID 0 = everyone's.
func (m *Manager) dropExports(userID, net int64) {
	hit := func(k exportKey) bool {
		return (userID == 0 || k.user == userID) && (net == 0 || k.net == 0 || k.net == net)
	}
	m.exportMu.Lock()
	gone := map[int64]bool{}
	for k, job := range m.exports {
		if hit(k) {
			job.cancel()
			delete(m.exports, k)
			gone[k.user] = true
		}
	}
	for _, f := range exportFiles(m.exportDir()) {
		if hit(f.exportKey) {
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
		u.SendExports()
	}
}

func exportFiles(dir string) []exportFile {
	ents, _ := os.ReadDir(dir) // none yet: no files
	var out []exportFile
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".zip")
		name, stamp, _ := strings.Cut(name, "_")
		part := strings.Split(name, "-")
		if !ok || stamp == "" || len(part) != 3 {
			continue
		}
		var n [3]int64
		var err error
		for i := range part {
			if n[i], err = strconv.ParseInt(part[i], 10, 64); err != nil {
				break
			}
		}
		if err == nil {
			out = append(out, exportFile{exportKey{n[0], n[1]}, n[2], stamp, filepath.Join(dir, e.Name())})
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
	left, _ := filepath.Glob(filepath.Join(m.exportDir(), "*.tmp"))
	old, _ := filepath.Glob(filepath.Join(m.exportDir(), "*.zip"))
	for _, p := range old { // named "<user id>.zip" for a short while in 0.2.3's development
		if !strings.Contains(filepath.Base(p), "_") {
			left = append(left, p)
		}
	}
	for _, p := range left {
		os.Remove(p)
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

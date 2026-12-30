package core

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

type exportRig struct {
	m    *Manager
	u    map[string]*UserState
	bufs map[string]int64 // "alice net #c" → buffer id
}

func newExportRig(t *testing.T) *exportRig {
	t.Helper()
	ctx, dir := context.Background(), t.TempDir()
	cfg := &config.Config{}
	cfg.Uploads.Dir = filepath.Join(dir, "up")
	r := &exportRig{guestManager(t, filepath.Join(dir, "t.db"), cfg), map[string]*UserState{}, map[string]int64{}}
	for _, name := range []string{"alice", "bob"} {
		id, err := r.m.store.CreateUser(ctx, name, "x", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, net := range []string{"Net", "net"} { // one folder on Windows
			n := &store.Network{UserID: id, Name: net, Host: "h", Port: 1}
			if err := r.m.store.CreateNetwork(ctx, n); err != nil {
				t.Fatal(err)
			}
			for _, ch := range []string{"#c", "a/b", "quiet"} {
				b := &store.Buffer{NetworkID: n.ID, Name: ch, Kind: "channel"}
				if err := r.m.store.CreateBuffer(ctx, b, ch); err != nil {
					t.Fatal(err)
				}
				r.bufs[name+" "+net+" "+ch] = b.ID
				if ch != "quiet" {
					r.say(b.ID, 1700000000000, name+" in "+net+" "+ch)
				}
			}
		}
		usr, err := r.m.store.UserByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if r.u[name], err = r.m.User(usr); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *exportRig) say(buf, at int64, text string) {
	r.m.store.AddMessage(context.Background(), &store.Message{BufferID: buf, Time: at, Type: "message", Nick: "nick", Text: text})
}

// wait returns the user's ZIPs once none is being built.
func (r *exportRig) wait(t *testing.T, u *UserState) []ExportFile {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		files := u.Exports()
		if !slices.ContainsFunc(files, func(f ExportFile) bool { return !f.Ready }) {
			return files
		}
	}
	t.Fatal("the export never finished")
	return nil
}

func prepare(t *testing.T, u *UserState, nets ...int64) {
	t.Helper()
	for _, n := range nets {
		if err := u.PrepareExport(n, ""); err != nil {
			t.Fatal(err)
		}
	}
}

// netID is the network a buffer is on.
func (r *exportRig) netID(u *UserState, buf string) int64 {
	_, b := u.findBuffer(r.bufs[buf])
	return b.NetworkID
}

// names: the ZIPs without their time, e.g. "All Net".
func names(files []ExportFile) string {
	var out []string
	for _, f := range files {
		n, _, _ := strings.Cut(f.Name, "-")
		out = append(out, n)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestExportZip(t *testing.T) {
	r := newExportRig(t)
	alice := r.u["alice"]
	// more than one batch, many lines with the same time
	c := r.bufs["alice Net #c"]
	for i := range exportBatch*2 + 5 {
		r.say(c, 1700000001000+int64(i/700), fmt.Sprintf("line %d", i))
	}
	r.m.store.AddMessage(context.Background(), &store.Message{BufferID: c, Time: 1700000002000, Type: "message", Nick: "troll", Text: "ignored", Ignored: "troll!*@*"})
	bufs, err := r.m.store.Buffers(context.Background(), r.netID(alice, "alice Net #c"))
	if err != nil {
		t.Fatal(err)
	}
	srv := bufs[slices.IndexFunc(bufs, func(b *store.Buffer) bool { return b.Kind == "server" })]
	r.m.store.AddMessage(context.Background(), &store.Message{BufferID: srv.ID, Time: 1700000002000, Type: "message", Nick: "troll", Text: "psst", Ignored: "troll!*@*"})
	if l := alice.Exports(); len(l) != 0 {
		t.Fatalf("before: %+v", l)
	}
	prepare(t, alice, 0)
	l := r.wait(t, alice)
	if len(l) != 1 {
		t.Fatalf("%+v", l)
	}
	i := l[0]
	if left := time.Until(time.UnixMilli(i.Expires)); i.Size == 0 || left < 23*time.Hour || left > exportKeep || !regexp.MustCompile(`^All-\d{8}-\d{6}\.zip$`).MatchString(i.Name) {
		t.Fatalf("info %+v", i)
	}
	f, name, err := alice.OpenExport(i.ID)
	if err != nil || name != i.Name {
		t.Fatal(name, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	z, err := zip.NewReader(f, fi.Size())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range z.File {
		rc, err := e.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		got[e.Name] = string(b)
	}
	secret := ""
	for name, s := range got {
		if strings.Contains(s, "psst") {
			secret = name + ": " + s
		}
	}
	if stamp := time.UnixMilli(1700000002000).Format("2006-01-02 15:04:05"); !strings.HasSuffix(secret, ".txt: "+stamp+" (private message) <troll> psst\n") || strings.Contains(secret, "#c") {
		t.Errorf("ignored private message: %q", secret)
	}
	if len(got) != 5 {
		t.Errorf("files: %d, want 5 (none for the quiet channel)", len(got))
	}
	for name, want := range map[string]string{"Net/#c.txt": "alice in Net #c", "Net/a_b.txt": "alice in Net a/b", "net (2)/#c.txt": "alice in net #c", "net (2)/a_b.txt": "alice in net a/b"} {
		stamp := time.UnixMilli(1700000000000).Format("2006-01-02 15:04:05")
		if !strings.HasPrefix(got[name], stamp+" <nick> "+want+"\n") {
			t.Errorf("%s: %.80q", name, got[name])
		}
	}
	lines := strings.Split(strings.TrimSpace(got["Net/#c.txt"]), "\n")[1:]
	if len(lines) != exportBatch*2+6 {
		t.Fatalf("%d lines", len(lines))
	}
	if last := lines[len(lines)-1]; !strings.HasSuffix(last, " <troll> ignored") {
		t.Errorf("ignored line: %q", last)
	}
	lines = lines[:len(lines)-1]
	for i, l := range lines {
		if !strings.HasSuffix(l, fmt.Sprintf("<nick> line %d", i)) {
			t.Fatalf("line %d is %q", i, l)
		}
	}

	// sent: an hour left, not more; another user's is untouched
	bob := r.u["bob"]
	prepare(t, bob, 0)
	theirs := r.wait(t, bob)[0].ID
	if theirs != i.ID { // same second: the ID alone is never enough
		if _, _, err := bob.OpenExport(i.ID); err == nil {
			t.Error("bob opened alice's")
		}
	}
	alice.ExportSent(i.ID)
	if left := time.Until(time.UnixMilli(alice.Exports()[0].Expires)); left > exportAfter || left < exportAfter-time.Minute {
		t.Errorf("after the download: %v left", left)
	}
	old := time.Now().Add(-exportKeep)
	path := r.m.findExport(alice.User.ID, i.ID).path
	os.Chtimes(path, old, old)
	if l := alice.Exports(); len(l) != 0 {
		t.Errorf("expired but offered: %+v", l)
	}
	if _, _, err := alice.OpenExport(i.ID); err == nil {
		t.Error("expired but opened")
	}
	r.m.expireExports()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("expired but still there")
	}
	if l := bob.Exports(); len(l) != 1 || time.Until(time.UnixMilli(l[0].Expires)) < 23*time.Hour {
		t.Errorf("bob's: %+v", l)
	}
}

func TestExportNetwork(t *testing.T) {
	r := newExportRig(t)
	alice := r.u["alice"]
	one, two := r.netID(alice, "alice Net #c"), r.netID(alice, "alice net #c")
	if err := alice.PrepareExport(r.netID(r.u["bob"], "bob Net #c"), ""); err == nil {
		t.Error("alice prepared bob's network")
	}
	prepare(t, alice, one, two, 0, one)
	l := r.wait(t, alice)
	if got := names(l); got != "All Net net" {
		t.Fatal(got)
	}
	for _, e := range l {
		f, _, err := alice.OpenExport(e.ID)
		if err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(f, e.Size)
		if err != nil {
			t.Fatal(err)
		}
		var in []string
		for _, x := range z.File {
			in = append(in, x.Name)
		}
		f.Close()
		n, _, _ := strings.Cut(e.Name, "-")
		want := map[string]string{"Net": "Net/#c.txt Net/a_b.txt", "net": "net/#c.txt net/a_b.txt", "All": "Net/#c.txt Net/a_b.txt net (2)/#c.txt net (2)/a_b.txt"}[n]
		if got := strings.Join(in, " "); got != want {
			t.Errorf("%s: %s", n, got)
		}
	}

	// the same choice again replaces the old file
	k := exportKey{alice.User.ID, one}
	for _, f := range exportFiles(r.m.exportDir()) {
		if f.exportKey == k {
			if err := os.Rename(f.path, r.m.exportPath(k, f.start-100, f.stamp)); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := alice.Exports()[0].ID
	prepare(t, alice, one)
	l = r.wait(t, alice)
	if got := names(l); got != "All Net net" || slices.ContainsFunc(l, func(f ExportFile) bool { return f.ID == before }) {
		t.Errorf("replaced: %+v", l)
	}

	// Delete: only that one, only one's own
	for _, e := range l {
		if strings.HasPrefix(e.Name, "All") {
			if err := r.u["bob"].DeleteExport(e.ID); err != nil || len(alice.Exports()) != 3 {
				t.Errorf("bob deleting alice's: %v", err)
			}
			if err := alice.DeleteExport(e.ID); err != nil {
				t.Error(err)
			}
		}
	}
	if got := names(alice.Exports()); got != "Net net" {
		t.Errorf("after Delete: %s", got)
	}
}

// The names and lines are in the user's time zone, with daylight saving.
func TestExportTimeZone(t *testing.T) {
	r := newExportRig(t)
	alice := r.u["alice"]
	r.say(r.bufs["alice Net #c"], time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC).UnixMilli(), "summer")
	for tz, want := range map[string][2]string{
		"America/New_York": {"2023-11-14 17:13:20 ", "2025-07-01 08:00:00 "},
		"Asia/Kolkata":     {"2023-11-15 03:43:20 ", "2025-07-01 17:30:00 "},
		"../../etc/passwd": {time.UnixMilli(1700000000000).Format("2006-01-02 15:04:05 "), ""}, // the server's
	} {
		if err := alice.PrepareExport(r.netID(alice, "alice Net #c"), tz); err != nil {
			t.Fatal(err)
		}
		e := r.wait(t, alice)[0]
		f, name, err := alice.OpenExport(e.ID)
		if err != nil {
			t.Fatal(err)
		}
		if loc, err := time.LoadLocation(tz); err == nil {
			at, err := time.ParseInLocation("Net-20060102-150405.zip", name, loc)
			if err != nil || time.Since(at).Abs() > time.Minute {
				t.Errorf("%s: %s", tz, name)
			}
		}
		z, err := zip.NewReader(f, e.Size)
		if err != nil {
			t.Fatal(err)
		}
		rc, err := z.File[0].Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		f.Close()
		l := strings.Split(string(b), "\n")
		if !strings.HasPrefix(l[0], want[0]) || !strings.HasPrefix(l[1], want[1]) {
			t.Errorf("%s: %q", tz, l)
		}
	}
}

// A push tells about a finished ZIP, not about a cancelled one.
func TestExportPush(t *testing.T) {
	r := newExportRig(t)
	alice := r.u["alice"]
	q := make(chan pushPayload, 4)
	alice.mu.Lock()
	alice.pushQ = q
	alice.mu.Unlock()
	prepare(t, alice, 0)
	l := r.wait(t, alice)
	select {
	case p := <-q:
		if !p.Logs || p.Body != l[0].Name {
			t.Errorf("%+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no push")
	}
	r.m.exportSlots <- struct{}{}
	r.m.exportSlots <- struct{}{}
	prepare(t, alice, 0)
	r.m.dropExports(alice.User.ID, 0)
	<-r.m.exportSlots
	<-r.m.exportSlots
	select {
	case p := <-q:
		t.Errorf("cancelled, but %+v", p)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestExportDropped(t *testing.T) {
	r := newExportRig(t)
	alice, bob := r.u["alice"], r.u["bob"]
	one, two := r.netID(alice, "alice Net #c"), r.netID(alice, "alice net #c")
	check := func(what string, u *UserState, want string) {
		t.Helper()
		if got := names(u.Exports()); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	prepare(t, alice, 0, one, two)
	prepare(t, bob, 0)
	r.wait(t, alice)
	r.wait(t, bob)
	if _, err := alice.Purge(context.Background(), 30, "db", false, true); err != nil {
		t.Fatal(err)
	}
	check("purge", alice, "")
	check("purge, bob's", bob, "All")

	// the other network's ZIP stays
	for _, c := range []struct {
		what string
		del  func() error
		want string
	}{
		{"clear", func() error { return alice.ClearHistory(r.bufs["alice Net #c"]) }, "net"},
		{"close", func() error { return alice.CloseBuffer(r.bufs["alice Net a/b"]) }, "net"},
		{"remove", func() error { return alice.RemoveNetwork(two) }, "Net"},
	} {
		prepare(t, alice, 0, one, two)
		r.wait(t, alice)
		check("before "+c.what, alice, "All Net net")
		if err := c.del(); err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		check(c.what, alice, c.want)
	}
	r.m.dropExports(alice.User.ID, 0)
	if err := r.m.DeleteUser(bob.User.ID); err != nil {
		t.Fatal(err)
	}
	if got := exportFiles(r.m.exportDir()); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}

	// cancelled while waiting for its turn: nothing appears later
	r.m.exportSlots <- struct{}{}
	r.m.exportSlots <- struct{}{}
	prepare(t, alice, 0)
	if l := alice.Exports(); len(l) != 1 || l[0].Ready {
		t.Errorf("waiting: %+v", l)
	}
	r.m.dropExports(0, 0)
	<-r.m.exportSlots
	<-r.m.exportSlots
	check("cancelled", alice, "")

	// a full disk: no ZIP, and no temporary file either
	was := exportMinFree
	exportMinFree = 1 << 62
	defer func() { exportMinFree = was }()
	if _, ok := diskFree(t.TempDir()); ok {
		prepare(t, alice, 0)
		r.wait(t, alice)
		time.Sleep(200 * time.Millisecond) // the job removes its file just after the list changes
		if ents, _ := os.ReadDir(r.m.exportDir()); len(ents) != 0 {
			t.Errorf("full disk: %v left", ents)
		}
	}
}

func TestExportName(t *testing.T) {
	for in, want := range map[string]string{"#Chan": "#Chan", "": "_", "..": "_", "a/../b": "a_.._b", "CON": "_CON", "com1.x": "_com1.x", "nick|away": "nick_away", "x. ": "x", "#é": "#é", "a\x03b": "a_b"} {
		if got := exportName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	e := exportNames{}
	if a, b, c := e.pick("#A"), e.pick("#a"), e.pick("#A"); a != "#A" || b != "#a (2)" || c != "#A (3)" {
		t.Error(a, b, c)
	}
}

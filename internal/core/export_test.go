package core

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

func (r *exportRig) wait(t *testing.T, u *UserState) ExportInfo {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if i := u.ExportInfo(); i.State != "building" {
			return i
		}
	}
	t.Fatal("the export never finished")
	return ExportInfo{}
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
	if i := alice.ExportInfo(); i.State != "" {
		t.Fatalf("before: %+v", i)
	}
	alice.PrepareExport()
	i := r.wait(t, alice)
	if left := time.Until(time.UnixMilli(i.Expires)); i.State != "ready" || i.Size == 0 || left < 23*time.Hour || left > exportKeep {
		t.Fatalf("info %+v", i)
	}
	f, fi, err := alice.OpenExport()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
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
	if len(got) != 4 {
		t.Errorf("files: %d, want 4 (none for the quiet channel)", len(got))
	}
	for name, want := range map[string]string{"Net/#c.txt": "alice in Net #c", "Net/a_b.txt": "alice in Net a/b", "net (2)/#c.txt": "alice in net #c", "net (2)/a_b.txt": "alice in net a/b"} {
		stamp := time.UnixMilli(1700000000000).Format("2006-01-02 15:04:05")
		if !strings.HasPrefix(got[name], stamp+" <nick> "+want+"\n") {
			t.Errorf("%s: %.80q", name, got[name])
		}
	}
	lines := strings.Split(strings.TrimSpace(got["Net/#c.txt"]), "\n")[1:]
	if len(lines) != exportBatch*2+5 {
		t.Fatalf("%d lines", len(lines))
	}
	for i, l := range lines {
		if !strings.HasSuffix(l, fmt.Sprintf("<nick> line %d", i)) {
			t.Fatalf("line %d is %q", i, l)
		}
	}

	// sent: an hour left, not more; another user's is untouched
	r.u["bob"].PrepareExport()
	r.wait(t, r.u["bob"])
	alice.ExportSent(fi)
	if left := time.Until(time.UnixMilli(alice.ExportInfo().Expires)); left > exportAfter || left < exportAfter-time.Minute {
		t.Errorf("after the download: %v left", left)
	}
	old := time.Now().Add(-exportKeep)
	os.Chtimes(r.m.exportPath(alice.User.ID), old, old)
	if i := alice.ExportInfo(); i.State != "" {
		t.Errorf("expired but offered: %+v", i)
	}
	r.m.expireExports()
	if _, err := os.Stat(r.m.exportPath(alice.User.ID)); !os.IsNotExist(err) {
		t.Error("expired but still there")
	}
	if i := r.u["bob"].ExportInfo(); i.State != "ready" {
		t.Errorf("bob's: %+v", i)
	}
}

func TestExportDropped(t *testing.T) {
	r := newExportRig(t)
	alice, bob := r.u["alice"], r.u["bob"]
	for _, u := range []*UserState{alice, bob} {
		u.PrepareExport()
		r.wait(t, u)
	}
	if _, err := alice.Purge(context.Background(), 30, "db", false, true); err != nil {
		t.Fatal(err)
	}
	if a, b := alice.ExportInfo().State, bob.ExportInfo().State; a != "" || b != "ready" {
		t.Errorf("after alice's purge: %q, %q", a, b)
	}
	_, b := alice.findBuffer(r.bufs["alice net #c"])
	for what, del := range map[string]func() error{
		"clear":  func() error { return alice.ClearHistory(r.bufs["alice Net #c"]) },
		"close":  func() error { return alice.CloseBuffer(r.bufs["alice Net a/b"]) },
		"remove": func() error { return alice.RemoveNetwork(b.NetworkID) },
	} {
		alice.PrepareExport()
		if i := r.wait(t, alice); i.State != "ready" {
			t.Fatalf("%s: %+v", what, i)
		}
		if err := del(); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if i := alice.ExportInfo(); i.State != "" {
			t.Errorf("%s: the ZIP is still there", what)
		}
	}
	if err := r.m.DeleteUser(bob.User.ID); err != nil {
		t.Fatal(err)
	}
	if got := exportFiles(r.m.exportDir()); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}

	// cancelled while waiting for its turn: nothing appears later
	r.m.exportSlots <- struct{}{}
	r.m.exportSlots <- struct{}{}
	alice.PrepareExport()
	if i := alice.ExportInfo(); i.State != "building" {
		t.Errorf("waiting: %+v", i)
	}
	r.m.dropExports(0)
	<-r.m.exportSlots
	<-r.m.exportSlots
	if i := alice.ExportInfo(); i.State != "" {
		t.Errorf("cancelled: %+v", i)
	}

	// a full disk: no ZIP, and no temporary file either
	was := exportMinFree
	exportMinFree = 1 << 62
	defer func() { exportMinFree = was }()
	if _, ok := diskFree(t.TempDir()); ok {
		alice.PrepareExport()
		r.wait(t, alice)
		if ents, _ := os.ReadDir(r.m.exportDir()); len(ents) != 0 {
			// the job removes its file just after the state changes
			time.Sleep(200 * time.Millisecond)
			if ents, _ = os.ReadDir(r.m.exportDir()); len(ents) != 0 {
				t.Errorf("full disk: %v left", ents)
			}
		}
	}
}

func TestWriteLogOwnOnly(t *testing.T) {
	r := newExportRig(t)
	id := r.bufs["alice Net a/b"]
	var b bytes.Buffer
	if err := r.u["alice"].WriteLog(context.Background(), &b, id); err != nil || !strings.HasSuffix(b.String(), "<nick> alice in Net a/b\n") {
		t.Errorf("own: %v %q", err, b.String())
	}
	if n := r.u["alice"].LogName(id); n != "a_b" {
		t.Errorf("name %q", n)
	}
	b.Reset()
	if err := r.u["bob"].WriteLog(context.Background(), &b, id); err == nil || b.Len() != 0 || r.u["bob"].LogName(id) != "" {
		t.Errorf("bob got alice's log: %q", b.String())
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

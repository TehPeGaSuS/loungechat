package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The answer to a typed /away or /back goes to the tab it was typed in;
// auto-away's stays in the server tab.
func TestAwayReplyTab(t *testing.T) {
	n, b, _, feed, msgs := multiRig(t)
	say := func(text string) {
		t.Helper()
		if err := n.u.Input(b.ID, text, ""); err != nil {
			t.Fatal(err)
		}
	}
	say("/away lunch")
	feed(":s 306 me :You have been marked as being away")
	say("/away")
	feed(":s 305 me :You are no longer marked as being away")
	feed(":s 306 me :auto-away") // nobody typed this one
	got := msgs()
	if len(got) != 2 || got[0].Type != "status" || got[1].Type != "status" || got[1].Text != "You are no longer marked as being away" {
		t.Errorf("%+v", got)
	}
	l, _ := n.u.m.store.History(t.Context(), n.buffers["*"].ID, 0, 100)
	if len(l) != 1 || l[0].Type != "away" {
		t.Errorf("server tab: %+v", l)
	}
}

func TestExportFails(t *testing.T) {
	r := newExportRig(t)
	alice := r.u["alice"]
	dir := r.m.exportDir()
	os.MkdirAll(filepath.Dir(dir), 0o700)
	os.RemoveAll(dir)
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // can't be made
		t.Fatal(err)
	}
	c := alice.Attach("1.2.3.4")
	if err := alice.PrepareExport(0, ""); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case e := <-c.C:
			if e.Type == "export" && e.Export.Failed {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("not told")
		}
	}
}

package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneMessages(t *testing.T) {
	ctx := context.Background()
	s, err := testStore(t)
	if err != nil {
		t.Fatal(err)
	}
	uid, err := s.CreateUser(ctx, "alice", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	n := &Network{UserID: uid, Name: "Net", Host: "irc.example.org", Port: 6697}
	if err := s.CreateNetwork(ctx, n); err != nil {
		t.Fatal(err)
	}
	busy := &Buffer{NetworkID: n.ID, Name: "#busy", Kind: "channel"}
	quiet := &Buffer{NetworkID: n.ID, Name: "#quiet", Kind: "channel"}
	for _, b := range []*Buffer{busy, quiet} {
		if err := s.CreateBuffer(ctx, b, b.Name); err != nil {
			t.Fatal(err)
		}
	}
	day := int64(24 * time.Hour / time.Millisecond)
	now := time.Now().UnixMilli()
	// #busy: 5000 lines 10 days old + 10 new ones; #quiet: 3 old lines
	for i := 0; i < 5000; i++ {
		s.AddMessage(ctx, &Message{BufferID: busy.ID, Time: now - 10*day + int64(i), Type: "message", Nick: "x", Text: "old"})
	}
	for i := 0; i < 10; i++ {
		s.AddMessage(ctx, &Message{BufferID: busy.ID, Time: now - int64(i), Type: "message", Nick: "x", Text: "new"})
	}
	for i := 0; i < 3; i++ {
		s.AddMessage(ctx, &Message{BufferID: quiet.ID, Time: now - 10*day, Type: "message", Nick: "x", Text: "old"})
	}
	wouldGo, all, size, err := s.CountPrunable(ctx, 0, now-7*day, 20)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := s.PruneMessages(ctx, 0, now-7*day, 20)
	if wouldGo != removed || all <= wouldGo || size <= 0 {
		t.Errorf("preview said %d of %d lines, %d bytes; %d removed", wouldGo, all, size, removed)
	}
	if err != nil {
		t.Fatal(err)
	}
	count := func(b int64) (n int) {
		s.queryRow(ctx, `SELECT COUNT(*) FROM messages WHERE buffer_id = ?`, b).Scan(&n)
		return
	}
	// busy keeps its 10 new lines plus 10 old ones (to reach keep=20)
	if got := count(busy.ID); got != 20 || removed != 4990 {
		t.Fatalf("busy: %d left, %d removed; want 20 left, 4990 removed", got, removed)
	}
	if got := count(quiet.ID); got != 3 {
		t.Fatalf("quiet: %d left, want 3 (under keep_lines)", got)
	}
	// keep=0: everything old goes
	removed, _ = s.PruneMessages(ctx, 0, now-7*day, 0)
	if count(busy.ID) != 10 || count(quiet.ID) != 0 || removed != 13 {
		t.Fatalf("keep=0: busy %d quiet %d removed %d", count(busy.ID), count(quiet.ID), removed)
	}
}

// testStore opens a fresh SQLite database, or PostgreSQL when LC_TEST_PG is
// set to a DSN (its tables are dropped first).
func testStore(t *testing.T) (*Store, error) {
	dsn := os.Getenv("LC_TEST_PG")
	if dsn == "" {
		return Open("sqlite", filepath.Join(t.TempDir(), "t.db"))
	}
	s, err := Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	s.exec(context.Background(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	s.db.Close()
	return Open("postgres", dsn)
}

package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// undo has what takes back the newest migrations, newest first. The one
// that lowercases usernames only changes data.
var undo = [][]string{
	// SQLite can't drop a column with a foreign key
	{`DROP INDEX messages_unread_highlight`, `DROP TABLE push_subs`,
		`CREATE TABLE push_subs (id BIGINT, user_id BIGINT, endpoint TEXT, p256dh TEXT, auth TEXT, label TEXT, created BIGINT)`},
	{`ALTER TABLE requests DROP COLUMN channel`, `ALTER TABLE requests DROP COLUMN memo`},
	{`DROP TABLE requests`},
	{`DROP TABLE addr_ok`, `DROP TABLE user_addrs`},
	{`DROP TABLE invites`, `ALTER TABLE users DROP COLUMN note`},
	{`ALTER TABLE users DROP COLUMN last_used`, `ALTER TABLE users DROP COLUMN idle_from`, `DROP TABLE server_state`},
	{},
}

// undoMigrations makes the database look like one from n migrations ago.
func undoMigrations(t *testing.T, s *Store, n int) {
	t.Helper()
	for _, qs := range undo[:n] {
		for _, q := range qs {
			if _, err := s.exec(context.Background(), q); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := s.exec(context.Background(), `UPDATE schema_version SET version = ?`, len(migrations)-n); err != nil {
		t.Fatal(err)
	}
}

// Accounts from before last_used was recorded, on SQLite and PostgreSQL.
func TestUsedMigration(t *testing.T) {
	ctx := context.Background()
	driver, dsn := "postgres", os.Getenv("LC_TEST_PG")
	if dsn == "" {
		driver, dsn = "sqlite", filepath.Join(t.TempDir(), "u.db")
	} else if s, err := testStore(t); err != nil { // empties it
		t.Fatal(err)
	} else {
		s.Close()
	}
	s, err := Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateUser(ctx, "session", "h", false)
	b, _ := s.CreateUser(ctx, "none", "h", false)
	for _, q := range []string{
		`INSERT INTO sessions (token, user_id, created_at, last_seen, ip, user_agent) SELECT 'x', id, 1, 5000, '', '' FROM users WHERE username = 'session'`,
	} {
		if _, err := s.exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	undoMigrations(t, s, 6)
	s.Close()
	if s, err = Open(driver, dsn); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	if err := s.RunningAt(ctx, now, time.Hour); err != nil {
		t.Fatal(err)
	}
	check := func(what string, id, used, idle int64) {
		t.Helper()
		if u, err := s.UserByID(ctx, id); err != nil || u.LastUsed != used || u.IdleSince() != idle {
			t.Errorf("%s: %+v %v, want used %d idle %d", what, u, err, used, idle)
		}
	}
	ms := now.UnixMilli()
	check("session", a, 5000, ms)
	check("none", b, -1, ms)
	// running normally, then off for 10 hours
	hour := time.Hour.Milliseconds()
	for _, h := range []int64{1, 2, 12} {
		if err := s.RunningAt(ctx, now.Add(time.Duration(h)*time.Hour), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	check("after a gap", b, -1, ms+10*hour)
}

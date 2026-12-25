package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUsernameCase(t *testing.T) {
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
	id, err := s.CreateUser(ctx, "Alice", "h", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"alice", "Alice", "ALICE"} {
		if u, err := s.UserByName(ctx, n); err != nil || u.ID != id || u.Username != "alice" {
			t.Errorf("%s: %+v %v", n, u, err)
		}
		if _, err := s.CreateUser(ctx, n, "h", false); !errors.Is(err, ErrUserExists) {
			t.Errorf("created %s again: %v", n, err)
		}
	}
	if err := s.SetPassword(ctx, "ALICE", "new"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserBindIP(ctx, "Alice", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByName(ctx, "alice"); u.PasswordHash != "new" || u.BindIP != "192.0.2.1" {
		t.Errorf("%+v", u)
	}
	if err := s.SetPassword(ctx, "nobody", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}

	// a database from before: Carol alone, and the pair Bob/bob
	last := len(migrations) - 2
	for _, q := range []string{`ALTER TABLE users DROP COLUMN last_used`, `ALTER TABLE users DROP COLUMN idle_from`, `DROP TABLE server_state`} {
		if _, err := s.exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.exec(ctx, `INSERT INTO users (username, password_hash, created_at) VALUES ('Carol', 'c', 1), ('Bob', 'B', 1), ('bob', 'b', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.exec(ctx, `UPDATE schema_version SET version = ?`, last); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(driver, dsn); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for ask, want := range map[string]string{"Carol": "carol", "carol": "carol", "Bob": "Bob", "bob": "bob"} {
		if u, err := s.UserByName(ctx, ask); err != nil || u.Username != want {
			t.Errorf("after the update %s: %+v %v", ask, u, err)
		}
	}
	// with only Bob left, bob finds him and can't be created next to him
	b, _ := s.UserByName(ctx, "bob")
	if err := s.DeleteUser(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if u, err := s.UserByName(ctx, "bob"); err != nil || u.Username != "Bob" {
		t.Errorf("%+v %v", u, err)
	}
	if _, err := s.CreateUser(ctx, "bob", "h", false); !errors.Is(err, ErrUserExists) {
		t.Errorf("created bob next to Bob: %v", err)
	}
}

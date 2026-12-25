package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// When accounts were last used, and since when an unused one counts as
// unused. last_used: 0 = never, -1 = not known (accounts from before this
// was recorded). idle_from: creation, or later when something happened that
// starts the count again (an admin lifted a suspension, a new password…).

// IdleSince is when the time without use started (unix ms).
func (u *User) IdleSince() int64 { return max(u.LastUsed, u.IdleFrom) }

// MarkUsed notes that the user is here now.
func (s *Store) MarkUsed(ctx context.Context, userID int64) error {
	_, err := s.exec(ctx, `UPDATE users SET last_used = ? WHERE id = ?`, nowMs(), userID)
	return err
}

// RunningAt is called regularly while people can log in. Time when they
// couldn't (the server was off, or an old backup was restored) is a gap of
// more than maxGap between calls, and doesn't count as time without use.
func (s *Store) RunningAt(ctx context.Context, now time.Time, maxGap time.Duration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ms := now.UnixMilli()
	var last int64
	err = tx.QueryRowContext(ctx, `SELECT last_run FROM server_state`).Scan(&last)
	switch {
	case errors.Is(err, sql.ErrNoRows): // first time: everyone starts counting now
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO server_state (last_run) VALUES (?)`), ms); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE users SET idle_from = ?`), ms); err != nil {
			return err
		}
		return tx.Commit()
	case err != nil:
		return err
	}
	if gap := ms - last; gap > maxGap.Milliseconds() {
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE users SET idle_from = CASE WHEN last_used > idle_from THEN last_used ELSE idle_from END + ?`), gap); err != nil {
			return err
		}
	}
	// nothing starts in the future (accounts made while the server was off,
	// a clock that was wrong)
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE users SET idle_from = ? WHERE idle_from > ?`), ms, ms); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE server_state SET last_run = ?`), ms); err != nil {
		return err
	}
	return tx.Commit()
}

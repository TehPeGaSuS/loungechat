package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// Invite links: each lets one person create an account. Only a hash of the
// token is kept, so a copy of the database can't be used to sign up.

// ErrInvite: the link doesn't exist, was used or revoked, or is too old.
var ErrInvite = errors.New("invite not valid")

type Invite struct {
	ID        int64  `json:"id"`
	Note      string `json:"note"` // for admins; the account gets it
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

func inviteHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Store) CreateInvite(ctx context.Context, token, note string, expires time.Time) (int64, error) {
	var id int64
	err := s.queryRow(ctx, `INSERT INTO invites (token_hash, note, created_at, expires_at) VALUES (?, ?, ?, ?) RETURNING id`,
		inviteHash(token), note, nowMs(), expires.UnixMilli()).Scan(&id)
	return id, err
}

// OpenInvites are the ones that can still be used, newest first.
func (s *Store) OpenInvites(ctx context.Context) ([]Invite, error) {
	rows, err := s.query(ctx, `SELECT id, note, created_at, expires_at FROM invites WHERE used_at = 0 AND expires_at > ? ORDER BY id DESC`, nowMs())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var i Invite
		if err := rows.Scan(&i.ID, &i.Note, &i.CreatedAt, &i.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// InviteByToken returns ErrInvite unless the link can still be used.
func (s *Store) InviteByToken(ctx context.Context, token string) (*Invite, error) {
	i := &Invite{}
	err := s.queryRow(ctx, `SELECT id, note, created_at, expires_at FROM invites WHERE token_hash = ? AND used_at = 0 AND expires_at > ?`,
		inviteHash(token), nowMs()).Scan(&i.ID, &i.Note, &i.CreatedAt, &i.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvite
	}
	return i, err
}

// RevokeInvite deletes an unused invite.
func (s *Store) RevokeInvite(ctx context.Context, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM invites WHERE id = ? AND used_at = 0`, id)
	return err
}

// PruneInvites forgets unused invites that expired before the cutoff. Those
// for a request stay as long as it does: they get a new link by asking again.
func (s *Store) PruneInvites(ctx context.Context, cutoff time.Time) error {
	_, err := s.exec(ctx, `DELETE FROM invites WHERE used_at = 0 AND expires_at < ? AND id NOT IN (SELECT invite_id FROM requests)`, cutoff.UnixMilli())
	return err
}

// RedeemInvite uses up an invite and creates its account, both or neither:
// a link makes one account however many requests come in at once.
func (s *Store) RedeemInvite(ctx context.Context, token, username, hash string) (int64, error) {
	username = strings.ToLower(username)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := nowMs()
	var invite int64
	var note string
	err = tx.QueryRowContext(ctx, s.q(`UPDATE invites SET used_at = ? WHERE token_hash = ? AND used_at = 0 AND expires_at > ? RETURNING id, note`),
		now, inviteHash(token), now).Scan(&invite, &note)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInvite
	} else if err != nil {
		return 0, err
	}
	var id int64
	// no row when the name is taken, also by one created this moment
	err = tx.QueryRowContext(ctx, s.q(`INSERT INTO users (username, password_hash, admin, created_at, idle_from, note)
		SELECT ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users WHERE LOWER(username) = ?)
		ON CONFLICT (username) DO NOTHING RETURNING id`), username, hash, false, now, now, note, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrUserExists
	} else if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE invites SET user_id = ? WHERE id = ?`), id, invite); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// SetNote changes what admins noted about an account.
func (s *Store) SetNote(ctx context.Context, userID int64, note string) error {
	_, err := s.exec(ctx, `UPDATE users SET note = ? WHERE id = ?`, note, userID)
	return err
}

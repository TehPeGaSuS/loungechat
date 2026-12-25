package store

import (
	"context"
	"time"
)

// The addresses accounts were used from, to notice one person with several.
// An IPv6 one is the /64, see core/sameaddr.go.

// NoteAddr records that a user came from an address now.
func (s *Store) NoteAddr(ctx context.Context, userID int64, addr string) error {
	_, err := s.exec(ctx, `INSERT INTO user_addrs (user_id, addr, last_seen) VALUES (?, ?, ?)
		ON CONFLICT (user_id, addr) DO UPDATE SET last_seen = excluded.last_seen`, userID, addr, nowMs())
	return err
}

// SharedAddr: Other was used from an address UserID was used from too.
type SharedAddr struct {
	UserID int64  `json:"-"`
	Other  int64  `json:"userId"`
	Name   string `json:"username"` // Other's
	Addr   string `json:"addr"`     // the latest one they share
	Time   int64  `json:"time"`     // when Other last used it
	OK     bool   `json:"ok"`       // an admin said these two are fine
}

// SharedAddrs lists each pair from both sides, once per pair and side.
func (s *Store) SharedAddrs(ctx context.Context) ([]SharedAddr, error) {
	rows, err := s.query(ctx, `SELECT a.user_id, b.user_id, u.username, a.addr, b.last_seen,
			EXISTS (SELECT 1 FROM addr_ok o WHERE (o.user_a = a.user_id AND o.user_b = b.user_id) OR (o.user_a = b.user_id AND o.user_b = a.user_id))
		FROM user_addrs a JOIN user_addrs b ON b.addr = a.addr AND b.user_id <> a.user_id JOIN users u ON u.id = b.user_id
		ORDER BY a.user_id, u.username, b.user_id, b.last_seen DESC, a.addr`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedAddr
	for rows.Next() {
		var x SharedAddr
		if err := rows.Scan(&x.UserID, &x.Other, &x.Name, &x.Addr, &x.Time, &x.OK); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && out[n-1].UserID == x.UserID && out[n-1].Other == x.Other {
			continue // an older address of the same two
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SetAddrOK stops (or starts again) the warning about two accounts.
func (s *Store) SetAddrOK(ctx context.Context, a, b int64, ok bool) error {
	if a > b {
		a, b = b, a
	}
	q := `DELETE FROM addr_ok WHERE user_a = ? AND user_b = ?`
	if ok {
		q = `INSERT INTO addr_ok (user_a, user_b) VALUES (?, ?) ON CONFLICT (user_a, user_b) DO NOTHING`
	}
	_, err := s.exec(ctx, q, a, b)
	return err
}

// PruneAddrs forgets addresses not used since the cutoff.
func (s *Store) PruneAddrs(ctx context.Context, cutoff time.Time) error {
	_, err := s.exec(ctx, `DELETE FROM user_addrs WHERE last_seen <= ?`, cutoff.UnixMilli())
	return err
}

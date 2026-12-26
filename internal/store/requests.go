package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Account requests made on IRC with !request, see core/requests.go.

const (
	RequestOpen     = "open"
	RequestApproved = "approved"
	RequestDenied   = "denied"

	MemoSent = "sent"
)

type Request struct {
	ID         int64  `json:"id"`
	Network    string `json:"network"` // its name then, in the bot's account
	NetworkID  int64  `json:"networkId"`
	Nick       string `json:"nick"`
	Userhost   string `json:"userhost"`
	Account    string `json:"account"`    // services account
	Registered int64  `json:"registered"` // unix ms; 0 = couldn't be read
	Info       string `json:"info"`       // what services said about the account
	Message    string `json:"message"`    // what came after !request
	CreatedAt  int64  `json:"createdAt"`
	Status     string `json:"status"`
	DecidedAt  int64  `json:"decidedAt"`
	DecidedBy  string `json:"decidedBy"`
	Reason     string `json:"reason"`
	Block      bool   `json:"block"`  // denied for good
	ToldAt     int64  `json:"toldAt"` // when they got the answer; 0 = not yet
	Channel    string `json:"-"`      // where they asked, "" = in private
	Memo       string `json:"memo"`   // MemoSent, or why it wasn't; "" = none tried
	InviteID   int64  `json:"-"`
	Username   string `json:"username"` // the account made with the invite, "" = none
}

const requestCols = `r.id, r.network, r.network_id, r.nick, r.userhost, r.account, r.registered_at, r.info, r.message, r.created_at, r.status,
	r.decided_at, r.decided_by, r.reason, r.block, r.told_at, r.invite_id, r.channel, r.memo, COALESCE(u.username, '')
	FROM requests r LEFT JOIN invites i ON i.id = r.invite_id LEFT JOIN users u ON u.id = i.user_id`

func scanRequest(scan func(...any) error) (*Request, error) {
	r := &Request{}
	err := scan(&r.ID, &r.Network, &r.NetworkID, &r.Nick, &r.Userhost, &r.Account, &r.Registered, &r.Info, &r.Message, &r.CreatedAt, &r.Status,
		&r.DecidedAt, &r.DecidedBy, &r.Reason, &r.Block, &r.ToldAt, &r.InviteID, &r.Channel, &r.Memo, &r.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func (s *Store) CreateRequest(ctx context.Context, r *Request) error {
	r.CreatedAt, r.Status = nowMs(), RequestOpen
	return s.queryRow(ctx, `INSERT INTO requests (network, network_id, network_key, nick, userhost, account, account_key, registered_at, info, message, created_at, status, channel)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, r.Network, r.NetworkID, strings.ToLower(r.Network), r.Nick, r.Userhost, r.Account, strings.ToLower(r.Account),
		r.Registered, r.Info, r.Message, r.CreatedAt, r.Status, r.Channel).Scan(&r.ID)
}

func (s *Store) Request(ctx context.Context, id int64) (*Request, error) {
	return scanRequest(s.queryRow(ctx, `SELECT `+requestCols+` WHERE r.id = ?`, id).Scan)
}

// LastRequest is the newest one of a services account on a network, which may
// have been renamed since, or removed and added again.
func (s *Store) LastRequest(ctx context.Context, networkID int64, network, account string) (*Request, error) {
	return scanRequest(s.queryRow(ctx, `SELECT `+requestCols+` WHERE (r.network_id = ? OR r.network_key = ?) AND r.account_key = ? ORDER BY r.id DESC LIMIT 1`,
		networkID, strings.ToLower(network), strings.ToLower(account)).Scan)
}

// Requests are the open ones, oldest first, then the last approved ones (and
// earlier ones of those who are waiting). Denied ones only while the person
// doesn't know yet, or when they can't ask again, so that can be lifted.
func (s *Store) Requests(ctx context.Context, decided int) ([]Request, error) {
	out := []Request{}
	add := func(rows *sql.Rows, err error) error {
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanRequest(rows.Scan)
			if err != nil {
				return err
			}
			out = append(out, *r)
		}
		return rows.Err()
	}
	if err := add(s.query(ctx, `SELECT `+requestCols+` WHERE r.status = ? ORDER BY r.id`, RequestOpen)); err != nil {
		return nil, err
	}
	return out, add(s.query(ctx, `SELECT `+requestCols+` WHERE (r.status = ? AND (r.block = ? OR r.told_at = 0)) OR (r.status = ? AND (
		r.id IN (SELECT id FROM requests WHERE status = ? ORDER BY decided_at DESC, id DESC LIMIT ?)
		OR EXISTS (SELECT 1 FROM requests o WHERE o.status = ? AND o.account_key = r.account_key AND (o.network_id = r.network_id OR o.network_key = r.network_key))))
		ORDER BY r.decided_at DESC, r.id DESC`, RequestDenied, true, RequestApproved, RequestApproved, decided, RequestOpen))
}

// UntoldRequests were answered since then, but the person doesn't know yet.
func (s *Store) UntoldRequests(ctx context.Context, since time.Time) ([]Request, error) {
	rows, err := s.query(ctx, `SELECT `+requestCols+` WHERE r.status <> ? AND r.told_at = 0 AND r.decided_at > ? ORDER BY r.decided_at`, RequestOpen, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *Store) CountOpenRequests(ctx context.Context) (n int, err error) {
	err = s.queryRow(ctx, `SELECT COUNT(*) FROM requests WHERE status = ?`, RequestOpen).Scan(&n)
	return
}

// DecideRequest returns false when somebody else already did.
func (s *Store) DecideRequest(ctx context.Context, id int64, status, by, reason string, block bool) (bool, error) {
	res, err := s.exec(ctx, `UPDATE requests SET status = ?, decided_at = ?, decided_by = ?, reason = ?, block = ? WHERE id = ? AND status = ?`,
		status, nowMs(), by, reason, block, id, RequestOpen)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// AllowRequest lets someone who was denied ask again now.
func (s *Store) AllowRequest(ctx context.Context, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM requests WHERE id = ? AND status = ?`, id, RequestDenied)
	return err
}

// RequestTold notes that the answer was sent, with the invite if there is one.
func (s *Store) RequestTold(ctx context.Context, id, inviteID int64) error {
	_, err := s.exec(ctx, `UPDATE requests SET told_at = ?, invite_id = ? WHERE id = ?`, nowMs(), inviteID, id)
	return err
}

// RequestMemo notes what became of a memo.
func (s *Store) RequestMemo(ctx context.Context, id int64, memo string) error {
	_, err := s.exec(ctx, `UPDATE requests SET memo = ? WHERE id = ?`, memo, id)
	return err
}

// PruneRequests forgets those approved before a time, and those denied before
// another one, except lasting refusals. Denied people who weren't told yet
// have as long as approved ones to come back for the answer.
func (s *Store) PruneRequests(ctx context.Context, approved, denied time.Time) error {
	_, err := s.exec(ctx, `DELETE FROM requests WHERE (status = ? AND decided_at < ?)
		OR (status = ? AND block = ? AND (decided_at < ? OR (told_at > 0 AND decided_at <= ?)))`,
		RequestApproved, approved.UnixMilli(), RequestDenied, false, approved.UnixMilli(), denied.UnixMilli())
	return err
}

// InviteExists: false once the account made with it (or the invite) is gone.
func (s *Store) InviteExists(ctx context.Context, id int64) (bool, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM invites WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

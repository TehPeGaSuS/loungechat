package core

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"strings"
	"time"

	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// MaxInviteDays is the longest an invite link can be valid.
const MaxInviteDays = 90

// ErrInvite is shown for every link that can't be used, without saying why.
var ErrInvite = errors.New(i18n.T("This invite link isn't valid: it was already used, it expired or it was revoked. Ask for a new one."))

// adminNote tidies a note about an invite or account.
func adminNote(s string) string { return oneLine(ircSafe(s)) }

// CreateInvite returns the link's token, which can't be shown again.
func (m *Manager) CreateInvite(note string, days int) (string, error) {
	token, _, err := m.newInvite(note, days)
	return token, err
}

func (m *Manager) newInvite(note string, days int) (token string, id int64, err error) {
	if days < 1 || days > MaxInviteDays {
		return "", 0, errors.New(i18n.T("bad request"))
	}
	buf := make([]byte, 18)
	rand.Read(buf)
	token = base64.RawURLEncoding.EncodeToString(buf)
	id, err = m.store.CreateInvite(context.Background(), token, adminNote(note), time.Now().Add(time.Duration(days)*24*time.Hour))
	return token, id, err
}

// RedeemInvite creates the account an invite link is for.
func (m *Manager) RedeemInvite(token, name, hash string) (*store.User, error) {
	if !ValidUsername(name) {
		return nil, errBadUsername
	}
	ctx := context.Background()
	id, err := m.store.RedeemInvite(ctx, token, name, hash)
	switch {
	case errors.Is(err, store.ErrInvite):
		return nil, ErrInvite
	case errors.Is(err, store.ErrUserExists):
		return nil, errNameTaken
	case err != nil:
		return nil, err
	}
	usr, err := m.store.UserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := m.load(*usr); err != nil {
		return nil, err
	}
	log.Printf("user %s created with an invite link", usr.Username)
	return usr, nil
}

func (m *Manager) SetNote(userID int64, note string) error {
	return m.store.SetNote(context.Background(), userID, adminNote(strings.TrimSpace(note)))
}

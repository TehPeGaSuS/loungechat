package core

import (
	"context"
	"fmt"
	"strings"

	"loungechat/internal/store"
)

const searchPage = 50

// Search finds messages in the user's history. "from:nick" limits it to a
// sender; scope is a buffer id, a network id (bufferID 0) or everything.
func (u *UserState) Search(query string, networkID, bufferID, before int64) (Event, error) {
	q := store.SearchQuery{UserID: u.User.ID, Before: before, Limit: searchPage + 1}
	var words []string
	for _, w := range strings.Fields(query) {
		if strings.HasPrefix(strings.ToLower(w), "from:") && len(w) > 5 {
			q.From = w[5:]
			continue
		}
		words = append(words, w)
	}
	q.Text = strings.Join(words, " ")
	if q.Text == "" && q.From == "" {
		return Event{}, fmt.Errorf("type something to search for")
	}
	if len(q.Text) > 200 {
		return Event{}, fmt.Errorf("search text too long")
	}
	if bufferID > 0 {
		if _, b := u.findBuffer(bufferID); b == nil {
			return Event{}, fmt.Errorf("no such buffer")
		}
		q.BufferID = bufferID
	} else if networkID > 0 {
		if u.net(networkID) == nil {
			return Event{}, fmt.Errorf("no such network")
		}
		q.NetworkID = networkID
	}
	hits, err := u.m.store.Search(context.Background(), q)
	if err != nil {
		return Event{}, err
	}
	more := len(hits) > searchPage
	if more {
		hits = hits[:searchPage]
	}
	return Event{Type: "search", Query: query, NetworkID: networkID, BufferID: bufferID, Hits: hits, More: more}, nil
}

// Highlights lists mentions across all networks, newest first.
func (u *UserState) Highlights(before int64) (Event, error) {
	hits, err := u.m.store.Highlights(context.Background(), u.User.ID, before, searchPage+1)
	if err != nil {
		return Event{}, err
	}
	more := len(hits) > searchPage
	if more {
		hits = hits[:searchPage]
	}
	return Event{Type: "highlights", Hits: hits, More: more}, nil
}

// Around returns the lines around a message, for jumping to a search
// result or highlight: More = older lines exist, Newer = newer ones do.
func (u *UserState) Around(bufferID, msgID int64) (Event, error) {
	if _, b := u.findBuffer(bufferID); b == nil {
		return Event{}, fmt.Errorf("no such buffer")
	}
	ctx := context.Background()
	const half = 50
	older, err := u.m.store.History(ctx, bufferID, msgID, half+1)
	if err != nil {
		return Event{}, err
	}
	newer, err := u.m.store.After(ctx, bufferID, msgID, half+1)
	if err != nil {
		return Event{}, err
	}
	if len(newer) == 0 {
		return Event{}, fmt.Errorf("that message is no longer stored")
	}
	ev := Event{Type: "around", BufferID: bufferID, MsgID: msgID}
	if len(older) > half {
		older, ev.More = older[1:], true
	}
	if len(newer) > half {
		newer, ev.Newer = newer[:half], true
	}
	ev.Messages = append(older, newer...)
	return ev, nil
}

// Thread returns a reply thread (root msgid) in a buffer.
func (u *UserState) Thread(bufferID int64, root string) (*Event, error) {
	if _, b := u.findBuffer(bufferID); b == nil || root == "" {
		return nil, fmt.Errorf("no such buffer")
	}
	msgs, err := u.m.store.Thread(context.Background(), bufferID, root)
	if err != nil {
		return nil, err
	}
	return &Event{Type: "thread", BufferID: bufferID, Query: root, Messages: msgs}, nil
}

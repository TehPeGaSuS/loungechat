package core

import "context"

// MarkAllRead marks every buffer with unread lines as read, on one network or
// (networkID 0) on all of them. Browsers get one "read_all" event per network.
func (u *UserState) MarkAllRead(networkID int64) {
	ctx := context.Background()
	for _, n := range u.netList() {
		if networkID != 0 && n.cfg.ID != networkID {
			continue
		}
		reads := map[int64]int64{}
		var done []*bufState
		n.mu.Lock() // also while telling the browsers: a line arriving now must count as unread
		for _, b := range n.buffers {
			// the server tab counts no unread lines, but has a "New messages" line
			if unread, _, err := u.m.store.Unread(ctx, b.ID, b.LastRead); err != nil || (unread == 0 && b.Kind != "server") {
				continue
			}
			id := u.m.store.MessageAtOrBefore(ctx, b.ID, 1<<62) // the newest
			if id == 0 || id == b.LastRead {
				continue
			}
			b.LastRead = id
			u.m.store.SetLastRead(ctx, b.ID, id)
			reads[b.ID] = id
			done = append(done, b)
		}
		if len(reads) > 0 {
			u.broadcast(Event{Type: "read_all", NetworkID: n.cfg.ID, Reads: reads})
		}
		n.mu.Unlock()
		for _, b := range done {
			n.notifyRead(b)
		}
	}
}

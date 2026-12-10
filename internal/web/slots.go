package web

import (
	"loungechat/internal/i18n"
	"net/http"
	"sync"
)

// slots caps how many requests of one kind a client may have in flight at
// once (media proxy streams, uploads), so one account or IP can't tie up
// goroutines, outbound connections or temp-file disk space without limit.
type slots struct {
	mu   sync.Mutex
	used map[string]int
}

func (l *slots) take(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used == nil {
		l.used = map[string]int{}
	}
	if l.used[key] >= max {
		return false
	}
	l.used[key]++
	return true
}

func (l *slots) give(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used[key]--; l.used[key] <= 0 {
		delete(l.used, key)
	}
}

// limit runs h only when key has a free slot, else answers 429.
func (l *slots) limit(w http.ResponseWriter, key string, max int, h func()) {
	if !l.take(key, max) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": i18n.T("Too many requests at once, try again shortly.")})
		return
	}
	defer l.give(key)
	h()
}

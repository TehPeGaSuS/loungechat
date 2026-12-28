package core

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPushClientRefusesInternal(t *testing.T) {
	for _, u := range []string{"https://127.0.0.1/x", "https://10.0.0.1/x", "https://169.254.169.254/x", "https://[::1]/x", "https://localhost/x", "http://8.8.8.8:80/x"} {
		resp, err := pushClient.Post(u, "text/plain", strings.NewReader("x"))
		if err == nil {
			resp.Body.Close()
			t.Errorf("%s: reached", u)
		} else if !strings.Contains(err.Error(), "refusing") {
			t.Errorf("%s: unexpected error %v", u, err)
		}
	}
}

// While LoungeChat is in use, only the device in use gets pushes, for the
// conversations that aren't on a screen.
func TestPushTo(t *testing.T) {
	type win struct {
		f     Focus
		stale bool
	}
	on := func(buf int64, session string, popups bool) win {
		return win{f: Focus{BufferID: buf, Session: session, Popups: popups}}
	}
	for _, c := range []struct {
		what string
		wins []win
		buf  int64
		all  bool
		want []string
	}{
		{"nothing in use", nil, 1, true, nil},
		{"on the screen", []win{on(1, "laptop", false)}, 1, false, nil},
		{"another conversation", []win{on(2, "laptop", false)}, 1, false, []string{"laptop"}},
		{"the page shows it itself", []win{on(2, "laptop", true)}, 1, false, nil},
		{"two in use", []win{on(2, "laptop", true), on(3, "phone", false)}, 1, false, []string{"phone"}},
		{"two in use, one has it on the screen", []win{on(2, "laptop", false), on(1, "phone", false)}, 1, false, nil},
		{"two windows of one login, one shows it itself", []win{on(2, "laptop", false), on(3, "laptop", true)}, 1, false, nil},
		{"logs, in use", []win{on(2, "laptop", false)}, 0, false, nil},
		{"logs, not in use", nil, 0, true, nil},
		{"fell asleep", []win{{on(1, "laptop", false).f, true}}, 1, true, nil},
	} {
		u := &UserState{clients: map[*Client]struct{}{}}
		for _, w := range c.wins {
			cl := &Client{}
			u.clients[cl] = struct{}{}
			u.SetFocus(cl, &w.f)
			if w.stale {
				w.f.at = time.Now().Add(-2 * focusTTL)
				u.focused[cl] = w.f
			}
		}
		all, got := u.pushTo(c.buf)
		if list := slices.Sorted(maps.Keys(got)); all != c.all || !slices.Equal(list, c.want) {
			t.Errorf("%s: got %v %v, want %v %v", c.what, all, list, c.all, c.want)
		}
	}
	u := &UserState{clients: map[*Client]struct{}{}}
	cl := &Client{ip: "x"}
	u.clients[cl] = struct{}{}
	u.SetFocus(cl, &Focus{BufferID: 1, Session: "laptop"})
	u.SetFocus(cl, nil)
	if all, _ := u.pushTo(1); !all {
		t.Error("focus lost, still held back")
	}
}

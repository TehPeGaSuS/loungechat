package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"loungechat/internal/core"
	"loungechat/internal/i18n"
	"loungechat/internal/store"
)

// invite is what the /invite page calls: with only a token it says whether
// the link can be used; with a username and password it creates the account
// and logs in. The token comes after the # of the link, so it's never in a
// URL the server (or a proxy's log) sees.
func (s *Server) invite(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if !s.cfg.Now().Private.Enabled {
		fail(http.StatusForbidden, i18n.T("Accounts are disabled on this server."))
		return
	}
	ip := s.clientIP(r)
	if s.throttled(ip) {
		fail(http.StatusTooManyRequests, i18n.T("Too many failed logins, try again later."))
		return
	}
	var req struct{ Token, Username, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		fail(http.StatusBadRequest, i18n.T("bad request"))
		return
	}
	inv, err := s.st.InviteByToken(r.Context(), req.Token)
	if errors.Is(err, store.ErrInvite) {
		s.recordFail(ip)
		fail(http.StatusNotFound, core.ErrInvite.Error())
		return
	} else if err != nil {
		fail(http.StatusInternalServerError, i18n.T("session error"))
		return
	}
	if req.Username == "" && req.Password == "" {
		writeJSON(w, http.StatusOK, map[string]int64{"expiresAt": inv.ExpiresAt})
		return
	}
	if len(req.Password) < 8 {
		fail(http.StatusBadRequest, i18n.T("passwords must be at least 8 characters"))
		return
	}
	s.inflight.limit(w, "invite "+ipBucket(ip), 1, func() { // hashing is slow on purpose
		h, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			fail(http.StatusBadRequest, err.Error())
			return
		}
		u, err := s.mgr.RedeemInvite(req.Token, strings.TrimSpace(req.Username), string(h))
		if err != nil {
			fail(http.StatusConflict, err.Error())
			return
		}
		s.startSession(w, r, u, ip)
	})
}

// requestOp is Settings → Requests: account requests made on IRC.
func (s *Server) requestOp(ctx context.Context, actorID int64, m *clientMsg) (*core.Event, error) {
	actor, err := s.st.UserByID(ctx, actorID)
	if err != nil || !actor.Admin {
		return nil, errors.New(i18n.T("admins only"))
	}
	switch m.Type {
	case "request_decide": // enabled: approve; remove: denied for good
		err = s.mgr.DecideRequest(m.RequestID, m.Enabled, actor.Username, m.Note, m.Remove)
	case "request_allow":
		err = s.st.AllowRequest(ctx, m.RequestID)
	}
	if err != nil {
		return nil, err
	}
	info, err := s.mgr.Requests()
	if err != nil {
		return nil, err
	}
	return &core.Event{Type: "requests", Requests: info}, nil
}

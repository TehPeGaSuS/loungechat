package web

import (
	"net/http"
	"strconv"

	"loungechat/internal/i18n"
	"loungechat/internal/radio"
)

// radioConfig is [radio] for browsers, nil when it's off.
func (s *Server) radioConfig() any {
	c := s.cfg.Now().Radio
	if !c.Enabled {
		return nil
	}
	type station struct {
		Name     string   `json:"name"`
		Stream   string   `json:"stream"`
		Channels []string `json:"channels,omitempty"`
		Titles   bool     `json:"titles,omitempty"`
	}
	list := make([]station, 0, len(c.Stations))
	for _, st := range c.Stations {
		list = append(list, station{st.Name, st.Stream, st.Channels, st.NowPlaying != ""})
	}
	return map[string]any{"volume": c.Volume, "stations": list}
}

// radioTitle answers /api/radio?station=<number>&name=<name>. The name is
// checked because a reload may have changed the order.
func (s *Server) radioTitle(titles *radio.Titles) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := s.cfg.Now().Radio
		i, err := strconv.Atoi(r.URL.Query().Get("station"))
		if !c.Enabled || err != nil || i < 0 || i >= len(c.Stations) || c.Stations[i].Name != r.URL.Query().Get("name") {
			http.NotFound(w, r)
			return
		}
		if !s.loggedInOrGuest(r, 240) { // shared with avatars and previews
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": i18n.T("not logged in")})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]string{"title": titles.Get(c.Stations[i])})
	}
}

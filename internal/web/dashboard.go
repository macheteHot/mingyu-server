package web

import (
	"net/http"
)

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(w, r)
	if u == nil {
		w.WriteHeader(401)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	var body struct {
		ID         string
		PositionMs int64
		Playing    bool
	}
	if jsonDecode(w, r, 8192, &body) != nil || body.ID == "" || body.PositionMs < 0 || body.PositionMs > 86400000 {
		w.WriteHeader(400)
		return
	}
	var err error
	if !body.Playing {
		err = s.store.WebPaused(r.Context(), u.ID, body.ID)
	} else {
		mediaID := body.ID
		if _, e := s.store.VisibleTrack(r.Context(), mediaID); e != nil {
			if pt, ok := s.lookupPluginTrack(r.Context(), mediaID); ok {
				mediaID = pt.ID
			} else if s.online == nil {
				w.WriteHeader(404)
				return
			} else if prefix, _, ok := s.online.ParseRef(mediaID); !ok || prefix == "hint" {
				w.WriteHeader(404)
				return
			}
		}
		err = s.store.SetNowPlaying(r.Context(), u.ID, "", mediaID, "playing", body.PositionMs, 1, "web-player")
	}
	if err != nil {
		w.WriteHeader(500)
		return
	}
	w.WriteHeader(204)
}

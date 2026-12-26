package web

import (
	"net/http"
	"strings"
)

// handleDownload fetches one online reference into the library without playing
// it, so the admin UI or a script can build a batch.
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		Ref string `json:"ref"`
	}
	if err := jsonDecode(w, r, 4<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	ref := strings.TrimSpace(body.Ref)
	if ref == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少引用"})
		return
	}
	t, err := s.online.Download(r.Context(), ref)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"trackId": t.ID,
		"title":   t.Title,
		"artist":  t.ArtistName,
	})
}

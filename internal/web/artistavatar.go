package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// handleArtistAvatarSearch asks every plugin declaring artist.avatar for a
// portrait and returns a preview token plus candidate metadata.
func (s *Server) handleArtistAvatarSearch(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := jsonDecode(w, r, 8<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	id := strings.TrimSpace(body.ID)
	if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "ar-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌手 ID 无效"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	preview, err := s.online.PreviewArtistAvatars(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "preview": preview})
}

// handleArtistAvatarCandidate serves one normalized JPEG from an in-memory
// avatar search preview so the admin modal can show selectable cards.
func (s *Server) handleArtistAvatarCandidate(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	index, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("index")))
	if err != nil || index < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "index 无效"})
		return
	}
	data, err := s.online.ArtistAvatarCandidate(r.URL.Query().Get("token"), index)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleArtistAvatarApply writes the selected candidate from a preview as the
// artist's portrait.
func (s *Server) handleArtistAvatarApply(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	var body struct {
		ID        string `json:"id"`
		Token     string `json:"token"`
		Selection *int   `json:"selection"`
	}
	if err := jsonDecode(w, r, 8<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	id := strings.TrimSpace(body.ID)
	if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "ar-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌手 ID 无效"})
		return
	}
	if body.Selection == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择一个头像"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.online.ApplyArtistAvatar(ctx, id, body.Token, *body.Selection); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cover": id})
}

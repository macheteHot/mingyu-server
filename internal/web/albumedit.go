package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// handleAlbumInfo updates an album's display name, album artist and year by
// rewriting its tracks' tags and reindexing them.
func (s *Server) handleAlbumInfo(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "PUT required"})
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "al-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "专辑 ID 无效"})
		return
	}
	var body struct {
		Name   string `json:"name"`
		Artist string `json:"artist"`
		Year   int    `json:"year"`
	}
	if err := jsonDecode(w, r, 8<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	name := strings.TrimSpace(body.Name)
	artist := strings.TrimSpace(body.Artist)
	if name == "" || artist == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "专辑名和专辑艺人不能为空"})
		return
	}
	if len([]rune(name)) > 200 || len([]rune(artist)) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "专辑信息过长"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if err := s.online.UpdateAlbum(ctx, id, name, artist, body.Year); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAlbumMerge merges two or more albums into a chosen target album.
func (s *Server) handleAlbumMerge(w http.ResponseWriter, r *http.Request) {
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
		TargetID  string   `json:"targetId"`
		SourceIDs []string `json:"sourceIds"`
	}
	if err := jsonDecode(w, r, 64<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	targetID := strings.TrimSpace(body.TargetID)
	if !browseCoverRe.MatchString(targetID) || !strings.HasPrefix(targetID, "al-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "目标专辑 ID 无效"})
		return
	}
	var sourceIDs []string
	for _, raw := range body.SourceIDs {
		id := strings.TrimSpace(raw)
		if id == "" || id == targetID {
			continue
		}
		if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "al-") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "待合并专辑 ID 无效"})
			return
		}
		sourceIDs = append(sourceIDs, id)
	}
	if len(sourceIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择至少两张专辑"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	moved, err := s.online.MergeAlbums(ctx, targetID, sourceIDs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "moved": moved})
}

// handleAlbumCoverSearch asks metadata.search plugins for album cover
// candidates using the album's tracks as search anchors.
func (s *Server) handleAlbumCoverSearch(w http.ResponseWriter, r *http.Request) {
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
		ID     string `json:"id"`
		Name   string `json:"name"`
		Artist string `json:"artist"`
	}
	if err := jsonDecode(w, r, 8<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	id := strings.TrimSpace(body.ID)
	if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "al-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "专辑 ID 无效"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	preview, err := s.online.PreviewAlbumCovers(ctx, id, body.Name, body.Artist)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "preview": preview})
}

// handleAlbumCoverCandidate serves one normalized JPEG cover candidate.
func (s *Server) handleAlbumCoverCandidate(w http.ResponseWriter, r *http.Request) {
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
	data, err := s.online.AlbumCoverCandidate(r.URL.Query().Get("token"), index)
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

// handleAlbumCoverApply writes the selected plugin cover as the album cover.
func (s *Server) handleAlbumCoverApply(w http.ResponseWriter, r *http.Request) {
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
	if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "al-") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "专辑 ID 无效"})
		return
	}
	if body.Selection == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择一张封面"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.online.ApplyAlbumCover(ctx, id, body.Token, *body.Selection); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cover": id})
}

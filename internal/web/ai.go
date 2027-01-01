package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/online"
)

type aiSettingsBody struct {
	Enabled  bool   `json:"enabled"`
	BaseURL  string `json:"baseUrl"`
	Model    string `json:"model"`
	APIKey   string `json:"apiKey"`
	ClearKey bool   `json:"clearKey"`
}

// handleAI reads and writes the model settings. The API key is write-only.
func (s *Server) handleAI(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		pub, err := s.ai.PublicSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read settings"})
			return
		}
		writeJSON(w, http.StatusOK, pub)

	case http.MethodPost:
		var body aiSettingsBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.ai.Save(r.Context(), body.Enabled, body.BaseURL, body.Model, body.APIKey, body.ClearKey); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save settings"})
			return
		}
		if s.online != nil {
			s.online.NotifyCleanNow()
		}
		pub, _ := s.ai.PublicSettings(r.Context())
		writeJSON(w, http.StatusOK, pub)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST required"})
		return
	}
	var body aiSettingsBody
	if err := jsonDecode(w, r, 16<<10, &body); err != nil || strings.TrimSpace(body.BaseURL) == "" {
		writeJSON(w, 400, map[string]string{"error": "请填写接口地址"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	cfg := s.ai.ResolveSettings(ctx, body.BaseURL, "", body.APIKey)
	if body.ClearKey {
		cfg.APIKey = ""
	}
	ids, err := s.ai.ListModels(ctx, cfg)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"models": ids})
}

// handleAITest sends one real request with the values currently in the form, so
// it works before the settings are saved.
func (s *Server) handleAITest(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}

	var body aiSettingsBody
	if err := jsonDecode(w, r, 16<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	cfg := s.ai.ResolveSettings(ctx, body.BaseURL, body.Model, body.APIKey)
	if body.ClearKey {
		cfg.APIKey = ""
	}
	res, err := s.ai.TestWith(ctx, cfg)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleClean reports and starts the metadata cleanup job.
func (s *Server) handleClean(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.online.CleanStatus(r.Context()))
	case http.MethodPost:
		if s.organizer.status().Running {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "整理进行中,稍后再刮削"})
			return
		}
		started := s.online.StartCleanAll()
		status := s.online.CleanStatus(r.Context())
		status.Running = started || status.Running
		writeJSON(w, http.StatusOK, status)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handleCleanSettings reads and saves automatic cleanup behavior.
func (s *Server) handleCleanSettings(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		settings, err := s.online.CleanSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read settings"})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	case http.MethodPost:
		var body online.CleanSettings
		if err := jsonDecode(w, r, 8<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.online.SaveCleanSettings(r.Context(), body); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		settings, err := s.online.CleanSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read settings"})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handleCleanSources lists and saves the ordered metadata.search plugins used
// by metadata lookup. When the list is empty it simply skips metadata fetch.
func (s *Server) handleCleanSources(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"sources": s.online.MetadataSources(r.Context())})
	case http.MethodPost:
		var body struct {
			Sources []online.MetadataSource `json:"sources"`
		}
		if err := jsonDecode(w, r, 16<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.online.SaveMetadataSources(r.Context(), body.Sources); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sources": s.online.MetadataSources(r.Context())})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handleCleanTracks lists downloaded tracks with their cleanup state for the
// manual cleanup page.
func (s *Server) handleCleanTracks(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method == http.MethodPost {
		if s.organizer.status().Running {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "整理进行中,稍后再刮削"})
			return
		}
		var body struct {
			IDs []string `json:"ids"`
		}
		if err := jsonDecode(w, r, 256<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if len(body.IDs) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择要刮削的曲目"})
			return
		}
		started := s.online.StartCleanIDs(body.IDs)
		status := s.online.CleanStatus(r.Context())
		status.Running = started || status.Running
		writeJSON(w, http.StatusOK, status)
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	switch status {
	case "", "pending", "cleaned", "locked":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid status"})
		return
	}
	values := r.URL.Query()
	var sources []string
	seenSource := map[string]bool{}
	for _, raw := range values["source"] {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" && !seenSource[part] {
				seenSource[part] = true
				sources = append(sources, part)
			}
		}
	}
	year := queryInt(r, "year", 0)
	if year < 0 || year > 9999 {
		year = 0
	}
	list, err := s.online.CleanCandidates(r.Context(), online.CleanQuery{
		Query:       values.Get("q"),
		Title:       values.Get("title"),
		Artist:      values.Get("artist"),
		Album:       values.Get("album"),
		AlbumArtist: values.Get("albumArtist"),
		Sources:     sources,
		Genre:       values.Get("genre"),
		Year:        year,
		Status:      status,
	}, queryInt(r, "page", 1), 30)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list tracks"})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleCleanIngest marks selected pending tracks as scraped and lets them
// enter the library. Metadata is kept as-is (no model call or rewriting).
func (s *Server) handleCleanIngest(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.organizer.status().Running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "整理进行中,稍后再入库"})
		return
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := jsonDecode(w, r, 256<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if len(body.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择要入库的曲目"})
		return
	}
	locked, err := s.store.LockTracks(r.Context(), body.IDs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法入库所选曲目"})
		return
	}
	if locked > 0 {
		s.afterTracksIngested(r.Context(), body.IDs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"locked": locked})
}

// afterTracksIngested wakes the post-ingest background flows for tracks that
// just became visible in the library.
func (s *Server) afterTracksIngested(ctx context.Context, ids []string) {
	if s.online != nil {
		s.online.NotifyArtistCovers()
		s.online.NotifyAlbumCovers()
	}
	if s.lyrics != nil {
		for _, id := range ids {
			if err := s.lyrics.Enqueue(ctx, id); err != nil && s.log != nil {
				s.log.Warn("lyrics enqueue after ingest", "id", id, "err", err)
			}
		}
	}
	if s.store != nil {
		if _, err := s.store.EnsureAudioQualityBacklog(ctx); err != nil && s.log != nil {
			s.log.Warn("audio quality backlog after ingest", "err", err)
		}
	}
	if s.quality != nil {
		s.quality.Notify()
	}
}

// handleCleanTrackPreview runs model cleanup and metadata search without
// writing anything; the admin confirms the preview through handleCleanTrack.
func (s *Server) handleCleanTrackPreview(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.organizer.status().Running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "整理进行中,稍后再刮削"})
		return
	}
	var body struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Artist string `json:"artist"`
		Album  string `json:"album"`
		Year   int    `json:"year"`
	}
	if err := jsonDecode(w, r, 8<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing track id"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	preview, err := s.online.PreviewClean(ctx, id, online.CleanHints{
		Title: body.Title, Artist: body.Artist, Album: body.Album, Year: body.Year,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "preview": preview})
}

// handleCleanCover proxies a metadata preview cover through the source's proxy
// settings so the admin page can display it without cross-origin issues.
func (s *Server) handleCleanCover(w http.ResponseWriter, r *http.Request) {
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
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	data, err := s.online.FetchMetadataCover(ctx, r.URL.Query().Get("source"), r.URL.Query().Get("url"))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleCleanTrack confirms a preview produced by handleCleanTrackPreview and
// saves the chosen result in the catalog.
func (s *Server) handleCleanTrack(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.organizer.status().Running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "整理进行中,稍后再刮削"})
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
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing track id"})
		return
	}
	if strings.TrimSpace(body.Token) == "" || body.Selection == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请先预览刮削结果"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	res, err := s.online.ApplyCleanPreview(ctx, id, body.Token, *body.Selection)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

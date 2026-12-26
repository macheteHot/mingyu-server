package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// handleLyricSynced starts the timestamp upgrade: every stored plain-text lyric
// is looked up again, and only a synced result replaces it.
func (s *Server) handleLyricSynced(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	// The run outlives this request, so it must not use the request context.
	started := s.lyrics.StartSyncedRefetch(context.Background())
	out := s.lyricStatus(r)
	if started {
		out["running"] = true
	}
	writeJSON(w, http.StatusOK, out)
}

// handleLyricMatches returns the recent background lookup attempts.
func (s *Server) handleLyricMatches(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	matches, err := s.store.LyricMatches(r.Context(), 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list matches"})
		return
	}
	writeJSON(w, http.StatusOK, matches)
}

// handleLyricEvents streams the backfill status as server-sent events, so the
// page shows live progress instead of polling. Idle streams only send a
// comment ping; a status is pushed whenever a counter changes.
func (s *Server) handleLyricEvents(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	last := ""
	lastPing := time.Now()
	send := func() bool {
		data, err := json.Marshal(s.lyricStatus(r))
		if err != nil {
			return true
		}
		if string(data) == last {
			if time.Since(lastPing) < 15*time.Second {
				return true
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return false
			}
			flusher.Flush()
			lastPing = time.Now()
			return true
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		last = string(data)
		lastPing = time.Now()
		return true
	}
	if !send() {
		return
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !send() {
				return
			}
		}
	}
}

// handleLyricBackfill reports and starts the background matcher.
func (s *Server) handleLyricBackfill(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.lyricStatus(r))
	case http.MethodPost:
		var body struct {
			RetryMissing bool `json:"retryMissing"`
		}
		// An empty body is fine; decode errors are ignored on purpose.
		_ = jsonDecode(w, r, 4<<10, &body)
		// The run outlives this request, so it must not use the request context.
		started := s.lyrics.StartBackfill(context.Background(), body.RetryMissing)
		out := s.lyricStatus(r)
		if started {
			out["running"] = true
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// lyricStatus merges the matcher run state with the queue size.
func (s *Server) lyricStatus(r *http.Request) map[string]any {
	status := s.lyrics.Status()
	counts, err := s.store.LyricCounts(r.Context())
	if err != nil {
		counts = map[string]int{}
	}
	status.Pending = counts[store.LyricPending] + counts[store.LyricNone] + counts[store.LyricFailed]
	if decided, pending, err := s.store.LyricTranslationCounts(r.Context()); err == nil {
		status.TranslatedTotal = decided
		status.PendingTranslate = pending
	}
	unsynced, _ := s.store.CountUnsyncedLyrics(r.Context())
	counts["word"] = s.store.WordCount(r.Context())
	return map[string]any{
		"running":          status.Running,
		"scanned":          status.Scanned,
		"found":            status.Found,
		"missing":          status.Missing,
		"failed":           status.Failed,
		"translated":       status.Translated,
		"translatedTotal":  status.TranslatedTotal,
		"shared":           status.Shared,
		"replaced":         status.Replaced,
		"kept":             status.Kept,
		"currentTitle":     status.CurrentTitle,
		"currentArtist":    status.CurrentArtist,
		"currentPhase":     status.CurrentPhase,
		"cooldowns":        status.Cooldowns,
		"pending":          status.Pending,
		"pendingTranslate": status.PendingTranslate,
		"unsynced":         unsynced,
		"lastRun":          status.LastRun,
		"lastError":        status.LastError,
		"counts":           counts,
	}
}

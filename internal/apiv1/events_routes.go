package apiv1

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const playbackClientName = "api-v1"

// eventRoutes declares the playback heartbeat and scrobble endpoints.
func eventRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/playback/now-playing",
			Summary:     "Report now-playing playback progress",
			Description: "Advisory heartbeat with the current song, position and play/pause/stopped state. Optional sessionId isolates concurrent playback sessions for the same user (default \"default\"); optional client is the display source label (default api-v1); state overrides isPlaying and accepts playing, paused or stopped. paused updates only this session, stopped deletes only this session, and reports expire automatically after 45 seconds.",
			Tag:         TagPlayback,
			Auth:        AuthUser,
			Handler:     (*Server).handlePlaybackNowPlaying,
			RequestType: NowPlayingRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Playback progress recorded"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Missing songId or invalid positionSec/state/sessionId/client"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not store now-playing state"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/playback/scrobble",
			Summary:     "Submit a completed or non-counting playback event",
			Description: "Idempotent per-user playback event identified by eventId. completed increments play counts; optional listenedSec reports the actual listened duration for this event (0 when omitted, maximum 86400). Every unique event with listenedSec contributes that duration to listening stats regardless of completed; duplicates are accepted without incrementing counts or duration again.",
			Tag:         TagPlayback,
			Auth:        AuthUser,
			Handler:     (*Server).handlePlaybackScrobble,
			RequestType: ScrobbleRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ScrobbleResponse{}, Description: "Playback event accepted"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Missing songId/eventId, invalid playedAt or invalid listenedSec"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not record play count"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Playback event store unavailable"},
			},
		},
	}
}

func (s *Server) handlePlaybackNowPlaying(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req NowPlayingRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	songID := strings.TrimSpace(req.SongID)
	if math.IsNaN(req.PositionSec) || math.IsInf(req.PositionSec, 0) || req.PositionSec < 0 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "positionSec must be a non-negative number", nil)
		return
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if len(sessionID) > 128 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "sessionId must not exceed 128 characters", nil)
		return
	}
	if sessionID == "" {
		sessionID = "default"
	}
	client := strings.TrimSpace(req.Client)
	if len(client) > 120 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "client must not exceed 120 characters", nil)
		return
	}
	if client == "" {
		client = playbackClientName
	}
	state := strings.TrimSpace(req.State)
	switch state {
	case "":
		state = "paused"
		if req.IsPlaying {
			state = "playing"
		}
	case "playing", "paused", "stopped":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "state must be playing, paused or stopped", nil)
		return
	}
	var mediaID string
	if state != "stopped" {
		if songID == "" {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "songId is required", nil)
			return
		}
		canonical, local, found := s.resolveSongID(r.Context(), songID)
		if !found {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
			return
		}
		mediaID = canonical
		if state == "playing" && local && s.online != nil {
			s.online.PromotePlayingTrack(r.Context(), canonical)
		}
	}
	positionMs := int64(math.Round(req.PositionSec * 1000))
	if s.store != nil {
		if err := s.store.SetNowPlaying(r.Context(), user.ID, sessionID, mediaID, state, positionMs, 1, client); err != nil {
			if s.log != nil {
				s.log.Warn("apiv1 now-playing", "user", user.ID, "song", mediaID, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store now-playing state", nil)
			return
		}
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) handlePlaybackScrobble(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req ScrobbleRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	songID := strings.TrimSpace(req.SongID)
	if songID == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "songId is required", nil)
		return
	}
	eventID := strings.TrimSpace(req.EventID)
	if eventID == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "eventId is required", nil)
		return
	}
	playedAt := time.Now().UTC()
	if raw := strings.TrimSpace(req.PlayedAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "playedAt must be an ISO 8601/RFC 3339 timestamp", nil)
			return
		}
		playedAt = parsed.UTC()
	}
	canonical, _, found := s.resolveSongID(r.Context(), songID)
	if !found {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	if math.IsNaN(req.ListenedSec) || math.IsInf(req.ListenedSec, 0) || req.ListenedSec < 0 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "listenedSec must be a non-negative number", nil)
		return
	}
	if req.ListenedSec > maxScrobbleListenedSec {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "listenedSec must not exceed 86400", nil)
		return
	}
	listenedMs := int64(math.Round(req.ListenedSec * 1000))
	if s.events == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Playback event store unavailable", nil)
		return
	}
	eventDB, atomic := s.events.(*store.Store)
	record := s.events.RecordPlaybackEvent
	if atomic {
		record = eventDB.RecordScrobbleV1
	}
	duplicate, err := record(r.Context(), user.ID, eventID, canonical, req.Completed, playedAt, listenedMs)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 scrobble event", "user", user.ID, "event", eventID, "err", err)
		}
		if errors.Is(err, store.ErrPlayAccounting) {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not record play", nil)
			return
		}
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Playback event store unavailable", nil)
		return
	}
	if duplicate {
		writeJSON(w, http.StatusOK, ScrobbleResponse{Accepted: true, Duplicate: true})
		return
	}
	// Legacy injected event stores (including the in-memory test store) only deduplicate.
	if req.Completed && !atomic {
		if s.store == nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not record play", nil)
			return
		}
		if err := s.store.RecordPlayV1(r.Context(), user.ID, canonical, playedAt); err != nil {
			if s.log != nil {
				s.log.Warn("apiv1 scrobble play", "user", user.ID, "song", canonical, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not record play", nil)
			return
		}
	}
	writeJSON(w, http.StatusOK, ScrobbleResponse{Accepted: true, Duplicate: false})
}

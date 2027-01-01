package apiv1

import (
	"errors"
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func processingRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/processing",
			Summary:     "Song metadata cleanup and lyric queue status",
			Description: "Reports processing status for a local song id or a plugin temporary song id (stable so-p-... id or legacy source reference). state is preview/downloading/failed for temporary songs before their library track exists; after download the same id reports indexing/metadata_pending/ready. Top-level state, shouldWait and retryAfterMs are the single polling contract; metadataPending is only set for local tracks waiting for metadata cleanup. cleanup and lyrics carry nested queue states without duplicate polling fields. Responses are not cacheable.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongProcessing,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or plugin temporary song id", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: map[string]any{}, Description: "Processing status"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
	}
}

func (s *Server) handleSongProcessing(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	ctx := r.Context()
	track, found := s.resolveTrack(ctx, id)
	if !found {
		if pt, ok := s.lookupPluginTrack(ctx, id); ok {
			if local, exists := s.pluginLocalTrack(ctx, pt); exists {
				track, found = local, true
			} else {
				out := s.pluginProcessing(pt)
				w.Header().Set("Cache-Control", "private, no-cache")
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
		if pt, err := s.ensurePluginRef(ctx, id); err == nil {
			if local, exists := s.pluginLocalTrack(ctx, pt); exists {
				track, found = local, true
			} else {
				out := s.pluginProcessing(pt)
				w.Header().Set("Cache-Control", "private, no-cache")
				writeJSON(w, http.StatusOK, out)
				return
			}
		}
	}
	if !found && s.store != nil {
		// Pending (unscraped) downloads stay addressable on the processing
		// endpoint so clients can poll until cleanup makes them visible.
		if t, err := s.store.Track(ctx, id); err == nil {
			track, found = t, true
		} else if s.online != nil {
			if prefix, sourceID, ok := s.online.ParseRef(id); ok {
				if name, known := s.online.SourceName(prefix); known {
					if t, err := s.store.TrackByOrigin(ctx, name, sourceID); err == nil {
						track, found = t, true
					}
				}
			}
		}
	}
	if !found || track.FilePath == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	if s.online == nil {
		w.Header().Set("Cache-Control", "private, no-cache")
		writeJSON(w, http.StatusOK, online.LocalTrackProcessing(*track))
		return
	}
	out, err := s.online.TrackProcessing(r.Context(), track.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
			return
		}
		libInternalError(s, w, "Could not read processing status", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, out)
}

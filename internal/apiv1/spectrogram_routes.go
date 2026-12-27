package apiv1

import (
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/spectrogram"
)

func spectrogramRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/spectrogram",
			Summary:     "Song spectrogram PNG",
			Description: "Returns a log-frequency spectrogram PNG for a local library song, generated with ffmpeg and cached by track ID and file mtime. Available to any authenticated user (including administrators). The cache expires after 24 hours, is capped at 512 MB, and is cleared when the song is replaced or deleted.",
			Tag:         TagMedia,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongSpectrogram,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id (local or virtual online ref with a local library file)", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "v", Type: "string", Description: "Optional cache-busting version (file mtime)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "Spectrogram PNG image"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Missing song id"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song or local file not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not generate spectrogram"},
			},
		},
	}
}

func (s *Server) handleSongSpectrogram(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Song id is required", nil)
		return
	}
	track, found := s.resolveTrack(r.Context(), id)
	if !found || track.FilePath == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	audioPath, err := s.mediaTrackPath(track)
	if err != nil {
		if s.log != nil {
			s.log.Warn("spectrogram track path invalid", "id", track.ID, "err", err)
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	if err := spectrogram.Serve(w, r, s.cfg.AppDataPath(), track.ID, audioPath); err != nil {
		if spectrogram.IsMissing(err) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song file not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("spectrogram failed", "id", track.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not generate spectrogram", nil)
	}
}

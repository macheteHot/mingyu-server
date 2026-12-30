package apiv1

import (
	"errors"
	"net/http"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func songIssueRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/songs/{id}/report",
			Summary:     "Report a song error",
			Description: "Reports that a local library song's metadata does not match its audio. The report is stored as an open song issue for the admin error-song queue; different users reporting the same song merge into one issue and the same user updating their note updates that report. Optional note is trimmed and capped at 1000 characters. Only local library songs with a file are accepted; temporary online songs and missing tracks return 404.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongIssueReport,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id", Required: true},
			},
			RequestType: SongIssueRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: SongIssueResponse{}, Description: "Report accepted or merged"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Invalid JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not save song report"},
			},
		},
	}
}

func (s *Server) handleSongIssueReport(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.store == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Service unavailable", nil)
		return
	}
	track, ok := s.resolveTrack(r.Context(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	var req SongIssueRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	if _, err := s.store.ReportSongIssue(r.Context(), track.ID, user.ID, req.Note); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 report song issue", "track", track.ID, "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not save song report", nil)
		return
	}
	writeJSON(w, http.StatusOK, SongIssueResponse{Accepted: true})
}

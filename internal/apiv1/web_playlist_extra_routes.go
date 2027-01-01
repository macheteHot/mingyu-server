package apiv1

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// maxPlaylistCoverBytes bounds the multipart body of a playlist cover upload.
// The SPA downscales before uploading, so a real file is far smaller.
const maxPlaylistCoverBytes = 8 << 20

// SmartPlaylistDTO is a saved Web library filter. Rules is a URL-encoded query
// string of allowlisted song-filter parameters (always including tab=songs).
type SmartPlaylistDTO struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Rules string `json:"rules"`
}

// CreateSmartPlaylistRequest creates a saved Web library filter.
type CreateSmartPlaylistRequest struct {
	Name  string `json:"name"`
	Rules string `json:"rules"`
}

// PlaylistCoverResponse reports the uploaded playlist cover state. coverVersion
// is the cover file modification time in Unix milliseconds (0 when absent).
type PlaylistCoverResponse struct {
	HasCover     bool  `json:"hasCover"`
	CoverVersion int64 `json:"coverVersion"`
}

// webPlaylistExtraRoutes declares the playlist cover and smart-playlist routes
// used by the Web SPA.
func webPlaylistExtraRoutes() []RouteSpec {
	playlistIDParam := ParamSpec{Name: "id", Type: "string", Description: "Playlist id", Required: true}
	smartIDParam := ParamSpec{Name: "id", Type: "string", Description: "Smart playlist id", Required: true}
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/playlists/{id}/cover",
			Summary:     "Upload playlist cover",
			Description: "Uploads an owned playlist's cover as multipart/form-data with a single JPEG file field named cover (max 8 MiB). Returns hasCover=true and the new coverVersion (file mtime in Unix milliseconds). Foreign or missing playlists return 404.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleUploadPlaylistCover,
			PathParams:  []ParamSpec{playlistIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistCoverResponse{}, Description: "Playlist cover stored"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed multipart upload, missing cover field or non-JPEG image"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not store playlist cover"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/playlists/{id}/cover",
			Summary:     "Remove playlist cover",
			Description: "Removes the uploaded cover of an owned playlist (a missing file is ignored) and returns 200 with hasCover=false and coverVersion=0 so clients can update state without a follow-up request. Foreign or missing playlists return 404.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleDeletePlaylistCover,
			PathParams:  []ParamSpec{playlistIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PlaylistCoverResponse{}, Description: "Playlist cover removed"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Not the playlist owner or cross-site request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Playlist not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not remove playlist cover"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/smart-playlists",
			Summary:     "List smart playlists",
			Description: "Lists the caller's saved Web library filters ordered by name. Each item stores its allowlisted filter parameters as a URL-encoded rules string. Supports ETag and If-None-Match (304). Responses carry ETag, Cache-Control: private, no-cache and Vary: Authorization; matching If-None-Match returns 304 Not Modified with an empty body.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleListSmartPlaylists,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsTotal[SmartPlaylistDTO]{}, Description: "Smart playlists"},
				{Status: http.StatusNotModified, Type: nil, Description: "Smart playlist list unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not list smart playlists"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/smart-playlists",
			Summary:     "Create smart playlist",
			Description: "Creates a saved Web library filter for the caller. name is trimmed and must be 1-512 characters. rules is parsed as a URL query string and only tab=songs plus the Web library filter keys (artist, album, songsQ, songsSource, songsQuality, songsFormat, songsSort, detailQ, detailSource, detailQuality, detailFormat, detailSort) are kept. Duplicate names return 409.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleCreateSmartPlaylist,
			RequestType: CreateSmartPlaylistRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusCreated, Type: SmartPlaylistDTO{}, Description: "Smart playlist created"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "A smart playlist with this name already exists"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Empty/too-long name or invalid rules query"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not create smart playlist"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/smart-playlists/{id}",
			Summary:     "Delete smart playlist",
			Description: "Deletes one of the caller's saved Web library filters. Missing or foreign smart playlist ids return 404.",
			Tag:         TagPlaylists,
			Auth:        AuthUser,
			Handler:     (*Server).handleDeleteSmartPlaylist,
			PathParams:  []ParamSpec{smartIDParam},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Smart playlist deleted"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Smart playlist not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not delete smart playlist"},
			},
		},
	}
}

// smartPlaylistRuleKeys is the allowlist of Web library filter parameters kept
// in a saved smart playlist. tab is always forced to "songs".
var smartPlaylistRuleKeys = []string{
	"artist", "album",
	"songsQ", "songsSource", "songsQuality", "songsFormat", "songsSort",
	"detailQ", "detailSource", "detailQuality", "detailFormat", "detailSort",
}

// requireOwnedPlaylistForV1 verifies the caller owns the playlist and writes
// the v1 error response when it does not. Missing or foreign playlists are 404.
func (s *Server) requireOwnedPlaylistForV1(w http.ResponseWriter, r *http.Request, userID, id string) (*store.Playlist, bool) {
	p, err := s.store.OwnedPlaylist(r.Context(), userID, id)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, CodeNotFound, "Playlist not found", nil)
		default:
			if s.log != nil {
				s.log.Warn("apiv1 playlist access", "id", id, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read playlist", nil)
		}
		return nil, false
	}
	if p == nil {
		writeError(w, http.StatusNotFound, CodeNotFound, "Playlist not found", nil)
		return nil, false
	}
	return p, true
}

// storePlaylistCoverJPEG reads the multipart "cover" field and atomically
// stores it at target after validating JPEG magic bytes. It writes the v1 error
// response and returns false on failure.
func storePlaylistCoverJPEG(w http.ResponseWriter, r *http.Request, target string) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxPlaylistCoverBytes)
	if err := r.ParseMultipartForm(maxPlaylistCoverBytes); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid cover upload", nil)
		return false
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("cover")
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Missing cover file", nil)
		return false
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxPlaylistCoverBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Could not read cover file", nil)
		return false
	}
	if len(data) < 3 || len(data) > maxPlaylistCoverBytes ||
		data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Cover must be a JPEG up to 8 MiB", nil)
		return false
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		if r.Context().Err() == nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store playlist cover", nil)
		}
		return false
	}
	tmp, err := os.CreateTemp(dir, ".cover-upload-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store playlist cover", nil)
		return false
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store playlist cover", nil)
		return false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store playlist cover", nil)
		return false
	}
	_ = os.Chmod(tmpName, 0o644)
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store playlist cover", nil)
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Playlist cover handlers
// ---------------------------------------------------------------------------

func (s *Server) handleUploadPlaylistCover(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if _, ok := s.requireOwnedPlaylistForV1(w, r, user.ID, id); !ok {
		return
	}
	if s.coversDir == "" {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Cover storage unavailable", nil)
		return
	}
	target := libraryfs.PlaylistCoverPath(s.coversDir, id)
	if !storePlaylistCoverJPEG(w, r, target) {
		return
	}
	st, err := os.Stat(target)
	if err != nil || st.IsDir() {
		if s.log != nil {
			s.log.Warn("apiv1 playlist cover stat", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store playlist cover", nil)
		return
	}
	writeJSON(w, http.StatusOK, PlaylistCoverResponse{
		HasCover:     true,
		CoverVersion: st.ModTime().UnixMilli(),
	})
}

func (s *Server) handleDeletePlaylistCover(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if _, ok := s.requireOwnedPlaylistForV1(w, r, user.ID, id); !ok {
		return
	}
	if s.coversDir == "" {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Cover storage unavailable", nil)
		return
	}
	target := libraryfs.PlaylistCoverPath(s.coversDir, id)
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		if s.log != nil {
			s.log.Warn("apiv1 playlist cover delete", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not remove playlist cover", nil)
		return
	}
	writeJSON(w, http.StatusOK, PlaylistCoverResponse{HasCover: false, CoverVersion: 0})
}

// ---------------------------------------------------------------------------
// Smart playlist handlers
// ---------------------------------------------------------------------------

func (s *Server) handleListSmartPlaylists(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	lists, err := s.store.SmartPlaylists(r.Context(), user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 list smart playlists", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not list smart playlists", nil)
		return
	}
	items := make([]SmartPlaylistDTO, 0, len(lists))
	for _, p := range lists {
		items = append(items, SmartPlaylistDTO{ID: p.ID, Name: p.Name, Rules: p.Rules})
	}
	writeConditionalJSON(w, r, http.StatusOK, ItemsTotal[SmartPlaylistDTO]{Items: items, Total: len(items)}, "smart-playlists", user.ID)
}

func (s *Server) handleCreateSmartPlaylist(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req CreateSmartPlaylistRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 512 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Smart playlist name is required and must be at most 512 characters", nil)
		return
	}
	params, err := url.ParseQuery(req.Rules)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid smart playlist rules", nil)
		return
	}
	rules := url.Values{"tab": {"songs"}}
	for _, key := range smartPlaylistRuleKeys {
		if v := params.Get(key); v != "" {
			rules.Set(key, v)
		}
	}
	rulesEncoded := rules.Encode()
	ctx := r.Context()
	if err := s.store.CreateSmartPlaylist(ctx, user.ID, name, rulesEncoded); err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "unique") || strings.Contains(msg, "constraint") {
			writeError(w, http.StatusConflict, CodeConflict,
				"A smart playlist with this name already exists", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 create smart playlist", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create smart playlist", nil)
		return
	}
	lists, err := s.store.SmartPlaylists(ctx, user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 reload smart playlists", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read smart playlist", nil)
		return
	}
	for _, p := range lists {
		if p.Name == name {
			writeJSON(w, http.StatusCreated, SmartPlaylistDTO{ID: p.ID, Name: p.Name, Rules: p.Rules})
			return
		}
	}
	writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read smart playlist", nil)
}

func (s *Server) handleDeleteSmartPlaylist(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.store.DeleteSmartPlaylist(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Smart playlist not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 delete smart playlist", "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not delete smart playlist", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

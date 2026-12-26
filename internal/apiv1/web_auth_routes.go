package apiv1

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	webSessionTTL         = 12 * time.Hour
	maxAvatarUploadBytes  = 8 << 20
	maxListeningLimit     = 20000
	maxTokenNameLen       = 120
	frequentArtistDefault = 12
	frequentArtistMax     = 50

	// DemoUsername and DemoPassword are the fixed credentials for Auth.Mode = "demo".
	DemoUsername = "user"
	DemoPassword = "123456"
)

// ---------------------------------------------------------------------------
// DTOs owned by the Web auth/profile/listening/token routes
// ---------------------------------------------------------------------------

type DevLoginRequest struct {
	Username string `json:"username"`
}

type DemoLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type StarsResponse struct {
	Stars map[string]string `json:"stars"`
}

type TokenDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Source     string `json:"source"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt"`
	LastUsedIP string `json:"lastUsedIp,omitempty"`
}

type CreateTokenRequest struct {
	Name string `json:"name"`
}

type RenameTokenRequest struct {
	Name string `json:"name"`
}

type CreatedTokenResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Token     string `json:"token"`
	Prefix    string `json:"prefix"`
	CreatedAt string `json:"createdAt"`
}

// ListeningStatsResponse summarizes the caller's actual listened time from
// playback_events. Durations are integer milliseconds. from/to are Beijing
// calendar dates (inclusive). todayListenedMs always covers the current Beijing
// day, filtered by songId when provided.
type ListeningStatsResponse struct {
	From            string             `json:"from"`
	To              string             `json:"to"`
	SongID          string             `json:"songId,omitempty"`
	TotalListenedMs int64              `json:"totalListenedMs"`
	TodayListenedMs int64              `json:"todayListenedMs"`
	ByDay           []ListeningDayStat `json:"byDay"`
}

// ListeningDayStat is one Beijing calendar day of listening stats.
type ListeningDayStat struct {
	Day        string `json:"day"`
	ListenedMs int64  `json:"listenedMs"`
	Plays      int    `json:"plays"`
}

// ---------------------------------------------------------------------------
// Route metadata
// ---------------------------------------------------------------------------

func webAuthRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/dev-login",
			Summary:     "Dev-mode username login",
			Description: "DevMode only: creates or returns the local user for username, sets the signed Web oms_session cookie (compatible with /api/admin/*), and returns the user profile. Returns 403 forbidden when DevMode is disabled.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleDevLogin,
			RequestType: DevLoginRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: UserProfile{}, Description: "Signed in; oms_session cookie set"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Dev login is disabled (not in DevMode)"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "username is required"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not sign in"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/demo-login",
			Summary:     "Demo-mode username/password login",
			Description: "Auth.Mode = \"demo\" only: signs in the fixed demo account (username user, password 123456) and sets the signed Web oms_session cookie. Administrator accounts (including an administrator named user) are rejected. Returns 403 when demo mode is disabled or when the demo account is an administrator, and 401 for invalid credentials.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleDemoLogin,
			RequestType: DemoLoginRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: UserProfile{}, Description: "Signed in; oms_session cookie set"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Invalid username or password"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Demo login is disabled or the target account is an administrator"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "username or password is required"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not sign in"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/logout",
			Summary:     "Clear Web session",
			Description: "Expires the oms_session Web session cookie. Safe to call without an active session and does not require authentication; API tokens are revoked separately via /api/v1/auth/revoke.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleLogout,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Session cookie cleared"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/avatar",
			Summary:     "Upload current user's avatar",
			Description: "Multipart form upload with field `avatar` containing a JPEG image (maximum 8 MiB; the Web SPA downscales before upload). Replaces the current user's avatar atomically and returns the updated user profile.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleMeAvatarUpload,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: UserProfile{}, Description: "Updated user profile with hasAvatar and avatarVersion"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed multipart body, missing avatar file, file too large or not a JPEG"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not store avatar"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/me/avatar",
			Summary:     "Remove current user's avatar",
			Description: "Deletes the current user's avatar file. Idempotent: succeeds with 204 when no avatar exists.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleMeAvatarDelete,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Avatar removed"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not remove avatar"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/listening",
			Summary:     "Web listening lists and history",
			Description: "Web SPA listening projections for the caller: history (most recently played first), favorites (starred tracks, newest star first), frequent (most played first), unplayed, radio (relevance-weighted random) or new (newest added first; default). kind defaults to new. limit defaults to 20000 and is capped at 20000; offset defaults to 0. Local library rows are returned as full Song DTOs; FM preview rows without a library track are returned as minimal playable Song DTOs (streamable=true, downloadable=false). total equals the matching count when fully fetched, or one past the returned page when more rows remain.",
			Tag:         TagPlayback,
			Auth:        AuthUser,
			Handler:     (*Server).handleMeListening,
			QueryParams: []ParamSpec{
				{Name: "kind", Type: "string", Description: "history, favorites, frequent, radio, unplayed or new (default new)"},
				{Name: "limit", Type: "integer", Description: "Maximum items to return (default 20000, max 20000)"},
				{Name: "offset", Type: "integer", Description: "Zero-based result offset (default 0)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: Paginated[Song]{}, Description: "Paginated listening songs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid listening kind"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/listening/stats",
			Summary:     "Listening time statistics",
			Description: "Returns the caller's actual listened time aggregated from playback_events (sum of listenedMs reported by scrobble). from and to are inclusive Beijing calendar dates (YYYY-MM-DD); defaults to the last 30 days and the range is capped at 366 days. todayListenedMs always covers the current Beijing day. Optional songId filters all values to one resolved track. byDay lists Beijing days with events, with listenedMs summed from all unique events and plays counting completed events only. Durations are integer milliseconds.",
			Tag:         TagPlayback,
			Auth:        AuthUser,
			Handler:     (*Server).handleMeListeningStats,
			QueryParams: []ParamSpec{
				{Name: "from", Type: "string", Description: "Inclusive start date in Beijing time (YYYY-MM-DD, default to minus 29 days)"},
				{Name: "to", Type: "string", Description: "Inclusive end date in Beijing time (YYYY-MM-DD, default today)"},
				{Name: "songId", Type: "string", Description: "Optional song id; all totals and byDay are filtered to this track"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ListeningStatsResponse{}, Description: "Listening time totals and per-day breakdown"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found (songId)"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid date range or songId"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/stars",
			Summary:     "Star alias map for Web liked state",
			Description: "Returns the caller's starred track alias map: every playable representation (local id, virtual online ref such as prefix:id, or FM preview id) mapped to the canonical id used for edits. Mirrors the stars field of /api/admin/player/music?kind=state.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleMeStars,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: StarsResponse{}, Description: "Star alias map (empty object when nothing is starred)"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not load starred state"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/frequent-artists",
			Summary:     "Frequently played artists",
			Description: "Returns up to limit artists ordered by total play count (most played first) for the caller's recent listening shelf, with full artist summary metadata including album/song counts and cover fallback. limit defaults to 12 and is capped at 50 (the underlying query may return fewer).",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleMeFrequentArtists,
			QueryParams: []ParamSpec{
				{Name: "limit", Type: "integer", Description: "Maximum artists to return (default 12, max 50)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsOnly[ArtistSummary]{}, Description: "Frequently played artist summaries"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid limit"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not load frequent artists"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/tokens",
			Summary:     "List current user's API tokens",
			Description: "Lists the caller's long-lived client tokens (newest first) with display prefixes and usage metadata. Plaintext tokens are never returned after creation.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleListMyTokens,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsOnly[TokenDTO]{}, Description: "Caller's tokens"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not list tokens"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/tokens",
			Summary:     "Create an API token for the current user",
			Description: "Creates a long-lived client token owned by the caller. name is trimmed, required and capped at 120 characters. The plaintext token is returned once in the 201 response and cannot be retrieved later.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleCreateMyToken,
			RequestType: CreateTokenRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusCreated, Type: CreatedTokenResponse{}, Description: "Token created; plaintext returned once"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "name is required or exceeds 120 characters"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not create token"},
			},
		},
		{
			Method:      http.MethodPatch,
			Pattern:     "/api/v1/me/tokens/{id}",
			Summary:     "Rename one of the current user's API tokens",
			Description: "Renames the caller's token by id. name is trimmed, required and capped at 120 characters. Tokens owned by other users are indistinguishable from unknown ids and return 404.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleRenameMyToken,
			RequestType: RenameTokenRequest{},
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Token id", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: TokenDTO{}, Description: "Token renamed"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Token not found for this user"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "name is required or exceeds 120 characters"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not rename token"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/me/tokens/{id}",
			Summary:     "Revoke one of the current user's API tokens",
			Description: "Deletes the caller's token by id. Tokens owned by other users are indistinguishable from unknown ids and return 404.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleDeleteMyToken,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Token id", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Token revoked"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Token not found for this user"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not delete token"},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Session cookie helpers (format-compatible with internal/web)
// ---------------------------------------------------------------------------

func (s *Server) setWebSessionCookie(w http.ResponseWriter, username string) {
	payload := fmt.Sprintf("%s|%d", username, time.Now().Add(webSessionTTL).Unix())
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	_, _ = mac.Write([]byte(payload))
	value := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(s.cfg.BaseURL, "https://"),
		MaxAge:   int(webSessionTTL.Seconds()),
	})
}

func (s *Server) clearWebSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(s.cfg.BaseURL, "https://"),
	})
}

// ---------------------------------------------------------------------------
// Auth handlers
// ---------------------------------------------------------------------------

func (s *Server) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.EffectiveAuthMode() != "dev" {
		writeError(w, http.StatusForbidden, CodeForbidden, "Dev login is disabled", nil)
		return
	}
	var req DevLoginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "username is required", nil)
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	user, err := s.store.EnsureDevUser(r.Context(), username)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 dev login", "user", username, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not sign in", nil)
		return
	}
	s.setWebSessionCookie(w, user.Username)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.profileForUser(user))
}

func (s *Server) handleDemoLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.EffectiveAuthMode() != "demo" {
		writeError(w, http.StatusForbidden, CodeForbidden, "Demo login is disabled", nil)
		return
	}
	var req DemoLoginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	username := strings.TrimSpace(req.Username)
	password := req.Password
	if username == "" || password == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "username and password are required", nil)
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	// Administrator accounts are never allowed to sign in to a demo instance.
	if existing, err := s.store.UserByUsername(r.Context(), username); err == nil && existing.IsAdmin {
		writeError(w, http.StatusForbidden, CodeForbidden, "Administrator login is disabled in demo mode", nil)
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(DemoUsername)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(DemoPassword)) == 1
	if !userOK || !passOK {
		writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Invalid username or password", nil)
		return
	}
	user, err := s.store.EnsureDemoUser(r.Context(), DemoUsername)
	if err != nil {
		if errors.Is(err, store.ErrDemoAdminForbidden) {
			writeError(w, http.StatusForbidden, CodeForbidden, "Administrator login is disabled in demo mode", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 demo login", "user", username, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not sign in", nil)
		return
	}
	s.setWebSessionCookie(w, user.Username)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.profileForUser(user))
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.authn != nil && s.authn.Enabled() {
		s.authn.ClearSessionCookie(w)
		if sess := s.authn.CurrentSession(r.Context(), r); sess != nil {
			_ = s.authn.RevokeSessionByID(r.Context(), sess.UserID, sess.ID)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.clearWebSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Avatar handlers
// ---------------------------------------------------------------------------

func (s *Server) handleMeAvatarUpload(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	path := libraryfs.AvatarPath(s.avatarsDir, user.ID)
	if !saveAvatarJPEG(w, r, "avatar", path) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, s.profileForUser(user))
}

func (s *Server) handleMeAvatarDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	path := libraryfs.AvatarPath(s.avatarsDir, user.ID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		if s.log != nil {
			s.log.Warn("apiv1 delete avatar", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not remove avatar", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// saveAvatarJPEG reads the multipart field from r, validates JPEG magic bytes
// and atomically writes it to target. It writes the v1 error response and
// returns false on failure.
func saveAvatarJPEG(w http.ResponseWriter, r *http.Request, field, target string) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarUploadBytes)
	if err := r.ParseMultipartForm(maxAvatarUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid avatar upload (multipart JPEG up to 8 MiB)", nil)
		return false
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile(field)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Missing avatar file", nil)
		return false
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxAvatarUploadBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Could not read avatar file", nil)
		return false
	}
	if len(data) < 3 || len(data) > maxAvatarUploadBytes ||
		data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Avatar must be a JPEG image up to 8 MiB", nil)
		return false
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store avatar", nil)
		return false
	}
	tmp, err := os.CreateTemp(dir, ".avatar-upload-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store avatar", nil)
		return false
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store avatar", nil)
		return false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store avatar", nil)
		return false
	}
	_ = os.Chmod(tmpName, 0o644)
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not store avatar", nil)
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Listening / stars / frequent artists
// ---------------------------------------------------------------------------

func (s *Server) handleMeListening(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind == "" {
		kind = "new"
	}
	switch kind {
	case "history", "favorites", "frequent", "radio", "unplayed", "new":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Invalid listening kind; expected history, favorites, frequent, radio, unplayed or new", nil)
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	offset, limit := pagination(r, maxListeningLimit, maxListeningLimit)
	if offset > int(^uint(0)>>1)-limit-1 {
		offset = 0
	}
	rows, err := s.store.Listening(r.Context(), user.ID, kind, offset+limit+1)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 listening", "user", user.ID, "kind", kind, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load listening songs", nil)
		return
	}
	total := len(rows)
	var pageRows []store.ListeningSong
	if offset < len(rows) {
		pageRows = rows[offset:]
		if len(pageRows) > limit {
			pageRows = pageRows[:limit]
		}
	}
	items, err := s.listeningSongList(r.Context(), user.ID, pageRows)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 listening map", "user", user.ID, "kind", kind, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load listening songs", nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, Paginated[Song]{Items: items, Total: total, Offset: offset, Limit: limit})
}

var listeningStatsZone = time.FixedZone("CST", 8*3600)

const (
	maxListeningStatsDays  = 366
	maxScrobbleListenedSec = 86400
)

func parseListeningDate(raw string) (time.Time, error) {
	return time.ParseInLocation(time.DateOnly, raw, listeningStatsZone)
}

func (s *Server) handleMeListeningStats(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	now := time.Now().In(listeningStatsZone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, listeningStatsZone)
	to := today
	from := to.AddDate(0, 0, -(30 - 1))
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		parsed, err := parseListeningDate(raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "to must be a YYYY-MM-DD date", nil)
			return
		}
		to = parsed
		from = to.AddDate(0, 0, -(30 - 1))
	}
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		parsed, err := parseListeningDate(raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "from must be a YYYY-MM-DD date", nil)
			return
		}
		from = parsed
	}
	if from.After(to) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "from must not be after to", nil)
		return
	}
	if int(to.Sub(from)/(24*time.Hour))+1 > maxListeningStatsDays {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "date range must not exceed 366 days", nil)
		return
	}
	songID := strings.TrimSpace(q.Get("songId"))
	if songID != "" {
		track, found := s.resolveTrack(r.Context(), songID)
		if !found {
			writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
			return
		}
		songID = track.ID
	}
	startUTC := from.UTC()
	endUTC := to.AddDate(0, 0, 1).UTC()
	total, err := s.store.PlaybackListenedTotal(r.Context(), user.ID, songID, startUTC, endUTC)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 listening stats total", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load listening stats", nil)
		return
	}
	todayTotal, err := s.store.PlaybackListenedTotal(r.Context(), user.ID, songID, today.UTC(), today.AddDate(0, 0, 1).UTC())
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 listening stats today", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load listening stats", nil)
		return
	}
	days, err := s.store.PlaybackListenedByDay(r.Context(), user.ID, songID, startUTC, endUTC)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 listening stats by day", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load listening stats", nil)
		return
	}
	out := ListeningStatsResponse{
		From:            from.Format(time.DateOnly),
		To:              to.Format(time.DateOnly),
		SongID:          songID,
		TotalListenedMs: total,
		TodayListenedMs: todayTotal,
		ByDay:           make([]ListeningDayStat, 0, len(days)),
	}
	for _, d := range days {
		out.ByDay = append(out.ByDay, ListeningDayStat{Day: d.Day, ListenedMs: d.ListenedMs, Plays: d.Plays})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listeningSongList(ctx context.Context, userID string, rows []store.ListeningSong) ([]Song, error) {
	items := make([]Song, 0, len(rows))
	if len(rows) == 0 {
		return items, nil
	}
	ids := make([]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if !seen[row.ID] {
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	tracks, err := s.store.TracksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	localTracks := make([]store.Track, 0, len(tracks))
	added := make(map[string]bool, len(tracks))
	for _, row := range rows {
		t, ok := tracks[row.ID]
		if !ok || added[row.ID] {
			continue
		}
		added[row.ID] = true
		localTracks = append(localTracks, t)
	}
	localSongs, err := s.SongList(ctx, userID, localTracks)
	if err != nil {
		return nil, err
	}
	localByID := make(map[string]Song, len(localSongs))
	for _, song := range localSongs {
		localByID[song.ID] = song
	}
	nonLocalIDs := make([]string, 0)
	for _, row := range rows {
		if _, ok := localByID[row.ID]; !ok {
			nonLocalIDs = append(nonLocalIDs, row.ID)
		}
	}
	ann := map[string]store.Annotation{}
	if len(nonLocalIDs) > 0 {
		ann, err = s.store.Annotations(ctx, userID, "track", nonLocalIDs)
		if err != nil {
			return nil, err
		}
	}
	stars, err := s.store.StarKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if song, ok := localByID[row.ID]; ok {
			song.PlayCount = row.Count
			song.LastPlayedAt = stringPtrOrNil(row.Played)
			if _, starred := stars[row.ID]; starred {
				song.Starred = true
			}
			items = append(items, song)
			continue
		}
		song := Song{
			ID:            row.ID,
			Title:         row.Title,
			SortTitle:     row.Title,
			ArtistID:      row.ArtistID,
			Artist:        row.Artist,
			DisplayArtist: row.Artist,
			AlbumID:       row.AlbumID,
			Album:         row.Album,
			AlbumArtist:   row.Artist,
			Genres:        []GenreRef{},
			CoverArt:      s.coverArtRef(row.Cover),
			Duration:      row.Duration,
			Source:        row.Source,
			Streamable:    true,
			Downloadable:  false,
			PlayCount:     row.Count,
			LastPlayedAt:  stringPtrOrNil(row.Played),
		}
		if song.Source == "" {
			song.Source = "local"
		}
		if a, ok := ann[row.ID]; ok && a.StarredAt != "" {
			song.Starred = true
			v := a.StarredAt
			song.StarredAt = &v
		}
		if _, starred := stars[row.ID]; starred {
			song.Starred = true
		}
		items = append(items, song)
	}
	return items, nil
}

func stringPtrOrNil(v string) *string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return &v
}

func (s *Server) handleMeStars(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	stars, err := s.store.StarKeys(r.Context(), user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 stars", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load starred state", nil)
		return
	}
	if stars == nil {
		stars = map[string]string{}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, StarsResponse{Stars: stars})
}

func (s *Server) handleMeFrequentArtists(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	limit := frequentArtistDefault
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
				"limit must be a positive integer", nil)
			return
		}
		if n > frequentArtistMax {
			n = frequentArtistMax
		}
		limit = n
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	artists, err := s.store.FrequentArtists(r.Context(), user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 frequent artists", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load frequent artists", nil)
		return
	}
	if len(artists) > limit {
		artists = artists[:limit]
	}
	ids := make([]string, 0, len(artists))
	for _, a := range artists {
		ids = append(ids, a.ID)
	}
	ann := map[string]store.Annotation{}
	if len(ids) > 0 {
		ann, err = s.store.Annotations(r.Context(), user.ID, "artist", ids)
		if err != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load frequent artists", nil)
			return
		}
	}
	items := make([]ArtistSummary, 0, len(artists))
	for _, a := range artists {
		artist := a
		albumCount, songCount := 0, 0
		if stats, err := s.store.ArtistStats(r.Context(), a.ID); err == nil {
			artist = stats.Artist
			albumCount, songCount = stats.AlbumCount, stats.SongCount
		}
		items = append(items, s.ArtistSummaryDTO(artist, albumCount, songCount, ann[a.ID].StarredAt))
	}
	writeJSON(w, http.StatusOK, ItemsOnly[ArtistSummary]{Items: items})
}

// ---------------------------------------------------------------------------
// Token handlers
// ---------------------------------------------------------------------------

func tokenToDTO(t store.Token) TokenDTO {
	source := t.Source
	if source == "" {
		source = store.TokenSourceManual
	}
	return TokenDTO{
		ID:         t.ID,
		Name:       t.Name,
		Prefix:     t.Prefix,
		Source:     source,
		CreatedAt:  t.CreatedAt,
		LastUsedAt: t.LastUsedAt,
		LastUsedIP: t.LastUsedIP,
	}
}

func (s *Server) handleListMyTokens(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.auth == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Auth service unavailable", nil)
		return
	}
	tokens, err := s.auth.ListTokens(r.Context(), user.ID)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 list tokens", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not list tokens", nil)
		return
	}
	items := make([]TokenDTO, 0, len(tokens))
	for _, t := range tokens {
		items = append(items, tokenToDTO(t))
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, ItemsOnly[TokenDTO]{Items: items})
}

func (s *Server) handleCreateMyToken(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req CreateTokenRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxTokenNameLen {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			fmt.Sprintf("name is required and must be at most %d characters", maxTokenNameLen), nil)
		return
	}
	if s.auth == nil || s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Auth service unavailable", nil)
		return
	}
	plain, id, err := s.auth.CreateToken(r.Context(), user.ID, name)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 create token", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create token", nil)
		return
	}
	tok, err := s.store.Token(r.Context(), id)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 load created token", "user", user.ID, "id", id, "err", err)
		}
		// The token was created; fall back to values derivable without the row.
		tok = &store.Token{
			ID:        id,
			UserID:    user.ID,
			Name:      name,
			Prefix:    auth.DisplayPrefix(plain),
			CreatedAt: isoNow(),
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusCreated, CreatedTokenResponse{
		ID:        tok.ID,
		Name:      tok.Name,
		Token:     plain,
		Prefix:    tok.Prefix,
		CreatedAt: tok.CreatedAt,
	})
}

func (s *Server) handleRenameMyToken(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Token not found", nil)
		return
	}
	var req RenameTokenRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxTokenNameLen {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			fmt.Sprintf("name is required and must be at most %d characters", maxTokenNameLen), nil)
		return
	}
	if s.auth == nil || s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Auth service unavailable", nil)
		return
	}
	if err := s.auth.RenameToken(r.Context(), user.ID, id, name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Token not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 rename token", "user", user.ID, "token", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not rename token", nil)
		return
	}
	tok, err := s.store.Token(r.Context(), id)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 load renamed token", "user", user.ID, "id", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not rename token", nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, tokenToDTO(*tok))
}

func (s *Server) handleDeleteMyToken(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "Token not found", nil)
		return
	}
	if s.auth == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Auth service unavailable", nil)
		return
	}
	if err := s.auth.DeleteToken(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Token not found", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 delete token", "user", user.ID, "token", id, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not delete token", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

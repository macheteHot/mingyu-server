package apiv1

import (
	"net/http"
	"strings"
)

// AuthMode describes how a route authenticates callers. It is exposed as
// machine-readable metadata for the API documentation generator and must match
// the handler behavior.
type AuthMode string

const (
	AuthPublic       AuthMode = "public"
	AuthUser         AuthMode = "user"
	AuthUserOrSigned AuthMode = "userOrSigned"
)

// Documentation tag names shared by route declarations.
const (
	TagServer    = "Server"
	TagAuth      = "Auth"
	TagMe        = "Me"
	TagMedia     = "Media"
	TagLibrary   = "Library"
	TagPlaylists = "Playlists"
	TagFavorites = "Favorites"
	TagSearch    = "Search"
	TagLyrics    = "Lyrics"
	TagPlayback  = "Playback"
	TagHome      = "Home"
)

// ParamSpec describes one path or query parameter for generated docs.
type ParamSpec struct {
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"`
	Description string   `json:"description,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}

// ResponseSpec documents one response status. Type is a zero Go DTO value (for
// example ServerInfo{} or ErrorResponse{}); nil means no body / binary / other.
type ResponseSpec struct {
	Status      int
	Type        any
	OneOf       []any
	Description string
	// MediaTypes optionally overrides binary response Content-Types for docs.
	MediaTypes []string
}

// RouteSpec is the single source of truth for one /api/v1 endpoint. The runtime
// handler registration in Server.Handler and the generated API docs both read
// the same declarations.
//
// Pattern is the path pattern without a method, for example "/api/v1/me" or
// "/api/v1/songs/{id}". Handler has the method-expression shape
// (*Server).handleX.
type RouteSpec struct {
	Method        string
	Pattern       string
	Summary       string
	Description   string
	Tag           string
	Auth          AuthMode
	Handler       func(*Server, http.ResponseWriter, *http.Request)
	RequestType   any
	ResponseTypes []ResponseSpec
	QueryParams   []ParamSpec
	PathParams    []ParamSpec
}

// coreRoutes declares the foundation endpoints owned by the core package.
func coreRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/server/info",
			Summary:     "Server and auth discovery",
			Description: "Public server capabilities, API version, configured auth/login URLs and cached GitHub Releases update metadata (omitted when the release check has not succeeded).",
			Tag:         TagServer,
			Auth:        AuthPublic,
			Handler:     (*Server).handleServerInfo,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ServerInfo{}, Description: "Server information and capabilities"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/revoke",
			Summary:     "Revoke the current token",
			Description: "Revokes the bearer token or X-API-Key used for this request.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleAuthRevoke,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Token revoked"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Request was not authenticated with a revocable token"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing, invalid or already revoked token"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me",
			Summary:     "Current user profile",
			Description: "Returns the authenticated user's profile and avatar version.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleMe,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: UserProfile{}, Description: "Current user profile"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
			},
		},
		{
			Method:      http.MethodPatch,
			Pattern:     "/api/v1/me/preferences",
			Summary:     "Update current user playback preferences",
			Description: "Updates caller-controlled playback preferences. Currently supports {cacheSongs: bool}: when true, the newest FM recommendation batch's temporary plugin songs are automatically prefetched into the temporary playback cache. Returns the updated user profile.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleMePreferences,
			RequestType: UpdatePreferencesRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: UserProfile{}, Description: "Updated user profile with preferences"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body or missing cacheSongs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not update preferences"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/avatar",
			Summary:     "Current user's avatar JPEG",
			Description: "Returns the current user's JPEG avatar with ETag, Last-Modified, conditional requests and Range support. Supports global image query parameters width, height and format (jpeg, png, webp, avif). When format is omitted, the Accept header is used as a fallback to choose AVIF or WebP when preferred.",
			Tag:         TagMe,
			Auth:        AuthUserOrSigned,
			Handler:     (*Server).handleMeAvatar,
			QueryParams: []ParamSpec{
				{Name: "width", Type: "integer", Description: "Optional output width in pixels (1-4096; alias w)"},
				{Name: "height", Type: "integer", Description: "Optional output height in pixels (1-4096; alias h)"},
				{Name: "format", Type: "string", Description: "Optional output format: jpeg, jpg, png, webp or avif (alias fmt)", Enum: []string{"jpeg", "jpg", "png", "webp", "avif"}},
				{Name: "uid", Type: "string", Description: "Signed media user id"},
				{Name: "exp", Type: "integer", Description: "Signed media expiry (Unix seconds)"},
				{Name: "sig", Type: "string", Description: "Signed media HMAC signature"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "Avatar image (JPEG by default; width/height/format may convert it)", MediaTypes: []string{"image/jpeg", "image/png", "image/webp", "image/avif"}},
				{Status: http.StatusNotModified, Type: nil, Description: "Avatar unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication/signature"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Avatar not found"},
			},
		},
	}
}

// AllRoutes returns the complete ordered route table. It works without a
// Server instance (handlers are method expressions) so documentation
// generators can inspect the API directly.
func AllRoutes() []RouteSpec {
	routes := make([]RouteSpec, 0, 64)
	routes = append(routes, coreRoutes()...)
	routes = append(routes, mediaRoutes()...)
	routes = append(routes, spectrogramRoutes()...)
	routes = append(routes, homeRoutes()...)
	routes = append(routes, libraryRoutes()...)
	routes = append(routes, processingRoutes()...)
	routes = append(routes, radioRoutes()...)
	routes = append(routes, playlistRoutes()...)
	routes = append(routes, favoriteRoutes()...)
	routes = append(routes, searchRoutes()...)
	routes = append(routes, lyricsRoutes()...)
	routes = append(routes, songIssueRoutes()...)
	routes = append(routes, eventRoutes()...)
	// Web SPA compatibility/extension routes (still served by /api/v1).
	routes = append(routes, webAuthRoutes()...)
	routes = append(routes, appHandoffRoutes()...)
	routes = append(routes, webPlaylistExtraRoutes()...)
	routes = append(routes, webFMRoutes()...)
	routes = append(routes, webLibraryRoutes()...)
	routes = append(routes, webStatsRoutes()...)
	routes = append(routes, authnRoutes()...)
	routes = append(routes, qrLoginRoutes()...)
	return routes
}

// Routes is an alias for AllRoutes.
func Routes() []RouteSpec { return AllRoutes() }

func (s *Server) routes() []RouteSpec { return AllRoutes() }

func routeMuxPattern(spec RouteSpec) string {
	pattern := strings.TrimSpace(spec.Pattern)
	method := strings.TrimSpace(spec.Method)
	if method == "" || method == "*" {
		return pattern
	}
	prefix := strings.ToUpper(method) + " "
	if len(pattern) >= len(prefix) && strings.EqualFold(pattern[:len(prefix)], prefix) {
		return pattern
	}
	return strings.ToUpper(method) + " " + pattern
}

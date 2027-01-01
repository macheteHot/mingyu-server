package apiv1

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const favoritesSummaryLimit = 100

// favoriteRoutes declares the /api/v1/favorites endpoints.
func favoriteRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/favorites",
			Summary:     "Starred favorites summary",
			Description: "Returns the first page (up to 100 items each) of the caller's starred songs, albums and artists. Supports ETag and If-None-Match (304). Responses carry ETag, Cache-Control: private, no-cache and Vary: Authorization; matching If-None-Match returns 304 Not Modified with an empty body.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoritesSummary,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: FavoriteLists{}, Description: "First page of starred songs, albums and artists"},
				{Status: http.StatusNotModified, Type: nil, Description: "Favorites summary unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/favorites/{type}",
			Summary:     "Paginated starred list by type",
			Description: "Lists the caller's starred items of one type (songs, albums or artists) with offset/limit pagination. Supports ETag and If-None-Match (304). Responses carry ETag, Cache-Control: private, no-cache and Vary: Authorization; matching If-None-Match returns 304 Not Modified with an empty body.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoriteList,
			PathParams: []ParamSpec{
				{Name: "type", Type: "string", Description: "Favorite item type: songs, albums or artists", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "offset", Type: "integer", Description: "Result offset (default 0)"},
				{Name: "limit", Type: "integer", Description: "Page size (default 50, max 200)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, OneOf: []any{Paginated[Song]{}, Paginated[Album]{}, Paginated[ArtistSummary]{}}, Description: "Paginated list of Song, Album or ArtistSummary depending on type"},
				{Status: http.StatusNotModified, Type: nil, Description: "Favorite list unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid favorite type"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodPut,
			Pattern:     "/api/v1/favorites/{type}/{id}",
			Summary:     "Star a song, album or artist",
			Description: "Idempotently marks an item as starred. For songs, plugin temporary song ids (and legacy source references) are accepted when sources are enabled; starring a temporary song also requests its download into the library. Unknown ids return 404; invalid types return 422.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoriteStar,
			PathParams: []ParamSpec{
				{Name: "type", Type: "string", Description: "Favorite item type: songs, albums or artists", Required: true},
				{Name: "id", Type: "string", Description: "Library item id, or a plugin temporary song id (or legacy source reference)", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Item starred"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Unknown item id, or sources disabled for a virtual id"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid favorite type or id"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Source unavailable or could not request virtual song download"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/favorites/{type}/{id}",
			Summary:     "Unstar a song, album or artist",
			Description: "Idempotently clears an item's starred state. For songs, plugin temporary song ids (and legacy source references) are cleared when sources are enabled. Unknown ids return 404; invalid types return 422.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoriteUnstar,
			PathParams: []ParamSpec{
				{Name: "type", Type: "string", Description: "Favorite item type: songs, albums or artists", Required: true},
				{Name: "id", Type: "string", Description: "Library item id, or a plugin temporary song id (or legacy source reference)", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Item unstarred"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Unknown item id, or sources disabled for a virtual id"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid favorite type or id"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Source unavailable or could not update virtual song"},
			},
		},
	}
}

// favoriteType maps the public /favorites/{type} segment to the internal
// annotation item type. It returns "" for unrecognized types.
func favoriteType(raw string) string {
	switch raw {
	case "songs":
		return "track"
	case "albums":
		return "album"
	case "artists":
		return "artist"
	default:
		return ""
	}
}

func (s *Server) handleFavoritesSummary(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	songs, err := s.favoriteSongs(ctx, user.ID, favoritesSummaryLimit, 0)
	if err != nil {
		s.writeFavoriteError(w, "load favorite songs", err)
		return
	}
	albums, err := s.favoriteAlbums(ctx, user.ID, favoritesSummaryLimit, 0)
	if err != nil {
		s.writeFavoriteError(w, "load favorite albums", err)
		return
	}
	artists, err := s.favoriteArtists(ctx, user.ID, favoritesSummaryLimit, 0)
	if err != nil {
		s.writeFavoriteError(w, "load favorite artists", err)
		return
	}
	writeConditionalJSON(w, r, http.StatusOK, FavoriteLists{Songs: songs, Albums: albums, Artists: artists}, "favorites-summary", user.ID)
}

func (s *Server) handleFavoriteList(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	itemType := favoriteType(r.PathValue("type"))
	if itemType == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Invalid favorite type; expected songs, albums or artists", nil)
		return
	}
	offset, limit := pagination(r, 50, 200)
	ctx := r.Context()

	switch itemType {
	case "track":
		page, err := s.favoriteSongs(ctx, user.ID, limit, offset)
		if err != nil {
			s.writeFavoriteError(w, "load favorite songs", err)
			return
		}
		writeConditionalJSON(w, r, http.StatusOK, page, "favorites-list", user.ID)
	case "album":
		page, err := s.favoriteAlbums(ctx, user.ID, limit, offset)
		if err != nil {
			s.writeFavoriteError(w, "load favorite albums", err)
			return
		}
		writeConditionalJSON(w, r, http.StatusOK, page, "favorites-list", user.ID)
	case "artist":
		page, err := s.favoriteArtists(ctx, user.ID, limit, offset)
		if err != nil {
			s.writeFavoriteError(w, "load favorite artists", err)
			return
		}
		writeConditionalJSON(w, r, http.StatusOK, page, "favorites-list", user.ID)
	}
}

func (s *Server) handleFavoriteStar(w http.ResponseWriter, r *http.Request) {
	s.handleFavoriteMutation(w, r, true)
}

func (s *Server) handleFavoriteUnstar(w http.ResponseWriter, r *http.Request) {
	s.handleFavoriteMutation(w, r, false)
}

func (s *Server) handleFavoriteMutation(w http.ResponseWriter, r *http.Request, starred bool) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	itemType := favoriteType(r.PathValue("type"))
	if itemType == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Invalid favorite type; expected songs, albums or artists", nil)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Favorite item id is required", nil)
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	ctx := r.Context()

	if itemType == "track" {
		// Local library tracks use the local annotation path.
		if t, found := s.resolveTrack(ctx, id); found {
			if err := s.store.SetStarV1(ctx, user.ID, "track", t.ID, starred); err != nil {
				s.writeFavoriteError(w, "update favorite", err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Plugin temporary songs share one identity model. Starring queues the
		// download into the library while using the same stable id.
		if pt, found := s.lookupPluginTrack(ctx, id); found {
			if starred && (s.online == nil || !s.online.Enabled()) {
				writeError(w, http.StatusNotFound, CodeNotFound, "Favorite target not found", nil)
				return
			}
			if s.online == nil {
				if err := s.store.SetStarV1(ctx, user.ID, "track", pt.ID, starred); err != nil {
					s.writeFavoriteError(w, "update favorite", err)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if err := s.online.StarTrack(ctx, user.ID, pt.ID, starred); err != nil {
				if s.log != nil {
					s.log.Warn("apiv1 favorite plugin star", "user", user.ID, "id", pt.ID, "starred", starred, "err", err)
				}
				if starred {
					writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
						"Could not update song favorite", nil)
					return
				}
				s.writeFavoriteError(w, "update favorite", err)
				return
			}
			if err := s.store.SetStarV1(ctx, user.ID, "track", pt.ID, starred); err != nil {
				s.writeFavoriteError(w, "update favorite", err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.isVirtualOnlineTrackID(ctx, id) {
			if s.online == nil || !s.online.Enabled() {
				writeError(w, http.StatusNotFound, CodeNotFound, "Favorite target not found", nil)
				return
			}
			pt, err := s.online.EnsurePluginTrackRef(ctx, id)
			if err != nil {
				if s.log != nil {
					s.log.Warn("apiv1 favorite virtual resolve", "user", user.ID, "id", id, "err", err)
				}
				if starred {
					writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
						"Could not update song favorite", nil)
					return
				}
				writeError(w, http.StatusNotFound, CodeNotFound, "Favorite target not found", nil)
				return
			}
			if starred {
				if err := s.online.StarTrack(ctx, user.ID, pt.ID, true); err != nil {
					if s.log != nil {
						s.log.Warn("apiv1 favorite virtual star", "user", user.ID, "id", pt.ID, "err", err)
					}
					writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
						"Could not update song favorite", nil)
					return
				}
			}
			if err := s.store.SetStarV1(ctx, user.ID, "track", pt.ID, starred); err != nil {
				s.writeFavoriteError(w, "update favorite", err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "Favorite target not found", nil)
		return
	}

	exists, err := s.store.StarTargetExists(ctx, itemType, id)
	if err != nil {
		s.writeFavoriteError(w, "check favorite target", err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, CodeNotFound, "Favorite target not found", nil)
		return
	}
	if err := s.store.SetStarV1(ctx, user.ID, itemType, id, starred); err != nil {
		s.writeFavoriteError(w, "update favorite", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// isVirtualOnlineTrackID reports whether id is a virtual online song reference
// that can be starred without a local track row: prefix:id refs or any other
// source-ref shape accepted by online.ParseRef.
func (s *Server) isVirtualOnlineTrackID(ctx context.Context, id string) bool {
	if _, ok := s.lookupPluginTrack(ctx, id); ok {
		return true
	}
	if s.online == nil {
		return false
	}
	prefix, _, ok := s.online.ParseRef(id)
	return ok && prefix != "hint"
}

func (s *Server) favoriteSongs(ctx context.Context, userID string, limit, offset int) (Paginated[Song], error) {
	if s.store == nil {
		return Paginated[Song]{}, errStoreUnavailable
	}
	page, total, err := s.store.StarredSongsPage(ctx, userID, limit, offset)
	if err != nil {
		return Paginated[Song]{}, err
	}
	localTracks := make([]store.Track, 0, len(page))
	plugins := make([]store.PluginTrack, 0, len(page))
	for _, entry := range page {
		if entry.Track != nil {
			localTracks = append(localTracks, *entry.Track)
		} else if entry.Plugin != nil {
			plugins = append(plugins, *entry.Plugin)
		}
	}
	localSongs, err := s.SongList(ctx, userID, localTracks)
	if err != nil {
		return Paginated[Song]{}, err
	}
	localByID := make(map[string]Song, len(localSongs))
	for _, song := range localSongs {
		localByID[song.ID] = song
	}
	pluginSongs, err := s.pluginSongsForUser(ctx, userID, plugins)
	if err != nil {
		return Paginated[Song]{}, err
	}
	items := make([]Song, 0, len(page))
	for _, entry := range page {
		if song, ok := localByID[entry.ID]; ok {
			song.Starred = true
			if entry.StarredAt != "" {
				v := entry.StarredAt
				song.StarredAt = &v
			}
			items = append(items, song)
			continue
		}
		if song, ok := pluginSongs[entry.ID]; ok {
			song.Starred = true
			if entry.StarredAt != "" {
				v := entry.StarredAt
				song.StarredAt = &v
			}
			items = append(items, song)
		}
	}
	return Paginated[Song]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (s *Server) favoriteAlbums(ctx context.Context, userID string, limit, offset int) (Paginated[Album], error) {
	if s.store == nil {
		return Paginated[Album]{}, errStoreUnavailable
	}
	albums, total, err := s.store.StarredAlbumsPage(ctx, userID, limit, offset)
	if err != nil {
		return Paginated[Album]{}, err
	}
	items, err := s.AlbumList(ctx, userID, albums)
	if err != nil {
		return Paginated[Album]{}, err
	}
	if items == nil {
		items = []Album{}
	}
	return Paginated[Album]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (s *Server) favoriteArtists(ctx context.Context, userID string, limit, offset int) (Paginated[ArtistSummary], error) {
	if s.store == nil {
		return Paginated[ArtistSummary]{}, errStoreUnavailable
	}
	artists, total, err := s.store.StarredArtistsPage(ctx, userID, limit, offset)
	if err != nil {
		return Paginated[ArtistSummary]{}, err
	}
	items, err := s.ArtistSummaryList(ctx, userID, artists)
	if err != nil {
		return Paginated[ArtistSummary]{}, err
	}
	if items == nil {
		items = []ArtistSummary{}
	}
	return Paginated[ArtistSummary]{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (s *Server) writeFavoriteError(w http.ResponseWriter, op string, err error) {
	if s.log != nil {
		s.log.Warn("apiv1 favorites", "op", op, "err", err)
	}
	writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not load favorites", nil)
}

var errStoreUnavailable = errors.New("store unavailable")

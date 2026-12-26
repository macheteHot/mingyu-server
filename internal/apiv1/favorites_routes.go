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
			Description: "Returns the first page (up to 100 items each) of the caller's starred songs, albums and artists.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoritesSummary,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: FavoriteLists{}, Description: "First page of starred songs, albums and artists"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/favorites/{type}",
			Summary:     "Paginated starred list by type",
			Description: "Lists the caller's starred items of one type (songs, albums or artists) with offset/limit pagination.",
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
			Description: "Idempotently marks an item as starred. For songs, virtual source references (prefix:id and FM preview ids) are accepted when sources are enabled; starring a virtual source track also requests its download into the library. Unknown ids return 404; invalid types return 422.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoriteStar,
			PathParams: []ParamSpec{
				{Name: "type", Type: "string", Description: "Favorite item type: songs, albums or artists", Required: true},
				{Name: "id", Type: "string", Description: "Library item id, or a virtual online song id (prefix:id / FM preview)", Required: true},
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
			Description: "Idempotently clears an item's starred state. For songs, virtual source references (prefix:id and FM preview ids) are cleared when sources are enabled. Unknown ids return 404; invalid types return 422.",
			Tag:         TagFavorites,
			Auth:        AuthUser,
			Handler:     (*Server).handleFavoriteUnstar,
			PathParams: []ParamSpec{
				{Name: "type", Type: "string", Description: "Favorite item type: songs, albums or artists", Required: true},
				{Name: "id", Type: "string", Description: "Library item id, or a virtual online song id (prefix:id / FM preview)", Required: true},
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
	writeJSON(w, http.StatusOK, FavoriteLists{Songs: songs, Albums: albums, Artists: artists})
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
		writeJSON(w, http.StatusOK, page)
	case "album":
		page, err := s.favoriteAlbums(ctx, user.ID, limit, offset)
		if err != nil {
			s.writeFavoriteError(w, "load favorite albums", err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	case "artist":
		page, err := s.favoriteArtists(ctx, user.ID, limit, offset)
		if err != nil {
			s.writeFavoriteError(w, "load favorite artists", err)
			return
		}
		writeJSON(w, http.StatusOK, page)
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
	exists, err := s.store.StarTargetExists(ctx, itemType, id)
	if err != nil {
		s.writeFavoriteError(w, "check favorite target", err)
		return
	}
	if !exists {
		if itemType == "track" && s.isVirtualOnlineTrackID(id) {
			if s.online == nil || !s.online.Enabled() {
				writeError(w, http.StatusNotFound, CodeNotFound, "Favorite target not found", nil)
				return
			}
			if err := s.online.StarTrack(ctx, user.ID, id, starred); err != nil {
				if s.log != nil {
					s.log.Warn("apiv1 favorite virtual star", "user", user.ID, "id", id, "starred", starred, "err", err)
				}
				writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable,
					"Could not update song favorite", nil)
				return
			}
			// online.StarTrack handles FM preview download; write the v1 star
			// explicitly as well.
			if err := s.store.SetStarV1(ctx, user.ID, "track", id, starred); err != nil {
				s.writeFavoriteError(w, "update favorite", err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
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
// that can be starred without a local track row: prefix:id refs, FM preview
// ids, or any other source-ref shape accepted by online.ParseRef.
func (s *Server) isVirtualOnlineTrackID(id string) bool {
	if strings.HasPrefix(id, store.FMPreviewPrefix) {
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
	tracks, total, err := s.store.StarredTracksPage(ctx, userID, limit, offset)
	if err != nil {
		return Paginated[Song]{}, err
	}
	items, err := s.SongList(ctx, userID, tracks)
	if err != nil {
		return Paginated[Song]{}, err
	}
	if items == nil {
		items = []Song{}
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

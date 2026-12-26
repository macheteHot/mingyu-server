package apiv1

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	libDefaultLimit = 50
	libMaxLimit     = 200
)

// libraryRoutes declares the /api/v1 Library endpoints. All of them require an
// authenticated user; sort values are validated strictly (unknown values return
// 422 validation_failed).
func libraryRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/artists",
			Summary:     "Paginated artist list and alphabet index",
			Description: "Lists visible artists with aggregate album/song counts, the caller's starred state and an A-Z/# index over all matching artists. sort is one of sortName (default), name, recent or frequent; an unknown sort returns 422 validation_failed.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleArtists,
			QueryParams: []ParamSpec{
				{Name: "offset", Type: "integer", Description: "Non-negative result offset (default 0)"},
				{Name: "limit", Type: "integer", Description: "Page size (default 50, max 200)"},
				{Name: "sort", Type: "string", Description: "sortName (default), name, recent or frequent"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ArtistList{}, Description: "Paginated artists and initial index"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid sort parameter"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/artists/{id}",
			Summary:     "Artist detail with albums, top songs and similar artists",
			Description: "Returns one visible artist, a limited slice of its albums (ordered by year then name), top songs by play count, and similar local artists. Unknown or hidden artists return 404 not_found.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleArtistDetail,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Artist id", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "albumLimit", Type: "integer", Description: "Maximum albums to include (default 50, max 200)"},
				{Name: "topSongLimit", Type: "integer", Description: "Maximum top songs to include (default 10, max 100)"},
				{Name: "similarLimit", Type: "integer", Description: "Maximum similar artists to include (default 10, max 50)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ArtistDetail{}, Description: "Artist detail"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Artist not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/artists/{id}/top-songs",
			Summary:     "Artist top songs",
			Description: "Returns an artist's visible songs ordered by play count/top score. Unknown or hidden artists return 404 not_found.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleArtistTopSongs,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Artist id", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "limit", Type: "integer", Description: "Maximum songs to return (default 10, max 100)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsTotal[Song]{}, Description: "Top songs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Artist not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/albums",
			Summary:     "Paginated and filtered album list",
			Description: "Lists visible albums with optional year range, exact genre and artist filters. sort is one of newest (default), recent, frequent, random, title, year or artist; an unknown sort returns 422 validation_failed. recent/frequent reflect the caller's play history.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleAlbums,
			QueryParams: []ParamSpec{
				{Name: "offset", Type: "integer", Description: "Non-negative result offset (default 0)"},
				{Name: "limit", Type: "integer", Description: "Page size (default 50, max 200)"},
				{Name: "sort", Type: "string", Description: "newest (default), recent, frequent, random, title, year or artist"},
				{Name: "fromYear", Type: "integer", Description: "Inclusive minimum album year"},
				{Name: "toYear", Type: "integer", Description: "Inclusive maximum album year"},
				{Name: "genre", Type: "string", Description: "Exact genre present on a visible album track"},
				{Name: "artistId", Type: "string", Description: "Filter by album artist id"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: Paginated[Album]{}, Description: "Paginated albums"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid sort parameter"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/albums/{id}",
			Summary:     "Album metadata and ordered songs",
			Description: "Returns one visible album and its songs ordered by disc number, track number, then title. Unknown or empty albums return 404 not_found.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleAlbumDetail,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Album id", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: AlbumDetail{}, Description: "Album detail and ordered songs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Album not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs",
			Summary:     "Paginated and filtered song list",
			Description: "Lists visible songs with optional exact genre, artist, album and inclusive year range filters. sort is one of title (default), artist, album, added, year or duration; an unknown sort returns 422 validation_failed.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongs,
			QueryParams: []ParamSpec{
				{Name: "offset", Type: "integer", Description: "Non-negative result offset (default 0)"},
				{Name: "limit", Type: "integer", Description: "Page size (default 50, max 200)"},
				{Name: "sort", Type: "string", Description: "title (default), artist, album, added, year or duration"},
				{Name: "genre", Type: "string", Description: "Exact genre"},
				{Name: "artistId", Type: "string", Description: "Filter by artist id"},
				{Name: "albumId", Type: "string", Description: "Filter by album id"},
				{Name: "fromYear", Type: "integer", Description: "Inclusive minimum year"},
				{Name: "toYear", Type: "integer", Description: "Inclusive maximum year"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: Paginated[Song]{}, Description: "Paginated songs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid sort parameter"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/random",
			Summary:     "Random songs",
			Description: "Returns up to size random visible songs, optionally filtered by exact genre and inclusive year bounds. total is the number of returned songs.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleRandomSongs,
			QueryParams: []ParamSpec{
				{Name: "size", Type: "integer", Description: "Number of songs to return (default 20, max 100)"},
				{Name: "genre", Type: "string", Description: "Exact genre"},
				{Name: "fromYear", Type: "integer", Description: "Inclusive minimum year"},
				{Name: "toYear", Type: "integer", Description: "Inclusive maximum year"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsTotal[Song]{}, Description: "Random songs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}",
			Summary:     "Single song detail",
			Description: "Returns a local song, a downloaded virtual source id resolved to its library row, or a resolvable virtual source id (prefix:id) as a source Song when sources are enabled. Unresolvable or unknown ids return 404 not_found.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleSongDetail,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Local song id or virtual online ref", Required: true},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: Song{}, Description: "Song detail"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/songs/{id}/similar",
			Summary:     "Similar songs",
			Description: "Returns songs by the same artist or sharing a genre, excluding the requested song itself.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleSimilarSongs,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Song id", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "limit", Type: "integer", Description: "Maximum songs to return (default 10, max 100)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsOnly[Song]{}, Description: "Similar songs"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Song not found"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/genres",
			Summary:     "Genres with counts",
			Description: "Returns non-empty genres with visible song and distinct album counts, ordered case-insensitively by name.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleGenres,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsTotal[Genre]{}, Description: "Genres and counts"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
	}
}

// libLimitParam parses a positive integer limit parameter, falling back to def
// for missing/invalid/non-positive values and capping it at max.
func libLimitParam(r *http.Request, name string, def, max int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if max > 0 && n > max {
		return max
	}
	return n
}

// libYearParam parses a year query parameter; invalid or non-positive values
// become 0 (no bound).
func libYearParam(r *http.Request, name string) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func libInternalError(s *Server, w http.ResponseWriter, message string, err error) {
	if s != nil && s.log != nil && err != nil {
		s.log.Warn(message, "err", err)
	}
	writeError(w, http.StatusInternalServerError, CodeInternalError, message, nil)
}

func (s *Server) handleArtists(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sortBy := strings.TrimSpace(r.URL.Query().Get("sort"))
	switch sortBy {
	case "":
		sortBy = "sortName"
	case "sortName", "name", "recent", "frequent":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Invalid sort parameter", map[string]any{"allowed": []string{"sortName", "name", "recent", "frequent"}})
		return
	}
	offset, limit := pagination(r, libDefaultLimit, libMaxLimit)
	stats, total, err := s.store.ArtistPageV1(r.Context(), sortBy, limit, offset)
	if err != nil {
		libInternalError(s, w, "Failed to list artists", err)
		return
	}
	items, err := s.ArtistSummaryList(r.Context(), user.ID, stats)
	if err != nil {
		libInternalError(s, w, "Failed to list artists", err)
		return
	}
	initialCounts, err := s.store.ArtistInitialCounts(r.Context())
	if err != nil {
		libInternalError(s, w, "Failed to list artists", err)
		return
	}
	index := make([]ArtistIndex, 0, len(initialCounts))
	for _, c := range initialCounts {
		index = append(index, ArtistIndex{Initial: c.Initial, Count: c.Count})
	}
	writeJSON(w, http.StatusOK, ArtistList{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
		Index:  index,
	})
}

func (s *Server) handleArtistDetail(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	stat, err := s.store.ArtistDetailV1(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Artist not found", nil)
			return
		}
		libInternalError(s, w, "Failed to load artist", err)
		return
	}
	albumLimit := libLimitParam(r, "albumLimit", 50, 200)
	topSongLimit := libLimitParam(r, "topSongLimit", 10, 100)
	similarLimit := libLimitParam(r, "similarLimit", 10, 50)

	artistItems, err := s.ArtistSummaryList(r.Context(), user.ID, []store.ArtistStat{stat})
	if err != nil {
		libInternalError(s, w, "Failed to load artist", err)
		return
	}
	artist := artistItems[0]

	allAlbums, err := s.store.AlbumsByArtist(r.Context(), id)
	if err != nil {
		libInternalError(s, w, "Failed to list artist albums", err)
		return
	}
	if len(allAlbums) > albumLimit {
		allAlbums = allAlbums[:albumLimit]
	}
	albums, err := s.AlbumList(r.Context(), user.ID, allAlbums)
	if err != nil {
		libInternalError(s, w, "Failed to list artist albums", err)
		return
	}

	topTracks, err := s.store.TopSongs(r.Context(), id, topSongLimit)
	if err != nil {
		libInternalError(s, w, "Failed to list top songs", err)
		return
	}
	topSongs, err := s.SongList(r.Context(), user.ID, topTracks)
	if err != nil {
		libInternalError(s, w, "Failed to list top songs", err)
		return
	}

	similarRaw, err := s.store.SimilarArtists(r.Context(), id, similarLimit)
	if err != nil {
		libInternalError(s, w, "Failed to list similar artists", err)
		return
	}
	similarStats := make([]store.ArtistStat, 0, len(similarRaw))
	for _, a := range similarRaw {
		st, err := s.store.ArtistDetailV1(r.Context(), a.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			libInternalError(s, w, "Failed to list similar artists", err)
			return
		}
		similarStats = append(similarStats, st)
	}
	similarArtists, err := s.ArtistSummaryList(r.Context(), user.ID, similarStats)
	if err != nil {
		libInternalError(s, w, "Failed to list similar artists", err)
		return
	}

	writeJSON(w, http.StatusOK, ArtistDetail{
		Artist:         artist,
		Albums:         albums,
		TopSongs:       topSongs,
		SimilarArtists: similarArtists,
	})
}

func (s *Server) handleArtistTopSongs(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.store.ArtistDetailV1(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Artist not found", nil)
			return
		}
		libInternalError(s, w, "Failed to load artist", err)
		return
	}
	limit := libLimitParam(r, "limit", 10, 100)
	tracks, err := s.store.TopSongs(r.Context(), id, limit)
	if err != nil {
		libInternalError(s, w, "Failed to list top songs", err)
		return
	}
	songs, err := s.SongList(r.Context(), user.ID, tracks)
	if err != nil {
		libInternalError(s, w, "Failed to list top songs", err)
		return
	}
	writeJSON(w, http.StatusOK, ItemsTotal[Song]{Items: songs, Total: len(songs)})
}

func (s *Server) handleAlbums(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	sortBy := strings.TrimSpace(q.Get("sort"))
	switch sortBy {
	case "":
		sortBy = "newest"
	case "newest", "recent", "frequent", "random", "title", "year", "artist":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Invalid sort parameter", map[string]any{
				"allowed": []string{"newest", "recent", "frequent", "random", "title", "year", "artist"},
			})
		return
	}
	offset, limit := pagination(r, libDefaultLimit, libMaxLimit)
	filter := store.AlbumFilterV1{
		FromYear: libYearParam(r, "fromYear"),
		ToYear:   libYearParam(r, "toYear"),
		Genre:    strings.TrimSpace(q.Get("genre")),
		ArtistID: strings.TrimSpace(q.Get("artistId")),
		Sort:     sortBy,
		UserID:   user.ID,
	}
	albums, total, err := s.store.AlbumPageV1(r.Context(), filter, limit, offset)
	if err != nil {
		libInternalError(s, w, "Failed to list albums", err)
		return
	}
	items, err := s.AlbumList(r.Context(), user.ID, albums)
	if err != nil {
		libInternalError(s, w, "Failed to list albums", err)
		return
	}
	writeJSON(w, http.StatusOK, Paginated[Album]{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

func (s *Server) handleAlbumDetail(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	album, err := s.store.Album(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "Album not found", nil)
			return
		}
		libInternalError(s, w, "Failed to load album", err)
		return
	}
	if album.SongCount <= 0 {
		writeError(w, http.StatusNotFound, CodeNotFound, "Album not found", nil)
		return
	}
	tracks, err := s.store.AlbumTracksV1(r.Context(), id)
	if err != nil {
		libInternalError(s, w, "Failed to list album songs", err)
		return
	}
	if len(tracks) == 0 {
		writeError(w, http.StatusNotFound, CodeNotFound, "Album not found", nil)
		return
	}
	albumItems, err := s.AlbumList(r.Context(), user.ID, []store.Album{*album})
	if err != nil {
		libInternalError(s, w, "Failed to load album", err)
		return
	}
	songs, err := s.SongList(r.Context(), user.ID, tracks)
	if err != nil {
		libInternalError(s, w, "Failed to list album songs", err)
		return
	}
	writeJSON(w, http.StatusOK, AlbumDetail{Album: albumItems[0], Songs: songs})
}

func (s *Server) handleSongs(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	sortBy := strings.TrimSpace(q.Get("sort"))
	switch sortBy {
	case "":
		sortBy = "title"
	case "title", "artist", "album", "added", "year", "duration":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Invalid sort parameter", map[string]any{
				"allowed": []string{"title", "artist", "album", "added", "year", "duration"},
			})
		return
	}
	offset, limit := pagination(r, libDefaultLimit, libMaxLimit)
	filter := store.SongFilterV1{
		Genre:    strings.TrimSpace(q.Get("genre")),
		ArtistID: strings.TrimSpace(q.Get("artistId")),
		AlbumID:  strings.TrimSpace(q.Get("albumId")),
		FromYear: libYearParam(r, "fromYear"),
		ToYear:   libYearParam(r, "toYear"),
		Sort:     sortBy,
	}
	tracks, total, err := s.store.SongPageV1(r.Context(), filter, limit, offset)
	if err != nil {
		libInternalError(s, w, "Failed to list songs", err)
		return
	}
	items, err := s.SongList(r.Context(), user.ID, tracks)
	if err != nil {
		libInternalError(s, w, "Failed to list songs", err)
		return
	}
	writeJSON(w, http.StatusOK, Paginated[Song]{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

// libOnlineSong maps an online metadata lookup result to the v1 Song shape.
func (s *Server) libOnlineSong(meta online.Track, prefix, sourceID string) Song {
	title := strings.TrimSpace(online.CleanTitle(meta.Title))
	if title == "" {
		title = strings.TrimSpace(meta.Title)
	}
	source := strings.TrimSpace(meta.Source)
	if source == "" || source == online.HintSource {
		source = prefix
	}
	id := meta.Key()
	if id == "" || meta.Prefix == "" || meta.ID == "" {
		if prefix != "" && sourceID != "" {
			id = prefix + ":" + sourceID
		} else if id == "" {
			id = meta.ID
		}
	}
	coverPrefix, coverID := meta.Prefix, meta.ID
	if coverPrefix == "" {
		coverPrefix = prefix
	}
	if coverID == "" {
		coverID = sourceID
	}
	return Song{
		ID:            id,
		Title:         title,
		SortTitle:     title,
		Artist:        meta.Uploader,
		DisplayArtist: meta.Uploader,
		Album:         meta.Album,
		CoverArt:      s.onlineCoverArtRef(coverPrefix, coverID),
		Genres:        []GenreRef{},
		Duration:      float64(meta.Duration),
		Source:        source,
		Temporary:     true,
		Streamable:    true,
		Downloadable:  false,
	}
}

func (s *Server) handleSongDetail(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if t, found := s.resolveTrack(r.Context(), id); found {
		songs, err := s.SongList(r.Context(), user.ID, []store.Track{*t})
		if err != nil {
			libInternalError(s, w, "Failed to load song", err)
			return
		}
		if s.store != nil && len(songs) > 0 {
			outcome, requestedByMe, snapErr := s.store.LyricRequestSnapshot(r.Context(), t.ID, user.ID)
			if snapErr != nil {
				if s.log != nil {
					s.log.Warn("apiv1 song detail lyric request snapshot", "track", t.ID, "user", user.ID, "err", snapErr)
				}
			} else {
				info := buildLyricRequestInfo("", outcome, requestedByMe)
				songs[0].LyricRequest = &info
			}
		}
		writeJSON(w, http.StatusOK, songs[0])
		return
	}
	if s.online != nil && s.online.Enabled() {
		if prefix, sourceID, ok := s.online.ParseRef(id); ok && prefix != online.HintPrefix {
			if _, found := s.online.SourceName(prefix); found {
				if meta, err := s.online.Meta(r.Context(), prefix, sourceID); err == nil {
					writeJSON(w, http.StatusOK, s.libOnlineSong(meta, prefix, sourceID))
					return
				}
			}
		}
	}
	writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
}

func (s *Server) handleRandomSongs(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	size := libLimitParam(r, "size", 20, 100)
	genre := strings.TrimSpace(r.URL.Query().Get("genre"))
	fromYear := libYearParam(r, "fromYear")
	toYear := libYearParam(r, "toYear")
	tracks, err := s.store.RandomTracksV1(r.Context(), size, genre, fromYear, toYear)
	if err != nil {
		libInternalError(s, w, "Failed to list random songs", err)
		return
	}
	songs, err := s.SongList(r.Context(), user.ID, tracks)
	if err != nil {
		libInternalError(s, w, "Failed to list random songs", err)
		return
	}
	writeJSON(w, http.StatusOK, ItemsTotal[Song]{Items: songs, Total: len(songs)})
}

func (s *Server) handleSimilarSongs(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	track, found := s.resolveTrack(r.Context(), id)
	if !found {
		writeError(w, http.StatusNotFound, CodeNotFound, "Song not found", nil)
		return
	}
	limit := libLimitParam(r, "limit", 10, 100)
	tracks, err := s.store.SimilarTracks(r.Context(), track.ArtistID, limit+1)
	if err != nil {
		libInternalError(s, w, "Failed to list similar songs", err)
		return
	}
	filtered := make([]store.Track, 0, len(tracks))
	for _, t := range tracks {
		if t.ID == track.ID {
			continue
		}
		filtered = append(filtered, t)
		if len(filtered) == limit {
			break
		}
	}
	songs, err := s.SongList(r.Context(), user.ID, filtered)
	if err != nil {
		libInternalError(s, w, "Failed to list similar songs", err)
		return
	}
	writeJSON(w, http.StatusOK, ItemsOnly[Song]{Items: songs})
}

func (s *Server) handleGenres(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	stats, err := s.store.GenresV1(r.Context())
	if err != nil {
		libInternalError(s, w, "Failed to list genres", err)
		return
	}
	items := make([]Genre, 0, len(stats))
	for _, g := range stats {
		items = append(items, Genre{Name: g.Name, SongCount: g.SongCount, AlbumCount: g.AlbumCount})
	}
	writeJSON(w, http.StatusOK, ItemsTotal[Genre]{Items: items, Total: len(items)})
}

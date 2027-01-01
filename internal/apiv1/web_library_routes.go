package apiv1

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	webBrowseDefaultPerPage = 60
	webBrowseMaxPerPage     = 200

	webQueueDefaultLimit = 200
	webQueueMaxLimit     = 20000
	webQueueRandomCap    = 200
)

// BrowseArtist is the Web Library artist row shape.
type BrowseArtist struct {
	Bio             string `json:"bio,omitempty"`
	Aliases         string `json:"aliases,omitempty"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	Cover           string `json:"cover"`
	AlbumCount      int    `json:"albumCount"`
	SongCount       int    `json:"songCount"`
	PortraitPending bool   `json:"portraitPending"`
}

// BrowseAlbum is the Web Library album row shape.
type BrowseAlbum struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	ArtistID        string  `json:"artistId"`
	Artist          string  `json:"artist"`
	Year            int     `json:"year"`
	SongCount       int     `json:"songCount"`
	Duration        float64 `json:"duration"`
	Cover           string  `json:"cover"`
	MetadataPending bool    `json:"metadataPending"`
}

// BrowseSong is the Web Library song row shape.
type BrowseSong struct {
	AlbumArtist     string  `json:"albumArtist"`
	ID              string  `json:"id"`
	Title           string  `json:"title"`
	ArtistID        string  `json:"artistId"`
	Artist          string  `json:"artist"`
	AlbumID         string  `json:"albumId"`
	Album           string  `json:"album"`
	Track           int     `json:"track"`
	Disc            int     `json:"disc"`
	Year            int     `json:"year"`
	Duration        float64 `json:"duration"`
	Suffix          string  `json:"suffix"`
	BitRate         int     `json:"bitRate"`
	Size            int64   `json:"size"`
	FileMTime       int64   `json:"fileMTime"`
	Source          string  `json:"source"`
	OriginType      string  `json:"originType"`
	OriginID        string  `json:"originId"`
	OriginURL       string  `json:"originUrl"`
	Staged          bool    `json:"staged"`
	Locked          bool    `json:"locked"`
	Note            string  `json:"note"`
	Cover           string  `json:"cover"`
	CreatedAt       string  `json:"createdAt"`
	MetadataPending bool    `json:"metadataPending"`
	QualityStatus   string  `json:"qualityStatus,omitempty"`
	QualityVerdict  string  `json:"qualityVerdict,omitempty"`
}

// BrowseCounts is the full-library total shown next to the browse tabs.
type BrowseCounts struct {
	Artists int `json:"artists"`
	Albums  int `json:"albums"`
	Songs   int `json:"songs"`
}

// BrowseResponse is the unified Web Library browse payload. It mirrors the
// legacy /api/admin/library/browse JSON shape field-for-field.
type BrowseResponse struct {
	Artist  *BrowseArtist  `json:"artist,omitempty"`
	Album   *BrowseAlbum   `json:"album,omitempty"`
	Artists []BrowseArtist `json:"artists"`
	Albums  []BrowseAlbum  `json:"albums"`
	Songs   []BrowseSong   `json:"songs"`
	Total   int            `json:"total"`
	Page    int            `json:"page"`
	PerPage int            `json:"perPage"`
	Counts  BrowseCounts   `json:"counts"`
}

// webLibraryRoutes declares the Web SPA compatibility endpoints for the
// library browse view and player queue.
func webLibraryRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/library/browse",
			Summary:     "Web library browse view",
			Description: "Unified Web SPA browse endpoint mirroring /api/admin/library/browse: returns visible artist/album/song counts, optional artist or album detail, and one page of artists, albums or songs with the Web library filters and sorting. kind defaults to albums; albums and artists default to newest-added order; page defaults to 1 and perPage to 60 (max 200). Song filters accept source, format and quality (lossless, high, hires, duplicates). Unknown kinds return 422 validation_failed; missing artist or album detail ids return 404 not_found.",
			Tag:         TagLibrary,
			Auth:        AuthUser,
			Handler:     (*Server).handleWebLibraryBrowse,
			QueryParams: []ParamSpec{
				{Name: "kind", Type: "string", Description: "albums (default), artists or songs"},
				{Name: "page", Type: "integer", Description: "1-based page number (default 1)"},
				{Name: "perPage", Type: "integer", Description: "Page size (default 60, max 200)"},
				{Name: "q", Type: "string", Description: "Case-insensitive search query (title/album/artist, including aliases)"},
				{Name: "artist", Type: "string", Description: "Artist id filter, or artist detail lookup"},
				{Name: "album", Type: "string", Description: "Album id filter, or album detail lookup"},
				{Name: "sort", Type: "string", Description: "Sort key: added, name, release, popular, recent, or song columns title, artist, album, year, duration, format"},
				{Name: "order", Type: "string", Description: "asc (default) or desc for song column sorts"},
				{Name: "source", Type: "string", Description: "Songs source filter: local or a plugin source name"},
				{Name: "format", Type: "string", Description: "Songs file suffix filter (e.g. flac, mp3)"},
				{Name: "quality", Type: "string", Description: "Songs quality filter: lossless, high, hires or duplicates"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: BrowseResponse{}, Description: "Browse counts, optional detail, and one page of results"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Requested artist or album not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Unknown kind parameter"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/player/queue",
			Summary:     "Web player queue source",
			Description: "Mirrors /api/admin/player/queue for the Web SPA: returns local playable tracks (non-empty file path) as v1 songs in a paginated envelope. random=1 returns up to min(limit,200) random visible tracks; otherwise songs are filtered and sorted through the library song query using q, artist, album, sort, order, source, format and quality. limit defaults to 200 (max 20000) and offset defaults to 0; total for non-random queries is the underlying library query total.",
			Tag:         TagPlayback,
			Auth:        AuthUser,
			Handler:     (*Server).handleWebPlayerQueue,
			QueryParams: []ParamSpec{
				{Name: "random", Type: "string", Description: "Set to 1 to return random tracks instead of a sorted/filtered page"},
				{Name: "limit", Type: "integer", Description: "Page size (default 200, max 20000; random is capped at 200)"},
				{Name: "offset", Type: "integer", Description: "Non-negative result offset (default 0)"},
				{Name: "q", Type: "string", Description: "Case-insensitive song title/alias/id search query"},
				{Name: "artist", Type: "string", Description: "Artist id filter"},
				{Name: "album", Type: "string", Description: "Album id filter"},
				{Name: "sort", Type: "string", Description: "Sort key: added, title, artist, album, year, duration, format, popular or recent"},
				{Name: "order", Type: "string", Description: "asc (default) or desc"},
				{Name: "source", Type: "string", Description: "Source filter: local or a plugin source name"},
				{Name: "format", Type: "string", Description: "File suffix filter (e.g. flac, mp3)"},
				{Name: "quality", Type: "string", Description: "Quality filter: lossless, high, hires or duplicates"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: Paginated[Song]{}, Description: "Playable tracks for the player queue"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
	}
}

func (s *Server) handleWebLibraryBrowse(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	q := r.URL.Query()
	kind := strings.TrimSpace(q.Get("kind"))
	switch kind {
	case "", "albums":
		kind = "albums"
	case "artists", "songs":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Unknown kind parameter", map[string]any{"allowed": []string{"albums", "artists", "songs"}})
		return
	}

	page := libLimitParam(r, "page", 1, 0)
	perPage := libLimitParam(r, "perPage", webBrowseDefaultPerPage, webBrowseMaxPerPage)
	offset := (page - 1) * perPage
	query := strings.TrimSpace(q.Get("q"))
	artistID := strings.TrimSpace(q.Get("artist"))
	albumID := strings.TrimSpace(q.Get("album"))
	sortBy := strings.TrimSpace(q.Get("sort"))
	sortOrder := strings.TrimSpace(q.Get("order"))
	if sortOrder != "desc" {
		sortOrder = "asc"
	}
	switch sortBy {
	case "", "added", "name", "release", "popular", "recent":
	case "title", "artist", "album", "year", "duration", "format":
		// Column sorts only apply to the songs table.
		if kind != "songs" {
			sortBy = ""
		}
	default:
		sortBy = ""
	}
	// Albums and artists default to newest-first: the library is a download
	// catalog, so what just arrived should lead the page.
	if sortBy == "" && (kind == "albums" || kind == "artists") {
		sortBy = "added"
	}

	artistCount, err := s.store.ArtistCount(ctx)
	if err != nil {
		libInternalError(s, w, "Failed to count artists", err)
		return
	}
	albumCount, err := s.store.AlbumCount(ctx)
	if err != nil {
		libInternalError(s, w, "Failed to count albums", err)
		return
	}
	songCount, err := s.store.TrackCount(ctx)
	if err != nil {
		libInternalError(s, w, "Failed to count songs", err)
		return
	}

	out := BrowseResponse{
		Artists: []BrowseArtist{},
		Albums:  []BrowseAlbum{},
		Songs:   []BrowseSong{},
		Page:    page,
		PerPage: perPage,
		Counts: BrowseCounts{
			Artists: artistCount,
			Albums:  albumCount,
			Songs:   songCount,
		},
	}

	if albumID != "" {
		a, err := s.store.Album(ctx, albumID)
		if err != nil || a.SongCount <= 0 {
			if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
				libInternalError(s, w, "Failed to load album", err)
				return
			}
			writeError(w, http.StatusNotFound, CodeNotFound, "Album not found", nil)
			return
		}
		out.Album = &BrowseAlbum{
			ID: a.ID, Name: a.Name, ArtistID: a.ArtistID, Artist: a.ArtistName,
			Year: a.Year, SongCount: a.SongCount, Duration: a.Duration, Cover: s.coverArtRef(a.CoverArtID),
			MetadataPending: a.Pending,
		}
	} else if artistID != "" {
		a, err := s.store.ArtistStats(ctx, artistID)
		if err != nil || (a.SongCount == 0 && a.AlbumCount == 0) {
			if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
				libInternalError(s, w, "Failed to load artist", err)
				return
			}
			writeError(w, http.StatusNotFound, CodeNotFound, "Artist not found", nil)
			return
		}
		out.Artist = &BrowseArtist{
			ID: a.ID, Name: a.Name, Cover: s.coverArtRef(a.CoverArtID),
			AlbumCount: a.AlbumCount, SongCount: a.SongCount,
			Bio: a.Bio, Aliases: a.Aliases, PortraitPending: a.CoverArtID == "",
		}
	}

	switch kind {
	case "artists":
		list, total, err := s.store.ArtistPage(ctx, query, sortBy, perPage, offset)
		if err != nil {
			libInternalError(s, w, "Failed to list artists", err)
			return
		}
		out.Total = total
		for _, a := range list {
			out.Artists = append(out.Artists, BrowseArtist{
				ID: a.ID, Name: a.Name, Cover: s.coverArtRef(a.CoverArtID),
				AlbumCount: a.AlbumCount, SongCount: a.SongCount,
				Bio: a.Bio, Aliases: a.Aliases, PortraitPending: a.CoverArtID == "",
			})
		}
	case "albums":
		list, total, err := s.store.AlbumPage(ctx, query, artistID, sortBy, perPage, offset)
		if err != nil {
			libInternalError(s, w, "Failed to list albums", err)
			return
		}
		out.Total = total
		for _, a := range list {
			out.Albums = append(out.Albums, BrowseAlbum{
				ID: a.ID, Name: a.Name, ArtistID: a.ArtistID, Artist: a.ArtistName,
				Year: a.Year, SongCount: a.SongCount, Duration: a.Duration, Cover: s.coverArtRef(a.CoverArtID),
				MetadataPending: a.Pending,
			})
		}
	case "songs":
		filter := store.SongFilter{
			UserID:  user.ID,
			Source:  q.Get("source"),
			Format:  q.Get("format"),
			Quality: q.Get("quality"),
		}
		list, total, err := s.store.SongPage(ctx, query, artistID, albumID, sortBy, sortOrder, perPage, offset, filter)
		if err != nil {
			libInternalError(s, w, "Failed to list songs", err)
			return
		}
		out.Total = total
		ids := make([]string, 0, len(list))
		for _, t := range list {
			ids = append(ids, t.ID)
		}
		quality, _ := s.store.AudioQualitySummaries(ctx, ids)
		for _, t := range list {
			song := s.webBrowseSong(t)
			if q, ok := quality[t.ID]; ok {
				song.QualityStatus = q.Status
				song.QualityVerdict = q.Verdict
			}
			out.Songs = append(out.Songs, song)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) webBrowseSong(t store.Track) BrowseSong {
	source := t.OriginType
	if source == "" {
		source = "local"
	}
	cover := ""
	if t.HasCover {
		cover = s.coverArtRef(t.AlbumID)
	}
	originURL := ""
	if t.OriginType != "" && t.OriginID != "" && s.online != nil {
		originURL = s.online.PageURL(t.OriginType, t.OriginID)
	}
	return BrowseSong{
		AlbumArtist:     t.AlbumArtistName,
		ID:              t.ID,
		Title:           t.Title,
		ArtistID:        t.ArtistID,
		Artist:          t.ArtistName,
		AlbumID:         t.AlbumID,
		Album:           t.AlbumName,
		Track:           t.TrackNo,
		Disc:            t.DiscNo,
		Year:            t.Year,
		Duration:        t.Duration,
		Suffix:          t.Suffix,
		BitRate:         t.BitRate,
		Size:            t.Size,
		FileMTime:       t.FileMTime,
		Source:          source,
		OriginType:      t.OriginType,
		OriginID:        t.OriginID,
		OriginURL:       originURL,
		Staged:          strings.HasPrefix(t.FilePath, libraryfs.IncomingDir+"/"),
		Locked:          t.Locked,
		Note:            t.Note,
		Cover:           cover,
		CreatedAt:       t.CreatedAt,
		MetadataPending: !t.Locked,
	}
}

func (s *Server) handleWebPlayerQueue(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	q := r.URL.Query()
	offset, limit := pagination(r, webQueueDefaultLimit, webQueueMaxLimit)

	if q.Get("random") == "1" {
		size := limit
		if size > webQueueRandomCap {
			size = webQueueRandomCap
		}
		list, err := s.store.RandomTracks(ctx, size)
		if err != nil {
			libInternalError(s, w, "Failed to read player queue", err)
			return
		}
		tracks := webQueueLocalTracks(list)
		songs, err := s.SongList(ctx, user.ID, tracks)
		if err != nil {
			libInternalError(s, w, "Failed to read player queue", err)
			return
		}
		writeJSON(w, http.StatusOK, Paginated[Song]{
			Items:  songs,
			Total:  len(songs),
			Offset: offset,
			Limit:  limit,
		})
		return
	}

	filter := store.SongFilter{
		UserID:  user.ID,
		Source:  q.Get("source"),
		Format:  q.Get("format"),
		Quality: q.Get("quality"),
	}
	list, total, err := s.store.SongPage(ctx, strings.TrimSpace(q.Get("q")),
		q.Get("artist"), q.Get("album"), q.Get("sort"), q.Get("order"),
		limit, offset, filter)
	if err != nil {
		libInternalError(s, w, "Failed to read player queue", err)
		return
	}
	songs, err := s.SongList(ctx, user.ID, webQueueLocalTracks(list))
	if err != nil {
		libInternalError(s, w, "Failed to read player queue", err)
		return
	}
	writeJSON(w, http.StatusOK, Paginated[Song]{
		Items:  songs,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

func webQueueLocalTracks(in []store.Track) []store.Track {
	out := make([]store.Track, 0, len(in))
	for _, t := range in {
		if t.FilePath != "" {
			out = append(out, t)
		}
	}
	return out
}

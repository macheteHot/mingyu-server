package apiv1

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	searchDefaultLimit   = 20
	searchMaxLimit       = 100
	searchLocalRowCap    = 200
	shareResolveDefault  = 50
	shareResolveMaxLimit = 100
)

// searchRoutes declares the search, online-source and share endpoints.
func searchRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:  http.MethodGet,
			Pattern: "/api/v1/search",
			Summary: "Search library and sources",
			Description: "Searches the local library and/or sources. source=auto searches the local " +
				"library first and falls back to the preferred/first enabled source on a miss; " +
				"source=local searches only the library; explicit plugin source/all skip local search. " +
				"Query text is literal (there is no prefix syntax). " +
				"types filters song/album/artist rows (hint rows follow the song selection). " +
				"Default limit is 20, capped at 100.",
			Tag:     TagSearch,
			Auth:    AuthUser,
			Handler: (*Server).handleSearchGET,
			QueryParams: []ParamSpec{
				{Name: "query", Type: "string", Description: "Search query (empty query lists local songs)"},
				{Name: "q", Type: "string", Description: "Alias for query"},
				{Name: "source", Type: "string", Description: "auto (default), local, all, or a configured plugin source name/prefix/alias"},
				{Name: "types", Type: "string", Description: "Comma-separated or repeated: songs, albums, artists"},
				{Name: "offset", Type: "integer", Description: "Result offset (default 0)"},
				{Name: "limit", Type: "integer", Description: "Page size (default 20, max 100)"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: SearchResponse{}, Description: "Search result page"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed request"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid source or types"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Search failed"},
			},
		},
		{
			Method:  http.MethodPost,
			Pattern: "/api/v1/search",
			Summary: "Search library and sources (JSON body)",
			Description: "JSON-body variant of GET /api/v1/search. source defaults to auto, offset to 0, " +
				"limit to 20 (max 100); types defaults to all result kinds.",
			Tag:         TagSearch,
			Auth:        AuthUser,
			Handler:     (*Server).handleSearchPOST,
			RequestType: SearchRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: SearchResponse{}, Description: "Search result page"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid source or types"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Search failed"},
			},
		},
		{
			Method:  http.MethodGet,
			Pattern: "/api/v1/search/sources",
			Summary: "Source capabilities and status",
			Description: "Returns only enabled sources with per-source availability/cooldown status, " +
				"plus the caller's preferred source, online and AI capability flags, the online search duration cap " +
				"and share resolution support. Disabled sources and the hidden web source are omitted when sources are disabled.",
			Tag:     TagSearch,
			Auth:    AuthUser,
			Handler: (*Server).handleSearchSources,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: SearchSourcesResponse{}, Description: "Search source capabilities"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
			},
		},
		{
			Method:  http.MethodPost,
			Pattern: "/api/v1/share/resolve",
			Summary: "Resolve a shared link or text to playable songs",
			Description: "Extracts a link from url or text, follows safe redirects and resolves it through the " +
				"sources. limit defaults to 50 and is capped at 100. Returns playable songs only; " +
				"blocked/private or unresolvable links return 422 validation_failed.",
			Tag:         TagSearch,
			Auth:        AuthUser,
			Handler:     (*Server).handleShareResolve,
			RequestType: ShareResolveRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ShareResolveResponse{}, Description: "Resolved share payload"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON or missing url/text"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Blocked, unsupported or unplayable share"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Online resolution disabled or timed out"},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Search handlers
// ---------------------------------------------------------------------------

func (s *Server) handleSearchGET(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("query"))
	if query == "" {
		query = strings.TrimSpace(q.Get("q"))
	}
	offset, limit := pagination(r, searchDefaultLimit, searchMaxLimit)
	req := SearchRequest{
		Query:  query,
		Source: q.Get("source"),
		Types:  searchTypesFromQuery(q["types"]),
		Offset: offset,
		Limit:  limit,
	}
	s.serveSearch(w, r, user, req)
}

func (s *Server) handleSearchPOST(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req SearchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	req.Query = strings.TrimSpace(req.Query)
	if req.Offset < 0 {
		req.Offset = 0
	}
	if req.Limit <= 0 {
		req.Limit = searchDefaultLimit
	} else if req.Limit > searchMaxLimit {
		req.Limit = searchMaxLimit
	}
	s.serveSearch(w, r, user, req)
}

func (s *Server) serveSearch(w http.ResponseWriter, r *http.Request, user *store.User, req SearchRequest) {
	ctx := r.Context()

	source, ok := normalizeSearchSource(req.Source)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Unknown search source: "+strings.TrimSpace(req.Source), nil)
		return
	}
	types, badType := parseSearchTypes(req.Types)
	if badType != "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"Unknown search type: "+badType, nil)
		return
	}

	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	limit := req.Limit
	if limit <= 0 {
		limit = searchDefaultLimit
	} else if limit > searchMaxLimit {
		limit = searchMaxLimit
	}

	query := strings.TrimSpace(req.Query)
	explicitOnline := source != "auto" && source != "local"

	var (
		artists []store.Artist
		albums  []store.Album
		tracks  []store.Track
		err     error
	)
	if !explicitOnline {
		if source == "local" {
			artists, albums, tracks, err = s.store.SearchLiteralPage(ctx, query,
				searchLocalRowCap, searchLocalRowCap, searchLocalRowCap, 0)
		} else {
			artists, albums, tracks, err = s.store.SearchPage(ctx, query,
				searchLocalRowCap, searchLocalRowCap, searchLocalRowCap, 0)
		}
		if err != nil {
			s.logError("apiv1 search local", err)
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Search failed", nil)
			return
		}
	}

	localByID := make(map[string]store.Track, len(tracks))
	ordered := make([]online.Track, 0, len(tracks))
	for _, t := range tracks {
		localByID[t.ID] = t
		ordered = append(ordered, online.Track{
			Source:   "local",
			ID:       t.ID,
			Title:    t.Title,
			Uploader: t.ArtistName,
			Duration: int(t.Duration + 0.5),
		})
	}

	if types["song"] && query != "" && s.online != nil && s.online.Enabled() {
		if explicitOnline {
			ordered, err = s.online.SearchExplicitAs(ctx, user.ID, source, query)
			if err != nil {
				s.logError("apiv1 explicit search", err)
				writeError(w, http.StatusInternalServerError, CodeInternalError, "Search failed", nil)
				return
			}
		} else if source == "auto" {
			results, searchErr := s.online.SearchAs(ctx, user.ID, query, ordered)
			if searchErr != nil {
				s.logError("apiv1 online search", searchErr)
			} else {
				ordered = results
			}
		}
	}

	songItems := make([]SearchResultItem, 0, len(ordered))
	if types["song"] {
		songItems, err = s.mapSearchTracks(ctx, user.ID, ordered, localByID)
		if err != nil {
			s.logError("apiv1 map search tracks", err)
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Search failed", nil)
			return
		}
	}

	all := make([]SearchResultItem, 0, len(songItems)+len(albums)+len(artists))
	all = append(all, songItems...)
	if types["album"] && len(albums) > 0 {
		albumDTOs, err := s.AlbumList(ctx, user.ID, albums)
		if err != nil {
			s.logError("apiv1 search albums", err)
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Search failed", nil)
			return
		}
		for _, a := range albumDTOs {
			all = append(all, SearchResultItem{Kind: "album", Item: a})
		}
	}
	if types["artist"] && len(artists) > 0 {
		artistDTOs, err := s.searchArtistSummaries(ctx, user.ID, artists)
		if err != nil {
			s.logError("apiv1 search artists", err)
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Search failed", nil)
			return
		}
		for _, a := range artistDTOs {
			all = append(all, SearchResultItem{Kind: "artist", Item: a})
		}
	}

	total := len(all)
	items := make([]SearchResultItem, 0)
	if offset < total {
		end := offset + limit
		if end > total {
			end = total
		}
		items = append(items, all[offset:end]...)
	}
	writeJSON(w, http.StatusOK, SearchResponse{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

// normalizeSearchSource maps the documented source values (plus common
// aliases) to the online service's routing names. Unknown values are rejected.
func normalizeSearchSource(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return "auto", true
	case "local", "library":
		return "local", true
	case "all":
		return "all", true
	default:
		if def, ok := sourcecfg.ByNameOrAlias(raw); ok {
			return def.Name, true
		}
		return "", false
	}
}

func searchTypesFromQuery(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// parseSearchTypes returns the set of result kinds (song/album/artist) to
// include. Empty input selects all kinds; singular and plural forms are both
// accepted. An unknown token is returned as badType.
func parseSearchTypes(raw []string) (selected map[string]bool, badType string) {
	selected = map[string]bool{}
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			tok := strings.ToLower(strings.TrimSpace(part))
			if tok == "" {
				continue
			}
			switch tok {
			case "song", "songs":
				selected["song"] = true
			case "album", "albums":
				selected["album"] = true
			case "artist", "artists":
				selected["artist"] = true
			default:
				return nil, tok
			}
		}
	}
	if len(selected) == 0 {
		selected["song"] = true
		selected["album"] = true
		selected["artist"] = true
	}
	return selected, ""
}

func (s *Server) searchArtistSummaries(ctx context.Context, userID string, artists []store.Artist) ([]ArtistSummary, error) {
	ids := make([]string, 0, len(artists))
	for _, a := range artists {
		ids = append(ids, a.ID)
	}
	ann := map[string]store.Annotation{}
	if userID != "" {
		var err error
		ann, err = s.store.Annotations(ctx, userID, "artist", ids)
		if err != nil {
			return nil, err
		}
	}
	out := make([]ArtistSummary, 0, len(artists))
	for _, a := range artists {
		artist := a
		albumCount, songCount := 0, 0
		if stat, err := s.store.ArtistStats(ctx, a.ID); err == nil {
			artist = stat.Artist
			albumCount, songCount = stat.AlbumCount, stat.SongCount
		}
		out = append(out, s.ArtistSummaryDTO(artist, albumCount, songCount, ann[a.ID].StarredAt))
	}
	return out, nil
}

// mapSearchTracks maps the online pipeline's ordered tracks to v1 search items,
// resolving local rows (and hydrating their annotations in one query) and
// turning hint rows into explicit non-playable hint items.
func (s *Server) mapSearchTracks(ctx context.Context, userID string, ordered []online.Track, localByID map[string]store.Track) ([]SearchResultItem, error) {
	type slot struct {
		kind     string // hint, local, online
		hint     HintItem
		plugin   store.PluginTrack
		localIdx int
	}
	slots := make([]slot, 0, len(ordered))
	localTracks := make([]store.Track, 0, len(ordered))
	pluginTracks := make([]store.PluginTrack, 0, len(ordered))
	for _, t := range ordered {
		if isHintTrack(t) {
			slots = append(slots, slot{kind: "hint", hint: hintItem(t)})
			continue
		}
		if t.Source == "local" {
			var lt store.Track
			found := false
			if v, ok := localByID[t.ID]; ok {
				lt, found = v, true
			} else if v, err := s.store.VisibleTrack(ctx, t.ID); err == nil {
				lt, found = *v, true
			}
			if !found {
				continue
			}
			slots = append(slots, slot{kind: "local", localIdx: len(localTracks)})
			localTracks = append(localTracks, lt)
			continue
		}
		if t.Key() == "" || t.ID == "" || t.Prefix == "" {
			continue
		}
		pt, err := s.ensureOnlineTrack(ctx, t)
		if err != nil {
			if s.log != nil {
				s.log.Warn("apiv1 ensure plugin track", "source", t.Source, "prefix", t.Prefix, "id", t.ID, "err", err)
			}
			continue
		}
		if local, found := s.pluginLocalTrack(ctx, pt); found {
			slots = append(slots, slot{kind: "local", localIdx: len(localTracks)})
			localTracks = append(localTracks, *local)
			continue
		}
		if s.hiddenLocalTrack(ctx, pt.ID) {
			continue
		}
		slots = append(slots, slot{kind: "online", plugin: pt})
		pluginTracks = append(pluginTracks, pt)
	}

	localSongs, err := s.SongList(ctx, userID, localTracks)
	if err != nil {
		return nil, err
	}
	pluginSongs, err := s.pluginSongsForUser(ctx, userID, pluginTracks)
	if err != nil {
		return nil, err
	}
	items := make([]SearchResultItem, 0, len(slots))
	for _, sl := range slots {
		switch sl.kind {
		case "hint":
			items = append(items, SearchResultItem{Kind: "hint", Item: sl.hint})
		case "local":
			items = append(items, SearchResultItem{Kind: "song", Item: localSongs[sl.localIdx]})
		case "online":
			if song, ok := pluginSongs[sl.plugin.ID]; ok {
				items = append(items, SearchResultItem{Kind: "song", Item: song})
			}
		}
	}
	return items, nil
}

func isHintTrack(t online.Track) bool {
	return t.Source == online.HintSource || t.Prefix == online.HintPrefix
}

// hintItem maps an online hint track to the explicit v1 hint row.
func hintItem(t online.Track) HintItem {
	title := t.Title
	if title == "" {
		title = t.Hint
	}
	message := t.Hint
	if message == "" {
		message = t.Title
	}
	return HintItem{NoticeCode: t.NoticeCode, Title: title, Message: message}
}

// onlineSongDTO maps a virtual source result to the unified plugin temporary
// song shape using its stable plugin_track id.
func (s *Server) onlineSongDTO(ctx context.Context, userID string, t online.Track) (Song, error) {
	pt, err := s.ensureOnlineTrack(ctx, t)
	if err != nil {
		return Song{}, err
	}
	if local, found := s.pluginLocalTrack(ctx, pt); found {
		songs, err := s.SongList(ctx, userID, []store.Track{*local})
		if err != nil {
			return Song{}, err
		}
		if len(songs) > 0 {
			return songs[0], nil
		}
	}
	if s.hiddenLocalTrack(ctx, pt.ID) {
		return Song{}, store.ErrNotFound
	}
	return s.pluginSongForUser(ctx, userID, pt)
}

func onlineTrackSourceName(t online.Track) string {
	if t.Source != "" && t.Source != online.HintSource && t.Source != "local" {
		return t.Source
	}
	return t.Prefix
}

// ---------------------------------------------------------------------------
// Search sources
// ---------------------------------------------------------------------------

func (s *Server) handleSearchSources(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cfg := sourcecfg.Load(ctx, s.store)
	onlineEnabled := s.online != nil && s.online.Enabled()
	preferred := "auto"
	if onlineEnabled {
		if p := cfg.Preferred(ctx, s.store, user.ID); p != "" {
			preferred = p
		}
	}
	resp := SearchSourcesResponse{
		PreferredSource: preferred,
		Sources:         make([]SearchSource, 0, len(sourcecfg.All())),
		OnlineEnabled:   onlineEnabled,
		AIEnabled:       s.online != nil && s.online.AIEnabled(ctx),
		ShareResolve:    true,
	}
	if onlineEnabled {
		for _, def := range sourcecfg.All() {
			if !cfg.Enabled[def.Name] {
				continue
			}
			item := SearchSource{
				Name:     def.Name,
				Label:    def.Label,
				Enabled:  true,
				LinkOnly: def.LinkOnly,
				Status:   "已停用",
			}
			if s.online != nil {
				if until := s.online.CooldownUntil(def.Name); !until.IsZero() {
					v := until.UTC().Format(time.RFC3339)
					item.RateLimitedUntil = &v
				}
				item.Status = s.online.SourceStatus(def, true)
			}
			resp.Sources = append(resp.Sources, item)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Share resolution
// ---------------------------------------------------------------------------

func (s *Server) handleShareResolve(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req ShareResolveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	rawURL := strings.TrimSpace(req.URL)
	text := strings.TrimSpace(req.Text)
	if rawURL == "" && text == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "url or text is required", nil)
		return
	}
	limit := req.Limit
	if limit <= 0 {
		limit = shareResolveDefault
	} else if limit > shareResolveMaxLimit {
		limit = shareResolveMaxLimit
	}
	if s.online == nil || !s.online.Enabled() {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Source resolution is disabled", nil)
		return
	}
	result, err := s.online.ResolveShare(r.Context(), online.ShareRequest{URL: rawURL, Text: text, Limit: limit})
	if err != nil {
		switch {
		case errors.Is(err, online.ErrShareMissingURL):
			writeError(w, http.StatusBadRequest, CodeBadRequest, "No resolvable link found", nil)
		case errors.Is(err, online.ErrShareBlocked):
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "This link is not allowed", nil)
		case errors.Is(err, online.ErrShareUnsupported):
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "This link cannot be resolved", nil)
		case errors.Is(err, online.ErrShareTimeout), errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Share resolution timed out", nil)
		default:
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "This link cannot be resolved", nil)
		}
		return
	}
	songs, err := s.shareSongs(r.Context(), user.ID, result.Songs)
	if err != nil {
		s.logError("apiv1 share songs", err)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not resolve shared songs", nil)
		return
	}
	if len(songs) == 0 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "No playable songs found", nil)
		return
	}
	var coverArt *string
	if result.CoverArt != "" {
		v := s.coverArtRef(result.CoverArt)
		coverArt = &v
	}
	writeJSON(w, http.StatusOK, ShareResolveResponse{
		Kind:     result.Kind,
		Source:   result.Source,
		Title:    result.Title,
		Subtitle: result.Subtitle,
		CoverArt: coverArt,
		URL:      result.URL,
		Message:  result.Message,
		Songs:    songs,
		Albums:   []Album{},
		Artists:  []ArtistSummary{},
	})
}

// shareSongs maps resolved share tracks to playable v1 Songs, dropping hint
// rows and local rows without a playable file.
func (s *Server) shareSongs(ctx context.Context, userID string, tracks []online.Track) ([]Song, error) {
	type localSlot struct {
		outIdx   int
		trackIdx int
	}
	out := make([]Song, 0, len(tracks))
	localTracks := make([]store.Track, 0, len(tracks))
	slots := make([]localSlot, 0, len(tracks))
	for _, t := range tracks {
		if isHintTrack(t) {
			continue
		}
		if t.Source == "local" {
			lt, ok := s.resolveTrack(ctx, t.ID)
			if !ok || lt == nil || lt.FilePath == "" {
				continue
			}
			idx := len(out)
			out = append(out, Song{})
			slots = append(slots, localSlot{outIdx: idx, trackIdx: len(localTracks)})
			localTracks = append(localTracks, *lt)
			continue
		}
		if t.Key() == "" {
			continue
		}
		song, err := s.onlineSongDTO(ctx, userID, t)
		if err != nil {
			return nil, err
		}
		out = append(out, song)
	}
	localSongs, err := s.SongList(ctx, userID, localTracks)
	if err != nil {
		return nil, err
	}
	for _, sl := range slots {
		out[sl.outIdx] = localSongs[sl.trackIdx]
	}
	return out, nil
}

func (s *Server) logError(msg string, err error) {
	if s.log != nil {
		s.log.Warn(msg, "err", err)
	} else {
		slog.Default().Warn(msg, "err", err)
	}
}

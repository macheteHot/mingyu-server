package apiv1

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/covergrid"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// tagRadio groups the read-only radio station endpoints in generated docs.
const tagRadio = "Radio"

// RadioStation describes one station available to the caller.
type RadioStation struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle"`
	Cover       string   `json:"cover"`
	Refreshable bool     `json:"refreshable"`
	Actions     []string `json:"actions"`
}

// RadioStationsResponse is the list of radio stations visible to the caller.
type RadioStationsResponse struct {
	Items []RadioStation `json:"items"`
	Total int            `json:"total"`
}

// RadioTracksResponse is one stateless page of tracks from a radio station.
type RadioTracksResponse struct {
	StationID string          `json:"stationId"`
	Kind      string          `json:"kind"`
	Seed      int64           `json:"seed"`
	Cursor    string          `json:"cursor,omitempty"`
	HasMore   bool            `json:"hasMore"`
	Total     int             `json:"total"`
	Items     []Song          `json:"items"`
	Changed   string          `json:"changed,omitempty"`
	Note      string          `json:"note,omitempty"`
	Pending   map[string]bool `json:"pending,omitempty"`
}

// radioRoutes declares the read-only radio station endpoints.
func radioRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/radio/stations",
			Summary:     "List radio stations",
			Description: "Lists the caller's radio stations in order: the private \"fm\" station (AI recommendations from the existing FM batches), the \"random\" library shuffle station, up to 12 \"genre:<name>\" stations ordered by visible song count descending then name, and \"artist:<artistId>\" stations for the caller's frequent artists. Each station includes its kind, cover id, refreshable flag and supported actions; FM star/discover/refresh actions remain on /api/v1/fm. Responses are private and not cached.",
			Tag:         tagRadio,
			Auth:        AuthUser,
			Handler:     (*Server).handleRadioStations,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: RadioStationsResponse{}, Description: "Radio stations visible to the caller"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Store unavailable or failed to list radio stations"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/radio/stations/{id}/tracks",
			Summary:     "Get radio station tracks",
			Description: "Returns one stateless page of standard Song items for station id \"fm\", \"random\", \"genre:<name>\" or \"artist:<artistId>\". The fm station builds its queue from stored FM batches newest batch first, deduping by song id and preferring local library metadata for existing tracks; preview entries are marked streamable and downloadable=false, and starred previews still downloading appear in pending. Shuffled stations use a deterministic order derived from the signed 64-bit seed (random/genre/artist; fm uses 0). Pagination is stateless: when hasMore is true the cursor is an opaque base64url JSON token carrying the station id, seed and next offset; supplying cursor overrides seed and preserves the shuffled order. Responses are private and not cached. Unknown stations, empty genre stations and artists without playable tracks return 404; invalid cursor/seed values return 422; fm returns 503 when the online FM service is unavailable. FM star/discover/refresh actions remain on /api/v1/fm.",
			Tag:         tagRadio,
			Auth:        AuthUser,
			Handler:     (*Server).handleRadioStationTracks,
			PathParams: []ParamSpec{
				{Name: "id", Type: "string", Description: "Station id: fm, random, genre:<name> or artist:<artistId>", Required: true},
			},
			QueryParams: []ParamSpec{
				{Name: "limit", Type: "integer", Description: "Page size (default 30, max 100)"},
				{Name: "seed", Type: "integer", Description: "Optional signed 64-bit seed for deterministic shuffled order"},
				{Name: "cursor", Type: "string", Description: "Opaque cursor from the previous response; overrides seed"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: RadioTracksResponse{}, Description: "One page of radio station tracks"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Station not found"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid cursor or seed parameter"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Store unavailable or failed to load radio station tracks"},
				{Status: http.StatusServiceUnavailable, Type: ErrorResponse{}, Description: "Online FM service unavailable"},
			},
		},
	}
}

func (s *Server) handleRadioStations(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx, uid := r.Context(), user.ID
	w.Header().Set("Cache-Control", "private, no-store")
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}

	genres, err := s.store.GenresV1(ctx)
	if err != nil {
		libInternalError(s, w, "Failed to list radio stations", err)
		return
	}
	sort.Slice(genres, func(i, j int) bool {
		if genres[i].SongCount != genres[j].SongCount {
			return genres[i].SongCount > genres[j].SongCount
		}
		li, lj := strings.ToLower(genres[i].Name), strings.ToLower(genres[j].Name)
		if li != lj {
			return li < lj
		}
		return genres[i].Name < genres[j].Name
	})
	if len(genres) > 12 {
		genres = genres[:12]
	}

	artists, err := s.store.FrequentArtists(ctx, uid)
	if err != nil {
		libInternalError(s, w, "Failed to list radio stations", err)
		return
	}

	items := s.buildRadioStations(genres, artists)
	writeJSON(w, http.StatusOK, RadioStationsResponse{
		Items: items,
		Total: len(items),
	})
}

// buildRadioStations assembles the visible station list from already ordered
// genres and the caller's frequent artists.
func (s *Server) buildRadioStations(genres []store.GenreStat, artists []store.Artist) []RadioStation {
	items := make([]RadioStation, 0, 2+len(genres)+len(artists))
	items = append(items,
		RadioStation{
			ID:          "fm",
			Kind:        "fm",
			Title:       "私人 FM",
			Subtitle:    "AI 推荐",
			Cover:       covergrid.FMID,
			Refreshable: true,
			Actions:     []string{"refresh", "discover", "star"},
		},
		RadioStation{
			ID:          "random",
			Kind:        "random",
			Title:       "随机漫游",
			Subtitle:    "曲库随机播放",
			Cover:       "",
			Refreshable: true,
			Actions:     []string{},
		},
	)
	for _, g := range genres {
		items = append(items, RadioStation{
			ID:          "genre:" + g.Name,
			Kind:        "genre",
			Title:       g.Name,
			Subtitle:    "曲风电台",
			Cover:       "",
			Refreshable: true,
			Actions:     []string{},
		})
	}
	for _, a := range artists {
		items = append(items, RadioStation{
			ID:          "artist:" + a.ID,
			Kind:        "artist",
			Title:       a.Name,
			Subtitle:    "常听艺人",
			Cover:       s.coverArtRef(a.CoverArtID),
			Refreshable: true,
			Actions:     []string{},
		})
	}
	return items
}

type radioCursor struct {
	Station string `json:"s"`
	Seed    int64  `json:"seed"`
	Offset  int    `json:"o"`
}

func encodeRadioCursor(stationID string, seed int64, offset int) string {
	raw, err := json.Marshal(radioCursor{Station: stationID, Seed: seed, Offset: offset})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeRadioCursor(raw string) (radioCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return radioCursor{}, err
	}
	var c radioCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return radioCursor{}, err
	}
	return c, nil
}

// radioShuffleIDs copies ids and shuffles them deterministically from seed.
func radioShuffleIDs(ids []string, seed int64) []string {
	out := make([]string, len(ids))
	copy(out, ids)
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15))
	rng.Shuffle(len(out), func(i, j int) {
		out[i], out[j] = out[j], out[i]
	})
	return out
}

// radioPageIDs slices ids for a non-negative offset and positive limit.
func radioPageIDs(ids []string, offset, limit int) []string {
	if offset < 0 || offset >= len(ids) {
		return []string{}
	}
	end := offset + limit
	if end > len(ids) {
		end = len(ids)
	}
	return ids[offset:end]
}

// radioTracksInOrder loads tracks by id and preserves ids order, skipping rows
// that are missing or no longer have a playable file.
func (s *Server) radioTracksInOrder(ctx context.Context, ids []string) ([]store.Track, error) {
	if len(ids) == 0 {
		return []store.Track{}, nil
	}
	byID, err := s.store.TracksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]store.Track, 0, len(ids))
	for _, id := range ids {
		t, ok := byID[id]
		if !ok || t.Missing || t.FilePath == "" {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

type radioFMItem struct {
	local   bool
	track   store.Track
	preview store.FMSong
}

func (s *Server) handleRadioStationTracks(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx, uid := r.Context(), user.ID
	w.Header().Set("Cache-Control", "private, no-store")
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	limit := libLimitParam(r, "limit", 30, 100)

	stationID := strings.TrimSpace(r.PathValue("id"))
	var kind, genreName, artistID string
	switch {
	case stationID == "fm":
		kind = "fm"
	case stationID == "random":
		kind = "random"
	case strings.HasPrefix(stationID, "genre:") && len(stationID) > len("genre:"):
		kind = "genre"
		genreName = strings.TrimPrefix(stationID, "genre:")
	case strings.HasPrefix(stationID, "artist:") && len(stationID) > len("artist:"):
		kind = "artist"
		artistID = strings.TrimPrefix(stationID, "artist:")
	default:
		writeError(w, http.StatusNotFound, CodeNotFound, "Station not found", nil)
		return
	}

	q := r.URL.Query()
	var seed int64
	offset := 0
	if cursorRaw := q.Get("cursor"); cursorRaw != "" {
		c, err := decodeRadioCursor(cursorRaw)
		if err != nil || c.Station != stationID || c.Offset < 0 {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid cursor parameter", nil)
			return
		}
		seed = c.Seed
		offset = c.Offset
	} else if q.Has("seed") {
		raw := strings.TrimSpace(q.Get("seed"))
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid seed parameter", nil)
			return
		}
		seed = v
	} else if kind == "fm" {
		seed = 0
	} else {
		seed = time.Now().UnixNano()
	}

	switch kind {
	case "fm":
		s.handleRadioFMTracks(w, r, uid, stationID, seed, offset, limit)
	case "random":
		ids, err := s.store.RadioTrackIDsV1(ctx, "", "")
		if err != nil {
			libInternalError(s, w, "Failed to load radio station tracks", err)
			return
		}
		s.writeRadioShuffledTracks(w, r, uid, stationID, kind, ids, seed, offset, limit)
	case "genre":
		ids, err := s.store.RadioTrackIDsV1(ctx, genreName, "")
		if err != nil {
			libInternalError(s, w, "Failed to load radio station tracks", err)
			return
		}
		if len(ids) == 0 {
			writeError(w, http.StatusNotFound, CodeNotFound, "Station not found", nil)
			return
		}
		s.writeRadioShuffledTracks(w, r, uid, stationID, kind, ids, seed, offset, limit)
	case "artist":
		if _, err := s.store.ArtistDetailV1(ctx, artistID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, CodeNotFound, "Station not found", nil)
				return
			}
			libInternalError(s, w, "Failed to load radio station tracks", err)
			return
		}
		top, err := s.store.TopSongs(ctx, artistID, 500)
		if err != nil {
			libInternalError(s, w, "Failed to load radio station tracks", err)
			return
		}
		pool := make([]string, 0, len(top))
		present := make(map[string]bool, len(top))
		for _, t := range top {
			if present[t.ID] {
				continue
			}
			present[t.ID] = true
			pool = append(pool, t.ID)
		}
		similar, err := s.store.SimilarTracks(ctx, artistID, 200)
		if err != nil {
			libInternalError(s, w, "Failed to load radio station tracks", err)
			return
		}
		similarIDs := make([]string, 0, len(similar))
		for _, t := range similar {
			if present[t.ID] {
				continue
			}
			present[t.ID] = true
			similarIDs = append(similarIDs, t.ID)
		}
		sort.Strings(similarIDs)
		pool = append(pool, similarIDs...)

		all, err := s.store.TracksByIDs(ctx, pool)
		if err != nil {
			libInternalError(s, w, "Failed to load radio station tracks", err)
			return
		}
		filtered := make([]string, 0, len(pool))
		for _, id := range pool {
			t, ok := all[id]
			if !ok || t.Missing || t.FilePath == "" {
				continue
			}
			filtered = append(filtered, id)
		}
		if len(filtered) == 0 {
			writeError(w, http.StatusNotFound, CodeNotFound, "Station not found", nil)
			return
		}
		s.writeRadioShuffledTracks(w, r, uid, stationID, kind, filtered, seed, offset, limit)
	}
}

func (s *Server) writeRadioShuffledTracks(w http.ResponseWriter, r *http.Request, uid, stationID, kind string, ids []string, seed int64, offset, limit int) {
	ctx := r.Context()
	shuffled := radioShuffleIDs(ids, seed)
	pageIDs := radioPageIDs(shuffled, offset, limit)
	nextOffset := offset + len(pageIDs)
	total := len(ids)

	tracks, err := s.radioTracksInOrder(ctx, pageIDs)
	if err != nil {
		libInternalError(s, w, "Failed to load radio station tracks", err)
		return
	}
	items, err := s.SongList(ctx, uid, tracks)
	if err != nil {
		libInternalError(s, w, "Failed to load radio station tracks", err)
		return
	}
	if items == nil {
		items = []Song{}
	}
	resp := RadioTracksResponse{
		StationID: stationID,
		Kind:      kind,
		Seed:      seed,
		HasMore:   nextOffset < total,
		Total:     total,
		Items:     items,
	}
	if resp.HasMore {
		resp.Cursor = encodeRadioCursor(stationID, seed, nextOffset)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRadioFMTracks(w http.ResponseWriter, r *http.Request, uid, stationID string, seed int64, offset, limit int) {
	ctx := r.Context()
	if s.online == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "FM service unavailable", nil)
		return
	}
	m, err := s.online.FM(ctx, uid)
	if err != nil {
		libInternalError(s, w, "Could not read radio station tracks", err)
		return
	}

	ids := make([]string, 0)
	known := make(map[string]bool)
	for _, b := range m.Batches {
		for _, t := range b.Songs {
			if known[t.ID] {
				continue
			}
			known[t.ID] = true
			ids = append(ids, t.ID)
		}
	}
	tracks, err := s.store.TracksByIDs(ctx, ids)
	if err != nil {
		libInternalError(s, w, "Could not read radio station tracks", err)
		return
	}

	queue := make([]radioFMItem, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, b := range m.Batches {
		for _, t := range b.Songs {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			if local, ok := tracks[t.ID]; ok && !local.Missing {
				queue = append(queue, radioFMItem{local: true, track: local})
			} else if t.Source == "local" {
				continue
			} else {
				queue = append(queue, radioFMItem{preview: t})
			}
		}
	}
	total := len(queue)
	start := offset
	if start > total {
		start = total
	}
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := queue[start:end]
	nextOffset := offset + len(page)

	localTracks := make([]store.Track, 0)
	previewIDs := make([]string, 0)
	for _, e := range page {
		if e.local {
			localTracks = append(localTracks, e.track)
		} else {
			previewIDs = append(previewIDs, e.preview.ID)
		}
	}
	localSongs := make(map[string]Song, len(localTracks))
	if len(localTracks) > 0 {
		list, err := s.SongList(ctx, uid, localTracks)
		if err != nil {
			libInternalError(s, w, "Could not read radio station tracks", err)
			return
		}
		for i, t := range localTracks {
			localSongs[t.ID] = list[i]
		}
	}
	ann := map[string]store.Annotation{}
	if len(previewIDs) > 0 {
		ann, err = s.store.Annotations(ctx, uid, "track", previewIDs)
		if err != nil {
			libInternalError(s, w, "Could not read radio station tracks", err)
			return
		}
	}

	items := make([]Song, 0, len(page))
	pending := map[string]bool{}
	for _, e := range page {
		if e.local {
			items = append(items, localSongs[e.track.ID])
			continue
		}
		t := e.preview
		coverArt := covergrid.FMID
		if t.Cover != "" {
			coverArt = t.Cover
		}
		coverArt = s.coverArtRef(coverArt)
		album := t.Album
		if album == "" {
			album = store.FMName
		}
		song := Song{
			ID:            t.ID,
			Title:         t.Title,
			SortTitle:     t.Title,
			ArtistID:      t.ArtistID,
			Artist:        t.Artist,
			DisplayArtist: t.Artist,
			AlbumID:       t.AlbumID,
			Album:         album,
			AlbumArtist:   t.Artist,
			Genres:        []GenreRef{},
			CoverArt:      coverArt,
			Duration:      float64(t.Duration),
			Source:        t.Source,
			Streamable:    true,
			Downloadable:  false,
		}
		if a, ok := ann[t.ID]; ok {
			if a.StarredAt != "" {
				song.Starred = true
				v := a.StarredAt
				song.StarredAt = &v
			}
			song.PlayCount = a.PlayCount
			if a.LastPlayedAt != "" {
				v := a.LastPlayedAt
				song.LastPlayedAt = &v
			}
			if a.Starred() {
				if preview, e := s.store.FMPreview(ctx, t.ID); e == nil && s.online.FMDownloading(preview) {
					pending[t.ID] = true
				}
			}
		}
		items = append(items, song)
	}

	resp := RadioTracksResponse{
		StationID: stationID,
		Kind:      "fm",
		Seed:      seed,
		HasMore:   nextOffset < total,
		Total:     total,
		Items:     items,
	}
	if resp.HasMore {
		resp.Cursor = encodeRadioCursor(stationID, seed, nextOffset)
	}
	if len(m.Batches) > 0 {
		resp.Changed = m.Batches[0].Changed
		resp.Note = m.Batches[0].Note
	}
	if len(pending) > 0 {
		resp.Pending = pending
	}
	writeJSON(w, http.StatusOK, resp)
}

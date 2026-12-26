package apiv1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// HomeAlbums groups the four album rails returned by GET /api/v1/home.
type HomeAlbums struct {
	Newest   []Album `json:"newest"`
	Random   []Album `json:"random"`
	Recent   []Album `json:"recent"`
	Frequent []Album `json:"frequent"`
}

// HomeRadio groups radio stations returned by GET /api/v1/home.
type HomeRadio struct {
	Stations []RadioStation `json:"stations"`
}

// HomeResponse is the aggregate payload for GET /api/v1/home. It reuses the
// existing Album, Song, PlaylistSummary, RadioStation and Genre DTOs.
type HomeResponse struct {
	Albums           HomeAlbums        `json:"albums"`
	Playlists        []PlaylistSummary `json:"playlists"`
	Radio            HomeRadio         `json:"radio"`
	Genres           []Genre           `json:"genres"`
	RecommendedSongs []Song            `json:"recommendedSongs"`
}

type homeLimits struct {
	album    int
	song     int
	playlist int
	genre    int
}

type homeSnapshot struct {
	etag     string
	body     []byte
	revision int64
	expires  time.Time
}

type homeSnapshotCache struct {
	mu      sync.Mutex
	entries map[string]*homeSnapshot
	seed    uint64
}

// homeRoutes declares the aggregate home endpoint.
func homeRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/home",
			Summary:     "Aggregate home payload",
			Description: "Returns the authenticated user's private home snapshot: newest/random/recent/frequent albums, owned playlists, radio stations, genres ordered by visible song count with a representative coverArt cover id, and random recommended songs. albumLimit defaults to 14 (max 50), songLimit to 12 (max 50), playlistLimit to 50 (max 200) and genreLimit to 20 (max 100). random album/song blocks are part of the same cached snapshot; refresh=1 bypasses the short-lived cache and regenerates them with a new ETag. Responses carry ETag, Cache-Control: private, no-cache and Vary: Authorization; matching If-None-Match returns 304 Not Modified with an empty body.",
			Tag:         TagHome,
			Auth:        AuthUser,
			Handler:     (*Server).handleHome,
			QueryParams: []ParamSpec{
				{Name: "albumLimit", Type: "integer", Description: "Album count per rail (default 14, max 50)"},
				{Name: "songLimit", Type: "integer", Description: "Recommended song count (default 12, max 50)"},
				{Name: "playlistLimit", Type: "integer", Description: "Playlist summary count (default 50, max 200)"},
				{Name: "genreLimit", Type: "integer", Description: "Genre count ordered by songCount descending (default 20, max 100)"},
				{Name: "refresh", Type: "string", Description: "Set to 1 to bypass the cache and regenerate random blocks and ETag"},
			},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: HomeResponse{}, Description: "Home snapshot"},
				{Status: http.StatusNotModified, Type: nil, Description: "Home snapshot unchanged"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
	}
}

func homeLimitsOf(r *http.Request) homeLimits {
	return homeLimits{
		album:    libLimitParam(r, "albumLimit", 14, 50),
		song:     libLimitParam(r, "songLimit", 12, 50),
		playlist: libLimitParam(r, "playlistLimit", 50, 200),
		genre:    libLimitParam(r, "genreLimit", 20, 100),
	}
}

func homeCacheKey(userID string, limits homeLimits) string {
	return fmt.Sprintf("%s|%d|%d|%d|%d", userID, limits.album, limits.song, limits.playlist, limits.genre)
}

func homeETag(userID string, revision int64, limits homeLimits, seed uint64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("home-v1|%s|%d|%d|%d|%d|%d|%d",
		userID, revision, limits.album, limits.song, limits.playlist, limits.genre, seed)))
	return `"home-` + hex.EncodeToString(sum[:16]) + `"`
}

func (s *Server) homeCacheTTL() time.Duration {
	if sec := s.cfg.API.HomeCacheTTLSeconds; sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return 30 * time.Second
}

func (s *Server) nextHomeSeed() uint64 {
	c := &s.home
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seed == 0 {
		c.seed = uint64(time.Now().UnixNano())
	}
	c.seed++
	return c.seed
}

func (s *Server) getHomeSnapshot(key string, revision int64, now time.Time) *homeSnapshot {
	c := &s.home
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := c.entries[key]
	if snap == nil {
		return nil
	}
	if snap.revision != revision || !now.Before(snap.expires) {
		delete(c.entries, key)
		return nil
	}
	return snap
}

func (s *Server) putHomeSnapshot(key string, snap *homeSnapshot, now time.Time) {
	c := &s.home
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*homeSnapshot{}
	}
	c.entries[key] = snap
	if len(c.entries) > 2048 {
		for k, v := range c.entries {
			if !now.Before(v.expires) {
				delete(c.entries, k)
			}
		}
	}
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Store unavailable", nil)
		return
	}
	limits := homeLimitsOf(r)
	refresh := strings.TrimSpace(r.URL.Query().Get("refresh")) == "1"

	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Vary", "Authorization")

	revision, err := s.store.StateRevision(r.Context())
	if err != nil {
		libInternalError(s, w, "Failed to load home state", err)
		return
	}
	key := homeCacheKey(user.ID, limits)
	now := time.Now()
	var snap *homeSnapshot
	if !refresh {
		snap = s.getHomeSnapshot(key, revision, now)
	}
	if snap == nil {
		seed := s.nextHomeSeed()
		resp, err := s.buildHomeSnapshot(r.Context(), user.ID, limits)
		if err != nil {
			libInternalError(s, w, "Failed to load home", err)
			return
		}
		body, err := json.Marshal(resp)
		if err != nil {
			libInternalError(s, w, "Failed to encode home response", err)
			return
		}
		snap = &homeSnapshot{
			etag:     homeETag(user.ID, revision, limits, seed),
			body:     body,
			revision: revision,
			expires:  now.Add(s.homeCacheTTL()),
		}
		s.putHomeSnapshot(key, snap, now)
	}

	w.Header().Set("ETag", snap.etag)
	if playlistIfNoneMatch(r, snap.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(snap.body)
}

func (s *Server) buildHomeSnapshot(ctx context.Context, userID string, limits homeLimits) (HomeResponse, error) {
	newest, err := s.store.AlbumsV1(ctx, store.AlbumFilterV1{Sort: "newest", UserID: userID}, limits.album)
	if err != nil {
		return HomeResponse{}, err
	}
	random, err := s.store.AlbumsV1(ctx, store.AlbumFilterV1{Sort: "random", UserID: userID}, limits.album)
	if err != nil {
		return HomeResponse{}, err
	}
	recent, err := s.store.AlbumsV1(ctx, store.AlbumFilterV1{Sort: "recent", UserID: userID}, limits.album)
	if err != nil {
		return HomeResponse{}, err
	}
	frequent, err := s.store.AlbumsV1(ctx, store.AlbumFilterV1{Sort: "frequent", UserID: userID}, limits.album)
	if err != nil {
		return HomeResponse{}, err
	}
	hydrated, err := s.hydrateHomeAlbums(ctx, userID, [][]store.Album{newest, random, recent, frequent})
	if err != nil {
		return HomeResponse{}, err
	}

	tracks, err := s.store.RandomTracksV1(ctx, limits.song, "", 0, 0)
	if err != nil {
		return HomeResponse{}, err
	}
	songs, err := s.SongList(ctx, userID, tracks)
	if err != nil {
		return HomeResponse{}, err
	}
	if songs == nil {
		songs = []Song{}
	}

	playlists, err := s.store.OwnedPlaylists(ctx, userID)
	if err != nil {
		return HomeResponse{}, err
	}
	playlistItems := make([]PlaylistSummary, 0, min(len(playlists), limits.playlist))
	for i, p := range playlists {
		if i >= limits.playlist {
			break
		}
		playlistItems = append(playlistItems, s.mapStorePlaylist(p, userID))
	}

	genreStats, err := s.store.HomeGenresV1(ctx)
	if err != nil {
		return HomeResponse{}, err
	}
	genres := make([]Genre, 0, min(len(genreStats), limits.genre))
	for i, g := range genreStats {
		if i >= limits.genre {
			break
		}
		cover := ""
		if g.CoverArtID != "" {
			cover = s.coverArtRef(g.CoverArtID)
		}
		genres = append(genres, Genre{
			Name:       g.Name,
			SongCount:  g.SongCount,
			AlbumCount: g.AlbumCount,
			CoverArt:   cover,
		})
	}

	topGenres := make([]store.GenreStat, 0, min(len(genreStats), 12))
	for i, g := range genreStats {
		if i >= 12 {
			break
		}
		topGenres = append(topGenres, store.GenreStat{
			Name:       g.Name,
			SongCount:  g.SongCount,
			AlbumCount: g.AlbumCount,
		})
	}
	artists, err := s.store.FrequentArtists(ctx, userID)
	if err != nil {
		return HomeResponse{}, err
	}
	stations := s.buildRadioStations(topGenres, artists)
	if stations == nil {
		stations = []RadioStation{}
	}

	return HomeResponse{
		Albums: HomeAlbums{
			Newest:   hydrated[0],
			Random:   hydrated[1],
			Recent:   hydrated[2],
			Frequent: hydrated[3],
		},
		Playlists: playlistItems,
		Radio: HomeRadio{
			Stations: stations,
		},
		Genres:           genres,
		RecommendedSongs: songs,
	}, nil
}

// hydrateHomeAlbums maps all album rails and hydrates starred annotations for
// the user in one annotation query instead of one query per rail.
func (s *Server) hydrateHomeAlbums(ctx context.Context, userID string, lists [][]store.Album) ([][]Album, error) {
	seen := map[string]bool{}
	ids := make([]string, 0)
	for _, list := range lists {
		for _, a := range list {
			if !seen[a.ID] {
				seen[a.ID] = true
				ids = append(ids, a.ID)
			}
		}
	}
	ann := map[string]store.Annotation{}
	if userID != "" && len(ids) > 0 {
		var err error
		ann, err = s.store.Annotations(ctx, userID, "album", ids)
		if err != nil {
			return nil, err
		}
	}
	out := make([][]Album, len(lists))
	for i, list := range lists {
		rail := make([]Album, 0, len(list))
		for _, a := range list {
			rail = append(rail, s.AlbumDTO(a, ann[a.ID].StarredAt))
		}
		out[i] = rail
	}
	return out, nil
}

package apiv1

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

const TagStats = "Stats"

var statsCoverRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type statsCache struct {
	sync.Mutex
	at                   time.Time
	songs, albums, plays int
}

// NowPlayingCard is a public card projection of one live listener.
type NowPlayingCard struct {
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	CoverURL    *string `json:"coverUrl"`
	PositionSec float64 `json:"positionSec"`
	DurationSec float64 `json:"durationSec"`
	UpdatedAt   string  `json:"updatedAt"`
	SessionID   string  `json:"sessionId"`
	Client      string  `json:"client"`
}

// StatsResponse is the generic library/playback statistics payload.
type StatsResponse struct {
	Songs           int              `json:"songs"`
	Albums          int              `json:"albums"`
	TodayPlays      *int             `json:"todayPlays"`
	ActiveListeners int              `json:"activeListeners"`
	NowPlaying      []NowPlayingCard `json:"nowPlaying"`
}

func webStatsRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/stats",
			Summary:     "Library and live playback statistics",
			Description: "Read-only library and playback statistics: global song and album counts, today's plays (Beijing calendar day), the caller's active playing sessions and up to 3 live now-playing cards belonging to the authenticated caller. Uses the same bearer/API-key authentication as other v1 endpoints; coverUrl points at /api/v1/covers/{id}. Counts are cached 15s while listeners are active, 60s when idle.",
			Tag:         TagStats,
			Auth:        AuthUser,
			Handler:     (*Server).handleStats,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: StatsResponse{}, Description: "Current library and playback statistics and live cards"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid token"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Unexpected server failure"},
			},
		},
	}
}

func (s *Server) statsCoverAvailable(id string) bool {
	if !strings.HasPrefix(id, "al-") || !statsCoverRe.MatchString(id) {
		return false
	}
	st, err := os.Stat(libraryfs.CoverPath(filepath.Clean(s.coversDir), id))
	return err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= 2<<20
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	now := time.Now()
	active, cards, err := s.store.LiveTracks(r.Context(), now, user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Cannot load live listeners", nil)
		return
	}
	out := StatsResponse{
		ActiveListeners: active,
		NowPlaying:      make([]NowPlayingCard, 0, len(cards)),
	}
	for _, card := range cards {
		item := NowPlayingCard{
			Title:       card.Title,
			Artist:      card.Artist,
			PositionSec: card.Position,
			DurationSec: card.Duration,
			UpdatedAt:   card.UpdatedAt,
			SessionID:   card.SessionID,
			Client:      card.Client,
		}
		if card.CoverURL != nil {
			id := strings.TrimPrefix(*card.CoverURL, "/api/v1/covers/")
			if s.statsCoverAvailable(id) {
				u := "/api/v1/covers/" + s.coverArtRef(id)
				item.CoverURL = &u
			}
		}
		out.NowPlaying = append(out.NowPlaying, item)
	}

	ttl := time.Minute
	if active > 0 {
		ttl = 15 * time.Second
	}
	c := &s.stats
	c.Lock()
	if now.Sub(c.at) >= ttl || c.at.IsZero() || storeBeijingDay(c.at) != storeBeijingDay(now) {
		songs, albums, plays, e := s.store.DashboardCounts(r.Context(), now)
		if e != nil {
			c.Unlock()
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Cannot load statistics", nil)
			return
		}
		c.songs, c.albums, c.plays, c.at = songs, albums, plays, now
	}
	out.Songs, out.Albums = c.songs, c.albums
	plays := c.plays
	c.Unlock()
	if plays >= 0 {
		out.TodayPlays = &plays
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, out)
}

// storeBeijingDay mirrors store.BeijingDay without importing an unexported
// helper; both use the fixed UTC+8 offset.
func storeBeijingDay(t time.Time) string {
	return t.In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly)
}

package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

func TestStatsRoute(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	// Auth required.
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/stats", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth dashboard = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/stats", nil,
		http.Header{"Authorization": {"Bearer invalid"}})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token dashboard = %d %s", rec.Code, rec.Body.String())
	}

	// Cover + play + now-playing fixtures.
	coverDir := libraryfs.CoversDir(env.dataDir)
	if err := os.MkdirAll(coverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(libraryfs.CoverPath(coverDir, "al-1"), []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for range 2 {
		if err := env.store.RecordPlayV1(ctx, env.user.ID, "so-1", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.store.SetNowPlaying(ctx, env.user.ID, "", "so-1", "playing", 12340, 1, "web-player"); err != nil {
		t.Fatal(err)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/stats", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("cache-control = %q", got)
	}
	var stats StatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Songs != 3 || stats.Albums != 2 || stats.TodayPlays == nil || *stats.TodayPlays < 2 ||
		stats.ActiveListeners != 1 || len(stats.NowPlaying) != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	card := stats.NowPlaying[0]
	if card.Title != "Song One" || card.Artist != "Artist One" || card.PositionSec != 12.34 ||
		card.DurationSec != 180 || card.UpdatedAt == "" || card.SessionID != "default" || card.Client != "web-player" {
		t.Fatalf("card = %+v", card)
	}
	if card.CoverURL == nil || *card.CoverURL != "/api/v1/covers/"+env.coverRef("al-1") {
		t.Fatalf("coverUrl = %v", card.CoverURL)
	}
	// The new cover URL works with the same bearer token.
	req, err := http.NewRequest(http.MethodGet, *card.CoverURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	cw := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(cw, req)
	if cw.Code != http.StatusOK || cw.Body.String() != "jpeg" {
		t.Fatalf("v1 cover = %d %q", cw.Code, cw.Body.String())
	}

	// Route metadata is exposed to the generated docs.
	found := false
	for _, rt := range AllRoutes() {
		if rt.Method == http.MethodGet && rt.Pattern == "/api/v1/stats" {
			found = true
			if rt.Tag != TagStats || rt.Auth != AuthUser || rt.Handler == nil {
				t.Fatalf("route metadata = %+v", rt)
			}
		}
	}
	if !found {
		t.Fatal("stats route missing from AllRoutes")
	}

	// Paused listener disappears from live cards.
	if err := env.store.WebPaused(ctx, env.user.ID, "so-1"); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/stats", nil, nil)
	if !strings.Contains(rec.Body.String(), `"nowPlaying":[]`) {
		t.Fatalf("paused dashboard = %s", rec.Body.String())
	}
}

func TestStatsNowPlayingScopedToCaller(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	bob, err := env.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	bobToken, _, err := env.auth.CreateToken(ctx, bob.ID, "bob-stats")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetNowPlaying(ctx, env.user.ID, "", "so-1", "playing", 10000, 1, "web-player"); err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetNowPlaying(ctx, bob.ID, "", "so-2", "playing", 20000, 1, "ios"); err != nil {
		t.Fatal(err)
	}

	decode := func(headers http.Header) StatsResponse {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/stats", nil, headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("stats = %d %s", rec.Code, rec.Body.String())
		}
		var stats StatsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
			t.Fatal(err)
		}
		return stats
	}

	aliceStats := decode(nil)
	if aliceStats.ActiveListeners != 1 || len(aliceStats.NowPlaying) != 1 ||
		aliceStats.NowPlaying[0].Title != "Song One" {
		t.Fatalf("alice stats = %+v", aliceStats)
	}
	bobStats := decode(http.Header{"Authorization": {"Bearer " + bobToken}})
	if bobStats.ActiveListeners != 1 || len(bobStats.NowPlaying) != 1 ||
		bobStats.NowPlaying[0].Title != "Song Two" {
		t.Fatalf("bob stats = %+v", bobStats)
	}
}

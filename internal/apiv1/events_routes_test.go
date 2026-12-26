package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type scrobbleFailStore struct{}

func (scrobbleFailStore) RecordPlaybackEvent(context.Context, string, string, string, bool, time.Time, int64) (bool, error) {
	return false, errors.New("pg unavailable")
}

func TestPlaybackNowPlaying(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	rec := env.request(t, http.MethodPost, "/api/v1/playback/now-playing", NowPlayingRequest{
		SongID: "so-1", PositionSec: 32.5, IsPlaying: true,
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("now-playing status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("204 body = %q, want empty", rec.Body.String())
	}
	states, err := env.store.NowPlaying(ctx)
	if err != nil {
		t.Fatalf("NowPlaying: %v", err)
	}
	if len(states) != 1 {
		t.Fatalf("now_playing rows = %+v, want 1", states)
	}
	got := states[0]
	if got.UserID != env.user.ID || got.MediaID != "so-1" || got.State != "playing" ||
		got.PositionMs != 32500 || got.PlaybackRate != 1 || got.Client != playbackClientName {
		t.Fatalf("now_playing = %+v", got)
	}

	rec = env.request(t, http.MethodPost, "/api/v1/playback/now-playing", NowPlayingRequest{
		SongID: "so-2", PositionSec: 12, IsPlaying: false,
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("paused now-playing status = %d body=%s", rec.Code, rec.Body.String())
	}
	states, err = env.store.NowPlaying(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].MediaID != "so-2" || states[0].State != "paused" || states[0].PositionMs != 12000 {
		t.Fatalf("paused now_playing = %+v", states)
	}
}

func TestPlaybackNowPlayingValidationAndAuth(t *testing.T) {
	env := newTestEnv(t)

	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/playback/now-playing",
		NowPlayingRequest{SongID: "so-1", IsPlaying: true}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, "/api/v1/playback/now-playing", "{", nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed status = %d body=%s", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]NowPlayingRequest{
		"missing song":  {PositionSec: 10, IsPlaying: true},
		"negative pos":  {SongID: "so-1", PositionSec: -1, IsPlaying: true},
		"invalid state": {SongID: "so-1", PositionSec: 1, State: "bogus"},
		"long session":  {SongID: "so-1", PositionSec: 1, SessionID: strings.Repeat("x", 129)},
		"long client":   {SongID: "so-1", PositionSec: 1, Client: strings.Repeat("x", 121)},
	} {
		rec = env.request(t, http.MethodPost, "/api/v1/playback/now-playing", body, nil)
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("%s status = %d body=%s", name, rec.Code, rec.Body.String())
		}
	}
	rec = env.request(t, http.MethodPost, "/api/v1/playback/now-playing",
		NowPlayingRequest{SongID: "no-such-song", IsPlaying: true}, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown song status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPlaybackScrobbleDashboardRollbackAndRetry(t *testing.T) {
	env := newTestEnv(t)
	env.srv.events = env.store
	db := env.store.DB()
	if _, err := db.Exec(`create trigger fail_daily before insert on dashboard_plays begin select raise(abort, 'daily failure'); end`); err != nil {
		t.Fatal(err)
	}
	req := ScrobbleRequest{SongID: "so-1", EventID: "retry", Completed: true, ListenedSec: 12, PlayedAt: "2024-05-01T16:01:00Z"}
	post := func(want int, duplicate bool) {
		t.Helper()
		rec := env.request(t, http.MethodPost, "/api/v1/playback/scrobble", req, nil)
		if rec.Code != want {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if want == http.StatusOK {
			var resp ScrobbleResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.Accepted || resp.Duplicate != duplicate {
				t.Fatalf("response=%s err=%v", rec.Body.String(), err)
			}
		}
	}
	check := func(want int) {
		t.Helper()
		n, err := env.store.CountPlaybackEvents(t.Context(), env.user.ID)
		if err != nil || n != want {
			t.Fatalf("events=%d err=%v", n, err)
		}
		ann, err := env.store.Annotations(t.Context(), env.user.ID, "track", []string{"so-1"})
		if err != nil || int(ann["so-1"].PlayCount) != want {
			t.Fatalf("annotations=%+v err=%v", ann, err)
		}
	}
	post(http.StatusInternalServerError, false)
	check(0)
	if _, err := db.Exec(`drop trigger fail_daily`); err != nil {
		t.Fatal(err)
	}
	post(http.StatusOK, false)
	post(http.StatusOK, true)
	check(1)
}

func TestPlaybackScrobbleIdempotencyAndCounts(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	playedAt := time.Date(2026, 12, 22, 2, 40, 55, 0, time.UTC)

	req := ScrobbleRequest{
		SongID: "so-1", PlayedAt: playedAt.Format(time.RFC3339), Completed: true, EventID: "evt-1",
	}
	rec := env.request(t, http.MethodPost, "/api/v1/playback/scrobble", req, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("scrobble status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp ScrobbleResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode scrobble response: %v", err)
	}
	if !resp.Accepted || resp.Duplicate {
		t.Fatalf("first scrobble response = %+v", resp)
	}
	ann, err := env.store.Annotations(ctx, env.user.ID, "track", []string{"so-1"})
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-1"].PlayCount != 1 || ann["so-1"].LastPlayedAt != playedAt.Format(time.RFC3339) {
		t.Fatalf("annotation after first scrobble = %+v", ann["so-1"])
	}

	// Repeating the same eventId is accepted as duplicate and does not count.
	rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble", req, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("duplicate status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp = ScrobbleResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || !resp.Duplicate {
		t.Fatalf("duplicate scrobble response = %+v", resp)
	}
	ann, err = env.store.Annotations(ctx, env.user.ID, "track", []string{"so-1"})
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-1"].PlayCount != 1 {
		t.Fatalf("duplicate changed play_count: %+v", ann["so-1"])
	}

	// Non-completed events are stored but do not increment play counts.
	rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble", ScrobbleRequest{
		SongID: "so-1", PlayedAt: playedAt.Add(time.Minute).Format(time.RFC3339Nano),
		Completed: false, EventID: "evt-2",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("non-completed status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp = ScrobbleResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.Duplicate {
		t.Fatalf("non-completed response = %+v", resp)
	}
	ann, err = env.store.Annotations(ctx, env.user.ID, "track", []string{"so-1"})
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-1"].PlayCount != 1 {
		t.Fatalf("non-completed changed play_count: %+v", ann["so-1"])
	}

	// A new completed eventId increments again; omitted playedAt defaults to now.
	rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble", ScrobbleRequest{
		SongID: "so-1", Completed: true, EventID: "evt-3",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second completed status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp = ScrobbleResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.Duplicate {
		t.Fatalf("second completed response = %+v", resp)
	}
	ann, err = env.store.Annotations(ctx, env.user.ID, "track", []string{"so-1"})
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-1"].PlayCount != 2 {
		t.Fatalf("second completed play_count = %d, want 2", ann["so-1"].PlayCount)
	}
}

func TestPlaybackScrobbleValidationAuthAndUnavailable(t *testing.T) {
	env := newTestEnv(t)

	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/playback/scrobble",
		ScrobbleRequest{SongID: "so-1", Completed: true, EventID: "evt-1"}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble", "not json", nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed status = %d body=%s", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]ScrobbleRequest{
		"missing event":     {SongID: "so-1", Completed: true},
		"missing song":      {EventID: "evt-x", Completed: true},
		"bad playedAt":      {SongID: "so-1", PlayedAt: "yesterday", EventID: "evt-y", Completed: true},
		"negative listened": {SongID: "so-1", EventID: "evt-neg", Completed: true, ListenedSec: -1},
		"too long listened": {SongID: "so-1", EventID: "evt-big", Completed: true, ListenedSec: 86401},
	} {
		rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble", body, nil)
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("%s status = %d body=%s", name, rec.Code, rec.Body.String())
		}
	}
	rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble",
		ScrobbleRequest{SongID: "no-such-song", Completed: true, EventID: "evt-1"}, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown song status = %d body=%s", rec.Code, rec.Body.String())
	}

	env.srv.events = scrobbleFailStore{}
	rec = env.request(t, http.MethodPost, "/api/v1/playback/scrobble",
		ScrobbleRequest{SongID: "so-1", Completed: true, EventID: "evt-fail"}, nil)
	if rec.Code != http.StatusServiceUnavailable || env.decodeError(t, rec).Code != CodeServiceUnavailable {
		t.Fatalf("event store failure status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPlaybackEventRoutesRegistered(t *testing.T) {
	found := map[string]RouteSpec{}
	for _, spec := range eventRoutes() {
		found[spec.Method+" "+spec.Pattern] = spec
	}
	for _, key := range []string{
		"POST /api/v1/playback/now-playing",
		"POST /api/v1/playback/scrobble",
	} {
		spec, ok := found[key]
		if !ok {
			t.Fatalf("missing route %s", key)
		}
		if spec.Auth != AuthUser || spec.Tag != TagPlayback || spec.Handler == nil || spec.RequestType == nil {
			t.Fatalf("route %s metadata = %+v", key, spec)
		}
	}
}

func TestPlaybackScrobbleListenedSecAndListeningStats(t *testing.T) {
	env := newTestEnv(t)
	env.srv.events = env.store
	playedAt := time.Now().UTC()
	yesterday := playedAt.In(listeningStatsZone).Add(-24 * time.Hour)

	post := func(req ScrobbleRequest) ScrobbleResponse {
		t.Helper()
		rec := env.request(t, http.MethodPost, "/api/v1/playback/scrobble", req, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("scrobble %+v = %d %s", req, rec.Code, rec.Body.String())
		}
		var resp ScrobbleResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// e1 and e2 are today; e3 is yesterday; e4 has no listenedSec.
	if resp := post(ScrobbleRequest{SongID: "so-1", PlayedAt: playedAt.Format(time.RFC3339), Completed: true, EventID: "e1", ListenedSec: 30.5}); resp.Duplicate {
		t.Fatalf("e1 duplicate=%v", resp.Duplicate)
	}
	if resp := post(ScrobbleRequest{SongID: "so-1", PlayedAt: playedAt.Format(time.RFC3339), Completed: false, EventID: "e2", ListenedSec: 12}); resp.Duplicate {
		t.Fatalf("e2 duplicate=%v", resp.Duplicate)
	}
	if resp := post(ScrobbleRequest{SongID: "so-2", PlayedAt: yesterday.Format(time.RFC3339), Completed: true, EventID: "e3", ListenedSec: 20}); resp.Duplicate {
		t.Fatalf("e3 duplicate=%v", resp.Duplicate)
	}
	if resp := post(ScrobbleRequest{SongID: "so-1", PlayedAt: playedAt.Format(time.RFC3339), Completed: true, EventID: "e4"}); resp.Duplicate {
		t.Fatalf("e4 duplicate=%v", resp.Duplicate)
	}
	if resp := post(ScrobbleRequest{SongID: "so-1", PlayedAt: playedAt.Format(time.RFC3339), Completed: true, EventID: "e1", ListenedSec: 99}); !resp.Duplicate {
		t.Fatal("duplicate e1 not reported")
	}

	rec := env.request(t, http.MethodGet, "/api/v1/me/listening/stats", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats = %d %s", rec.Code, rec.Body.String())
	}
	var stats ListeningStatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.TotalListenedMs != 62500 || stats.TodayListenedMs != 42500 || len(stats.ByDay) != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	dayMap := map[string]ListeningDayStat{}
	for _, d := range stats.ByDay {
		dayMap[d.Day] = d
	}
	todayDay := storeBeijingDay(playedAt)
	yesterdayDay := storeBeijingDay(yesterday)
	if got := dayMap[todayDay]; got.ListenedMs != 42500 || got.Plays != 2 {
		t.Fatalf("today stat = %+v, want 42500ms/2 plays", got)
	}
	if got := dayMap[yesterdayDay]; got.ListenedMs != 20000 || got.Plays != 1 {
		t.Fatalf("yesterday stat = %+v, want 20000ms/1 play", got)
	}

	// Filter to one song.
	rec = env.request(t, http.MethodGet, "/api/v1/me/listening/stats?songId=so-1", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("song stats = %d %s", rec.Code, rec.Body.String())
	}
	stats = ListeningStatsResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.SongID != "so-1" || stats.TotalListenedMs != 42500 || stats.TodayListenedMs != 42500 || len(stats.ByDay) != 1 {
		t.Fatalf("song stats = %+v", stats)
	}
	if stats.ByDay[0].Day != todayDay || stats.ByDay[0].ListenedMs != 42500 || stats.ByDay[0].Plays != 2 {
		t.Fatalf("song byDay = %+v", stats.ByDay)
	}

	// Explicit single-day range.
	rec = env.request(t, http.MethodGet, "/api/v1/me/listening/stats?from="+todayDay+"&to="+todayDay, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("range stats = %d %s", rec.Code, rec.Body.String())
	}
	stats = ListeningStatsResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.From != todayDay || stats.To != todayDay || stats.TotalListenedMs != 42500 || len(stats.ByDay) != 1 {
		t.Fatalf("range stats = %+v", stats)
	}
}

func TestPlaybackListeningStatsValidationAndAuth(t *testing.T) {
	env := newTestEnv(t)
	if rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/me/listening/stats", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth stats = %d", rec.Code)
	}
	for _, query := range []string{
		"?from=bad",
		"?to=2026-13-40",
		"?from=2026-12-23&to=2026-12-22",
		"?from=2025-01-01&to=2026-12-23",
	} {
		rec := env.request(t, http.MethodGet, "/api/v1/me/listening/stats"+query, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("stats%s = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	rec := env.request(t, http.MethodGet, "/api/v1/me/listening/stats?songId=so-unknown", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown song stats = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPlaybackNowPlayingSessions(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	post := func(req NowPlayingRequest) {
		t.Helper()
		rec := env.request(t, http.MethodPost, "/api/v1/playback/now-playing", req, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("now-playing %+v = %d %s", req, rec.Code, rec.Body.String())
		}
	}
	post(NowPlayingRequest{SongID: "so-1", PositionSec: 10, IsPlaying: true, SessionID: "ios-1", Client: "ios"})
	post(NowPlayingRequest{SongID: "so-2", PositionSec: 20, IsPlaying: true, SessionID: "tv-1", Client: "appletv"})
	states, err := env.store.NowPlaying(ctx)
	if err != nil || len(states) != 2 {
		t.Fatalf("NowPlaying = %+v err=%v", states, err)
	}
	clients := map[string]string{}
	for _, st := range states {
		clients[st.SessionID] = st.Client
	}
	if clients["ios-1"] != "ios" || clients["tv-1"] != "appletv" {
		t.Fatalf("session clients = %+v", clients)
	}

	// Stats shows both sessions for the same user while both are playing.
	rec := env.request(t, http.MethodGet, "/api/v1/stats", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats = %d %s", rec.Code, rec.Body.String())
	}
	var stats StatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.ActiveListeners != 2 || len(stats.NowPlaying) != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	cardClients := map[string]string{}
	for _, card := range stats.NowPlaying {
		cardClients[card.SessionID] = card.Client
	}
	if cardClients["ios-1"] != "ios" || cardClients["tv-1"] != "appletv" {
		t.Fatalf("stats cards = %+v", stats.NowPlaying)
	}

	// Pausing iOS must leave the Apple TV session playing.
	post(NowPlayingRequest{SongID: "so-1", PositionSec: 10, IsPlaying: false, SessionID: "ios-1", Client: "ios"})
	states, _ = env.store.NowPlaying(ctx)
	bySession := map[string]string{}
	for _, st := range states {
		bySession[st.SessionID] = st.State
	}
	if bySession["ios-1"] != "paused" || bySession["tv-1"] != "playing" {
		t.Fatalf("states after pause = %+v", bySession)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/stats", nil, nil)
	stats = StatsResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.ActiveListeners != 1 || len(stats.NowPlaying) != 1 || stats.NowPlaying[0].SessionID != "tv-1" {
		t.Fatalf("stats after pause = %+v", stats)
	}

	// Explicit stopped deletes only that session and accepts an empty songId.
	post(NowPlayingRequest{SessionID: "tv-1", State: "stopped"})
	states, _ = env.store.NowPlaying(ctx)
	if len(states) != 1 || states[0].SessionID != "ios-1" || states[0].State != "paused" {
		t.Fatalf("states after stop = %+v", states)
	}

	// Legacy requests without sessionId/client still use default/api-v1.
	post(NowPlayingRequest{SongID: "so-3", PositionSec: 1, IsPlaying: true})
	states, _ = env.store.NowPlaying(ctx)
	foundDefault := false
	for _, st := range states {
		if st.SessionID == "default" && st.Client == playbackClientName && st.MediaID == "so-3" {
			foundDefault = true
		}
	}
	if !foundDefault {
		t.Fatalf("default legacy session missing: %+v", states)
	}
}

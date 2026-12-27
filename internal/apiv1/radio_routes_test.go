package apiv1

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func radioStationTracksPath(id string) string {
	return "/api/v1/radio/stations/" + url.PathEscape(id) + "/tracks"
}

func decodeRadioTracks(t *testing.T, body []byte) RadioTracksResponse {
	t.Helper()
	var resp RadioTracksResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode radio tracks %q: %v", string(body), err)
	}
	return resp
}

func radioSongIDs(items []Song) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestRadioRouteSpecs(t *testing.T) {
	routes := radioRoutes()
	if len(routes) != 2 {
		t.Fatalf("radio routes = %d want 2", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("incomplete route: %+v", spec)
		}
		if spec.Tag != tagRadio || spec.Auth != AuthUser {
			t.Fatalf("route %s %s tag/auth = %q/%q", spec.Method, spec.Pattern, spec.Tag, spec.Auth)
		}
		key := spec.Method + " " + spec.Pattern
		if _, dup := byKey[key]; dup {
			t.Fatalf("duplicate route %s", key)
		}
		byKey[key] = spec
	}

	stations, ok := byKey["GET /api/v1/radio/stations"]
	if !ok {
		t.Fatal("missing GET /api/v1/radio/stations")
	}
	for _, tc := range []struct {
		status int
		typ    any
	}{
		{http.StatusOK, RadioStationsResponse{}},
		{http.StatusUnauthorized, ErrorResponse{}},
		{http.StatusForbidden, ErrorResponse{}},
		{http.StatusInternalServerError, ErrorResponse{}},
	} {
		if !routeHasResponse(stations, tc.status, tc.typ) {
			t.Fatalf("stations missing response %d %T: %+v", tc.status, tc.typ, stations.ResponseTypes)
		}
	}

	tracks, ok := byKey["GET /api/v1/radio/stations/{id}/tracks"]
	if !ok {
		t.Fatal("missing GET /api/v1/radio/stations/{id}/tracks")
	}
	if len(tracks.PathParams) != 1 || tracks.PathParams[0].Name != "id" {
		t.Fatalf("tracks path params = %+v", tracks.PathParams)
	}
	if len(tracks.QueryParams) != 3 ||
		tracks.QueryParams[0].Name != "limit" ||
		tracks.QueryParams[1].Name != "seed" ||
		tracks.QueryParams[2].Name != "cursor" {
		t.Fatalf("tracks query params = %+v", tracks.QueryParams)
	}
	for _, tc := range []struct {
		status int
		typ    any
	}{
		{http.StatusOK, RadioTracksResponse{}},
		{http.StatusUnauthorized, ErrorResponse{}},
		{http.StatusForbidden, ErrorResponse{}},
		{http.StatusNotFound, ErrorResponse{}},
		{http.StatusUnprocessableEntity, ErrorResponse{}},
		{http.StatusInternalServerError, ErrorResponse{}},
		{http.StatusServiceUnavailable, ErrorResponse{}},
	} {
		if !routeHasResponse(tracks, tc.status, tc.typ) {
			t.Fatalf("tracks missing response %d %T: %+v", tc.status, tc.typ, tracks.ResponseTypes)
		}
	}

	all := map[string]bool{}
	for _, spec := range AllRoutes() {
		key := spec.Method + " " + spec.Pattern
		if all[key] {
			t.Fatalf("duplicate AllRoutes entry %s", key)
		}
		all[key] = true
	}
	for key := range byKey {
		if !all[key] {
			t.Fatalf("AllRoutes missing %s", key)
		}
	}
}

func TestRadioStationsAndTracks(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	// Unauthenticated requests are rejected on both radio endpoints.
	for _, path := range []string{
		"/api/v1/radio/stations",
		"/api/v1/radio/stations/random/tracks",
	} {
		rec := env.requestNoAuth(t, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
			t.Fatalf("unauth GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}

	// Recording a play makes ar-1 a frequent artist station.
	if err := env.store.RecordPlayV1(ctx, env.user.ID, "so-1", time.Now()); err != nil {
		t.Fatalf("record play so-1: %v", err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/radio/stations", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stations GET = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("stations cache-control = %q", got)
	}
	var stationsResp RadioStationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stationsResp); err != nil {
		t.Fatalf("decode stations %q: %v", rec.Body.String(), err)
	}
	if stationsResp.Total != len(stationsResp.Items) {
		t.Fatalf("stations total = %d items = %d", stationsResp.Total, len(stationsResp.Items))
	}

	var rawStations struct {
		Items []map[string]json.RawMessage `json:"items"`
		Total int                          `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rawStations); err != nil {
		t.Fatalf("decode raw stations %q: %v", rec.Body.String(), err)
	}
	if len(rawStations.Items) != len(stationsResp.Items) {
		t.Fatalf("raw station items = %d want %d", len(rawStations.Items), len(stationsResp.Items))
	}
	if len(rawStations.Items) > 0 {
		for _, key := range []string{"id", "kind", "title", "subtitle", "cover", "refreshable", "actions"} {
			if _, ok := rawStations.Items[0][key]; !ok {
				t.Fatalf("fm station JSON missing %q: %v", key, rawStations.Items[0])
			}
		}
	}

	byID := map[string]RadioStation{}
	pos := map[string]int{}
	for i, st := range stationsResp.Items {
		if _, dup := byID[st.ID]; dup {
			t.Fatalf("duplicate station id %q", st.ID)
		}
		byID[st.ID] = st
		pos[st.ID] = i
	}
	for _, want := range []string{"fm", "random", "genre:Rock", "genre:Jazz", "artist:ar-1"} {
		if _, ok := byID[want]; !ok {
			t.Fatalf("stations missing %q: %+v", want, stationsResp.Items)
		}
	}
	if pos["fm"] != 0 || pos["random"] != 1 {
		t.Fatalf("station order fm/random = %d/%d", pos["fm"], pos["random"])
	}
	if pos["genre:Rock"] >= pos["genre:Jazz"] {
		t.Fatalf("genre station order Rock/Jazz = %d/%d", pos["genre:Rock"], pos["genre:Jazz"])
	}
	if pos["artist:ar-1"] <= pos["genre:Jazz"] {
		t.Fatalf("artist station should follow genre stations: %d <= %d", pos["artist:ar-1"], pos["genre:Jazz"])
	}

	fmStation := byID["fm"]
	if fmStation.Kind != "fm" || fmStation.Title != "私人 FM" || fmStation.Subtitle != "AI 推荐" ||
		fmStation.Cover != "fm-cover-v1" || !fmStation.Refreshable ||
		!reflect.DeepEqual(fmStation.Actions, []string{"refresh", "discover", "star"}) {
		t.Fatalf("fm station = %+v", fmStation)
	}
	randomStation := byID["random"]
	if randomStation.Kind != "random" || randomStation.Title != "随机漫游" {
		t.Fatalf("random station = %+v", randomStation)
	}
	rockStation := byID["genre:Rock"]
	if rockStation.Kind != "genre" || rockStation.Title != "Rock" || rockStation.Subtitle != "曲风电台" {
		t.Fatalf("rock station = %+v", rockStation)
	}
	jazzStation := byID["genre:Jazz"]
	if jazzStation.Kind != "genre" || jazzStation.Title != "Jazz" || jazzStation.Subtitle != "曲风电台" {
		t.Fatalf("jazz station = %+v", jazzStation)
	}
	artistStation := byID["artist:ar-1"]
	if artistStation.Kind != "artist" || artistStation.Title != "Artist One" || artistStation.Subtitle != "常听艺人" {
		t.Fatalf("artist station = %+v", artistStation)
	}

	// Random station pagination with a fixed seed is deterministic and stable.
	randomFirstPath := radioStationTracksPath("random") + "?limit=2&seed=42"
	rec = env.request(t, http.MethodGet, randomFirstPath, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("random tracks GET = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("random tracks cache-control = %q", got)
	}
	var rawFirst map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rawFirst); err != nil {
		t.Fatalf("decode raw random tracks %q: %v", rec.Body.String(), err)
	}
	for _, key := range []string{"stationId", "kind", "seed", "cursor", "hasMore", "total", "items"} {
		if _, ok := rawFirst[key]; !ok {
			t.Fatalf("random tracks JSON missing %q: %v", key, rawFirst)
		}
	}
	first := decodeRadioTracks(t, rec.Body.Bytes())
	firstIDs := radioSongIDs(first.Items)
	firstBody := append([]byte(nil), rec.Body.Bytes()...)
	if first.StationID != "random" || first.Kind != "random" || first.Seed != 42 {
		t.Fatalf("random first metadata = %+v", first)
	}
	if len(first.Items) != 2 || first.Total != 3 || !first.HasMore || first.Cursor == "" {
		t.Fatalf("random first page = items %d total %d hasMore %v cursor %q",
			len(first.Items), first.Total, first.HasMore, first.Cursor)
	}
	for _, item := range first.Items {
		assertStandardRadioSong(t, item)
	}

	// Same seed and cursor produce the identical page and cursor.
	rec = env.request(t, http.MethodGet, randomFirstPath, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("random repeat GET = %d %s", rec.Code, rec.Body.String())
	}
	repeat := decodeRadioTracks(t, rec.Body.Bytes())
	if !reflect.DeepEqual(radioSongIDs(repeat.Items), firstIDs) || repeat.Cursor != first.Cursor {
		t.Fatalf("random repeat differed: ids %v/%v cursor %q/%q",
			firstIDs, radioSongIDs(repeat.Items), first.Cursor, repeat.Cursor)
	}
	if string(rec.Body.Bytes()) != string(firstBody) {
		t.Fatalf("random repeat body differed:\nfirst: %s\nrepeat: %s", firstBody, rec.Body.String())
	}

	// Second page from the opaque cursor yields the remaining track exactly once.
	rec = env.request(t, http.MethodGet, radioStationTracksPath("random")+"?limit=2&seed=42&cursor="+
		url.QueryEscape(first.Cursor), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("random second page = %d %s", rec.Code, rec.Body.String())
	}
	second := decodeRadioTracks(t, rec.Body.Bytes())
	if len(second.Items) != 1 || second.Total != 3 || second.HasMore || second.Cursor != "" {
		t.Fatalf("random second page = items %d total %d hasMore %v cursor %q",
			len(second.Items), second.Total, second.HasMore, second.Cursor)
	}
	assertStandardRadioSong(t, second.Items[0])
	seen := map[string]bool{}
	for _, id := range append(firstIDs, radioSongIDs(second.Items)...) {
		if seen[id] {
			t.Fatalf("random pagination duplicated %q", id)
		}
		seen[id] = true
	}
	if len(seen) != 3 {
		t.Fatalf("random pagination saw %d unique tracks, want 3", len(seen))
	}

	// Genre station pool is restricted to matching genre tracks.
	rec = env.request(t, http.MethodGet, radioStationTracksPath("genre:Rock")+"?limit=10&seed=11", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("genre tracks GET = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("genre tracks cache-control = %q", got)
	}
	rock := decodeRadioTracks(t, rec.Body.Bytes())
	if rock.StationID != "genre:Rock" || rock.Kind != "genre" || rock.Total != 2 ||
		len(rock.Items) != 2 || rock.HasMore || rock.Cursor != "" {
		t.Fatalf("genre:Rock tracks = %+v", rock)
	}
	rockIDs := map[string]bool{}
	for _, item := range rock.Items {
		assertStandardRadioSong(t, item)
		rockIDs[item.ID] = true
	}
	if !rockIDs["so-1"] || !rockIDs["so-2"] || len(rockIDs) != 2 {
		t.Fatalf("genre:Rock ids = %v", radioSongIDs(rock.Items))
	}

	// Cursor from random is rejected on a genre station; invalid inputs are 422.
	for _, tc := range []struct {
		name string
		path string
	}{
		{"mismatched cursor", radioStationTracksPath("genre:Rock") + "?seed=42&cursor=" + url.QueryEscape(first.Cursor)},
		{"invalid seed", radioStationTracksPath("random") + "?seed=notanint"},
		{"invalid cursor", radioStationTracksPath("random") + "?seed=42&cursor=" + url.QueryEscape("not-a-valid-cursor")},
	} {
		rec = env.request(t, http.MethodGet, tc.path, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("%s = %d %s, want 422 validation_failed", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Unknown station is 404, including unknown genre/artist station ids.
	for _, id := range []string{"does-not-exist", "genre:NoSuchGenre", "artist:missing"} {
		rec = env.request(t, http.MethodGet, radioStationTracksPath(id), nil, nil)
		if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
			t.Fatalf("unknown station %q = %d %s, want 404 not_found", id, rec.Code, rec.Body.String())
		}
	}
}

func assertStandardRadioSong(t *testing.T, song Song) {
	t.Helper()
	switch song.ID {
	case "so-1", "so-2", "so-3":
	default:
		t.Fatalf("unexpected radio song id %+v", song)
	}
	if song.Title == "" || song.Artist == "" || song.ArtistID == "" || song.AlbumID == "" ||
		song.Album == "" || song.CoverArt == "" || song.Duration <= 0 {
		t.Fatalf("incomplete radio song metadata %+v", song)
	}
	if !song.Streamable {
		t.Fatalf("radio song not streamable: %+v", song)
	}
}

func TestRadioFMStation(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	previewSong := store.FMSong{Title: "Preview", Source: "example", Prefix: "ex", RemoteID: "abcdefghijk"}
	pt, err := env.store.EnsurePluginTrack(ctx, "example", "ex", "abcdefghijk", previewSong.Title, previewSong.Artist, 99)
	if err != nil {
		t.Fatalf("reserve plugin track: %v", err)
	}
	previewID := pt.ID
	previewSong.ID = previewID
	previewSong.Duration = 99

	older := store.FMBatch{
		Note: "older note",
		Songs: []store.FMSong{
			{ID: "so-2", Title: "Song Two", Artist: "Artist One", Source: "local", Duration: 200},
			{ID: "so-1", Title: "Song One", Artist: "Artist One", Source: "local", Duration: 180},
		},
	}
	if err := env.store.PublishFM(ctx, env.user.ID, store.FMMix{}, older); err != nil {
		t.Fatalf("publish older FM batch: %v", err)
	}
	mix, err := env.store.FMMix(ctx, env.user.ID)
	if err != nil {
		t.Fatalf("read FM mix: %v", err)
	}
	latest := store.FMBatch{
		Note: "latest note",
		Songs: []store.FMSong{
			{ID: "so-1", Title: "Song One", Artist: "Artist One", Source: "local", Duration: 180},
			{ID: "so-gone", Title: "Gone", Artist: "Nobody", Source: "local", Duration: 10},
			previewSong,
		},
	}
	if err := env.store.PublishFM(ctx, env.user.ID, mix, latest); err != nil {
		t.Fatalf("publish latest FM batch: %v", err)
	}
	mix, err = env.store.FMMix(ctx, env.user.ID)
	if err != nil || len(mix.Batches) != 2 {
		t.Fatalf("final FM mix = %+v err=%v", mix, err)
	}
	latestChanged, latestNote := mix.Batches[0].Changed, mix.Batches[0].Note
	if latestChanged == "" || latestNote != "latest note" {
		t.Fatalf("latest batch metadata = %+v", mix.Batches[0])
	}
	if err := env.store.SetStarV1(ctx, env.user.ID, "track", "so-1", true); err != nil {
		t.Fatalf("star so-1: %v", err)
	}
	if err := env.store.SetStarV1(ctx, env.user.ID, "track", previewID, true); err != nil {
		t.Fatalf("star preview: %v", err)
	}

	rec := env.request(t, http.MethodGet, radioStationTracksPath("fm")+"?limit=2", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fm tracks GET = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("fm tracks cache-control = %q", got)
	}
	first := decodeRadioTracks(t, rec.Body.Bytes())
	if first.StationID != "fm" || first.Kind != "fm" || first.Total != 3 ||
		!first.HasMore || first.Cursor == "" {
		t.Fatalf("fm first page metadata = %+v", first)
	}
	if first.Changed != latestChanged || first.Note != latestNote {
		t.Fatalf("fm changed/note = %q/%q want %q/%q", first.Changed, first.Note, latestChanged, latestNote)
	}
	if len(first.Items) != 2 {
		t.Fatalf("fm first page items = %+v", first.Items)
	}
	local := first.Items[0]
	if local.ID != "so-1" || local.Title != "Song One" || local.Artist != "Artist One" ||
		local.ArtistID != "ar-1" || local.AlbumID != "al-1" || local.Album != "Album One" ||
		local.CoverArt != env.coverRef("al-1") || local.Source != "local" || !local.Streamable ||
		!local.Starred || local.Duration != 180 {
		t.Fatalf("fm local song = %+v", local)
	}
	preview := first.Items[1]
	if preview.ID != previewID || preview.Title != "Preview" || preview.Source != "example" ||
		!preview.Streamable || !preview.Temporary || preview.MetadataPending || preview.DownloadState != "" ||
		preview.Duration != 99 || !preview.Starred {
		t.Fatalf("fm preview song = %+v", preview)
	}
	for _, item := range first.Items {
		if item.ID == "so-gone" {
			t.Fatalf("fm tracks leaked vanished local id: %+v", item)
		}
	}

	rec = env.request(t, http.MethodGet, radioStationTracksPath("fm")+"?limit=2&cursor="+
		url.QueryEscape(first.Cursor), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fm second page = %d %s", rec.Code, rec.Body.String())
	}
	second := decodeRadioTracks(t, rec.Body.Bytes())
	if len(second.Items) != 1 || second.Total != 3 || second.HasMore || second.Cursor != "" {
		t.Fatalf("fm second page = items %d total %d hasMore %v cursor %q",
			len(second.Items), second.Total, second.HasMore, second.Cursor)
	}
	last := second.Items[0]
	if last.ID != "so-2" || last.Title != "Song Two" || !last.Streamable || last.Starred {
		t.Fatalf("fm second page item = %+v", last)
	}
	seen := map[string]bool{}
	for _, item := range append(first.Items, second.Items...) {
		if seen[item.ID] {
			t.Fatalf("fm pagination duplicated %q", item.ID)
		}
		seen[item.ID] = true
	}

	// Without the online service the FM station is unavailable.
	origOnline := env.srv.online
	t.Cleanup(func() { env.srv.online = origOnline })
	env.srv.online = nil
	rec = env.request(t, http.MethodGet, radioStationTracksPath("fm"), nil, nil)
	if rec.Code != http.StatusServiceUnavailable || env.decodeError(t, rec).Code != CodeServiceUnavailable {
		t.Fatalf("fm tracks without online = %d %s, want 503 service_unavailable", rec.Code, rec.Body.String())
	}
}

func TestRadioArtistStation(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	if err := env.store.RecordPlayV1(ctx, env.user.ID, "so-1", time.Now()); err != nil {
		t.Fatalf("record play so-1: %v", err)
	}
	if err := env.store.RecordPlayV1(ctx, env.user.ID, "so-2", time.Now()); err != nil {
		t.Fatalf("record play so-2: %v", err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/radio/stations", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stations GET = %d %s", rec.Code, rec.Body.String())
	}
	var stations RadioStationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stations); err != nil {
		t.Fatalf("decode stations %q: %v", rec.Body.String(), err)
	}
	found := false
	for _, st := range stations.Items {
		if st.ID == "artist:ar-1" {
			found = true
			if st.Kind != "artist" || st.Title != "Artist One" || st.Subtitle != "常听艺人" {
				t.Fatalf("artist station = %+v", st)
			}
		}
	}
	if !found {
		t.Fatalf("stations missing artist:ar-1: %+v", stations.Items)
	}

	rec = env.request(t, http.MethodGet, radioStationTracksPath("artist:ar-1")+"?seed=7&limit=10", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("artist tracks GET = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("artist tracks cache-control = %q", got)
	}
	tracks := decodeRadioTracks(t, rec.Body.Bytes())
	if tracks.StationID != "artist:ar-1" || tracks.Kind != "artist" || tracks.Seed != 7 {
		t.Fatalf("artist tracks metadata = %+v", tracks)
	}
	if tracks.Total < 2 || len(tracks.Items) < 2 || tracks.HasMore {
		t.Fatalf("artist tracks page = items %d total %d hasMore %v",
			len(tracks.Items), tracks.Total, tracks.HasMore)
	}
	ids := map[string]bool{}
	for _, item := range tracks.Items {
		assertStandardRadioSong(t, item)
		ids[item.ID] = true
	}
	if !ids["so-1"] || !ids["so-2"] {
		t.Fatalf("artist:ar-1 ids = %v", radioSongIDs(tracks.Items))
	}

	rec = env.request(t, http.MethodGet, radioStationTracksPath("artist:missing")+"?seed=7", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown artist station = %d %s, want 404 not_found", rec.Code, rec.Body.String())
	}
}

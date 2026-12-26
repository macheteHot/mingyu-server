package apiv1

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type rawSearchResponse struct {
	Items []struct {
		Kind string          `json:"kind"`
		Item json.RawMessage `json:"item"`
	} `json:"items"`
	Total  int `json:"total"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

func decodeSearchResponse(t *testing.T, rec *httptest.ResponseRecorder) rawSearchResponse {
	t.Helper()
	var out rawSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode search response %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestSearchRoutesMetadata(t *testing.T) {
	routes := searchRoutes()
	if len(routes) != 4 {
		t.Fatalf("searchRoutes() returned %d routes, want 4", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Handler == nil || spec.Summary == "" || spec.Tag != TagSearch || spec.Auth != AuthUser {
			t.Fatalf("incomplete search route spec: %+v", spec)
		}
		byKey[spec.Method+" "+spec.Pattern] = spec
	}
	getSearch := byKey["GET /api/v1/search"]
	if len(getSearch.QueryParams) == 0 || getSearch.RequestType != nil {
		t.Fatalf("GET search metadata = %+v", getSearch)
	}
	postSearch := byKey["POST /api/v1/search"]
	if postSearch.RequestType == nil || reflect.TypeOf(postSearch.RequestType) != reflect.TypeOf(SearchRequest{}) ||
		reflect.TypeOf(postSearch.ResponseTypes[0].Type) != reflect.TypeOf(SearchResponse{}) {
		t.Fatalf("POST search metadata = %+v", postSearch)
	}
	sources := byKey["GET /api/v1/search/sources"]
	if sources.RequestType != nil ||
		reflect.TypeOf(sources.ResponseTypes[0].Type) != reflect.TypeOf(SearchSourcesResponse{}) {
		t.Fatalf("search sources metadata = %+v", sources)
	}
	share := byKey["POST /api/v1/share/resolve"]
	if share.RequestType == nil || reflect.TypeOf(share.RequestType) != reflect.TypeOf(ShareResolveRequest{}) ||
		reflect.TypeOf(share.ResponseTypes[0].Type) != reflect.TypeOf(ShareResolveResponse{}) {
		t.Fatalf("share resolve metadata = %+v", share)
	}
}

func TestSearchLocalGETAndPOST(t *testing.T) {
	env := newTestEnv(t)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"get query", http.MethodGet, "/api/v1/search?query=Song", nil},
		{"get q alias", http.MethodGet, "/api/v1/search?q=Song", nil},
		{"get source local", http.MethodGet, "/api/v1/search?query=Song&source=local", nil},
		{"post", http.MethodPost, "/api/v1/search", map[string]any{"query": "Song"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(t, tc.method, tc.path, tc.body, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			resp := decodeSearchResponse(t, rec)
			if resp.Total != 3 || resp.Offset != 0 || resp.Limit != 20 || len(resp.Items) != 3 {
				t.Fatalf("response = %+v", resp)
			}
			seen := map[string]bool{}
			for _, it := range resp.Items {
				if it.Kind != "song" {
					t.Fatalf("kind = %q, want song", it.Kind)
				}
				var song Song
				if err := json.Unmarshal(it.Item, &song); err != nil {
					t.Fatal(err)
				}
				if song.Source != "local" || song.Temporary || !song.Streamable || !song.Downloadable {
					t.Fatalf("song = %+v", song)
				}
				seen[song.ID] = true
			}
			for _, id := range []string{"so-1", "so-2", "so-3"} {
				if !seen[id] {
					t.Fatalf("missing song %s in %+v", id, resp.Items)
				}
			}
		})
	}

	// Empty query browses local songs with pagination defaults/caps.
	rec := env.request(t, http.MethodGet, "/api/v1/search?limit=2", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty query status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSearchResponse(t, rec)
	if resp.Total != 3 || len(resp.Items) != 2 || resp.Limit != 2 || resp.Offset != 0 {
		t.Fatalf("empty query response = %+v", resp)
	}
}

func TestSearchTypesAndPagination(t *testing.T) {
	env := newTestEnv(t)

	// "One" matches two tracks (via title/artist/album), one album and one artist.
	rec := env.request(t, http.MethodGet, "/api/v1/search?query=One&types=albums,artists", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSearchResponse(t, rec)
	if resp.Total != 2 || len(resp.Items) != 2 {
		t.Fatalf("typed response = %+v", resp)
	}
	if resp.Items[0].Kind != "album" || resp.Items[1].Kind != "artist" {
		t.Fatalf("kinds = %q, %q", resp.Items[0].Kind, resp.Items[1].Kind)
	}
	var album Album
	if err := json.Unmarshal(resp.Items[0].Item, &album); err != nil {
		t.Fatal(err)
	}
	if album.ID != "al-1" || album.Name != "Album One" || album.Artist != "Artist One" {
		t.Fatalf("album = %+v", album)
	}
	var artist ArtistSummary
	if err := json.Unmarshal(resp.Items[1].Item, &artist); err != nil {
		t.Fatal(err)
	}
	if artist.ID != "ar-1" || artist.Name != "Artist One" || artist.SongCount != 2 || artist.AlbumCount != 1 {
		t.Fatalf("artist = %+v", artist)
	}

	// Repeated types query parameters behave like comma-separated ones.
	rec = env.request(t, http.MethodGet, "/api/v1/search?query=One&types=albums&types=artists", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("repeated types status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeSearchResponse(t, rec); got.Total != 2 {
		t.Fatalf("repeated types response = %+v", got)
	}

	// POST paginates the filtered items.
	rec = env.request(t, http.MethodPost, "/api/v1/search", map[string]any{
		"query": "One", "types": []string{"songs"}, "offset": 1, "limit": 1,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("post page status = %d body=%s", rec.Code, rec.Body.String())
	}
	page := decodeSearchResponse(t, rec)
	if page.Total != 2 || page.Offset != 1 || page.Limit != 1 || len(page.Items) != 1 {
		t.Fatalf("post page = %+v", page)
	}
	var song Song
	if err := json.Unmarshal(page.Items[0].Item, &song); err != nil {
		t.Fatal(err)
	}
	if song.ID != "so-2" {
		t.Fatalf("page song = %+v", song)
	}

	// Limit is capped at 100 on both GET and POST.
	rec = env.request(t, http.MethodGet, "/api/v1/search?query=Song&limit=500", nil, nil)
	if got := decodeSearchResponse(t, rec); got.Limit != 100 {
		t.Fatalf("GET cap limit = %d", got.Limit)
	}
	rec = env.request(t, http.MethodPost, "/api/v1/search", map[string]any{"query": "Song", "limit": 1000}, nil)
	if got := decodeSearchResponse(t, rec); got.Limit != 100 {
		t.Fatalf("POST cap limit = %d", got.Limit)
	}

	// Unknown source/type values are rejected.
	for _, tc := range []struct {
		name string
		path string
	}{
		{"bad source", "/api/v1/search?query=Song&source=podcast"},
		{"bad type", "/api/v1/search?query=Song&types=playlists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(t, http.MethodGet, tc.path, nil, nil)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			if body := env.decodeError(t, rec); body.Code != CodeValidationFailed || body.Message == "" {
				t.Fatalf("error = %+v", body)
			}
		})
	}
	rec = env.request(t, http.MethodPost, "/api/v1/search", "{not json", http.Header{"Content-Type": {"application/json"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %d body=%s", rec.Code, rec.Body.String())
	}
	if body := env.decodeError(t, rec); body.Code != CodeBadRequest {
		t.Fatalf("malformed JSON error = %+v", body)
	}
}

func TestSearchSources(t *testing.T) {
	env := newTestEnv(t)
	load := func() SearchSourcesResponse {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/search/sources", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var resp SearchSourcesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := load()
	if resp.PreferredSource != "auto" || resp.OnlineEnabled || resp.AIEnabled ||
		!resp.ShareResolve || len(resp.Sources) != 0 {
		t.Fatalf("disabled online sources response = %+v", resp)
	}
	// A preferred source is only reported when the online service is enabled
	// and a plugin source is installed.
	startFakeSourcePlugin(t, env.store)
	env.srv.online = online.New(config.External{Enabled: true},
		env.dataDir, env.libraryRoot, env.store, nil, nil, nil, slog.Default())
	if err := sourcecfg.SetPreferred(t.Context(), env.store, env.user.ID, "example"); err != nil {
		t.Fatalf("SetPreferred: %v", err)
	}
	resp = load()
	if !resp.OnlineEnabled || resp.PreferredSource != "example" || len(resp.Sources) != 1 {
		t.Fatalf("enabled sources response = %+v", resp)
	}
	byName := map[string]SearchSource{}
	for _, src := range resp.Sources {
		if src.Status == "" || !src.Enabled {
			t.Fatalf("incomplete source = %+v", src)
		}
		byName[src.Name] = src
	}
	ex, ok := byName["example"]
	if !ok || ex.Label != "Example" || !ex.Enabled ||
		ex.LinkOnly || ex.RateLimitedUntil != nil {
		t.Fatalf("example source = %+v", ex)
	}
	// Disabling the plugin source leaves no sources; preferred falls back to auto.
	cfg := sourcecfg.Load(t.Context(), env.store)
	cfg.Enabled["example"] = false
	if err := sourcecfg.Save(t.Context(), env.store, cfg); err != nil {
		t.Fatal(err)
	}
	resp = load()
	if resp.PreferredSource != "auto" || len(resp.Sources) != 0 {
		t.Fatalf("all text sources disabled response = %+v", resp)
	}
}

func TestShareResolveValidationAndDisabledOnline(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodPost, "/api/v1/share/resolve", map[string]any{}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty input status = %d body=%s", rec.Code, rec.Body.String())
	}
	if body := env.decodeError(t, rec); body.Code != CodeBadRequest {
		t.Fatalf("empty input error = %+v", body)
	}

	rec = env.request(t, http.MethodPost, "/api/v1/share/resolve", "{not json", http.Header{"Content-Type": {"application/json"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = env.request(t, http.MethodPost, "/api/v1/share/resolve",
		map[string]any{"url": "https://www.example.com/watch?v=dQw4w9WgXcQ"}, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("online disabled status = %d body=%s", rec.Code, rec.Body.String())
	}
	if body := env.decodeError(t, rec); body.Code != CodeServiceUnavailable {
		t.Fatalf("online disabled error = %+v", body)
	}
}

func TestSearchAndShareUnauthenticated(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/search?query=Song", nil},
		{http.MethodPost, "/api/v1/search", map[string]any{"query": "Song"}},
		{http.MethodGet, "/api/v1/search/sources", nil},
		{http.MethodPost, "/api/v1/share/resolve", map[string]any{"url": "https://example.com/x"}},
	}
	for _, tc := range cases {
		rec := env.requestNoAuth(t, tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s status = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if body := env.decodeError(t, rec); body.Code != CodeInvalidToken {
			t.Fatalf("%s %s error = %+v", tc.method, tc.path, body)
		}
	}
}

func TestSearchMappingHelpers(t *testing.T) {
	env := newTestEnv(t)

	// Online DTO carries a virtual id, source name and non-downloadable flags.
	song := env.srv.onlineSongDTO(online.Track{
		Source: "example", Prefix: "ex", ID: "abc123", Title: " 夜曲 ",
		Uploader: "周杰伦", Album: "十一月的萧邦", Duration: 226,
	})
	if song.ID != "ex:abc123" || song.Title != "夜曲" || song.Source != "example" ||
		song.Artist != "周杰伦" || song.Album != "十一月的萧邦" || song.AlbumArtist != "周杰伦" ||
		song.Duration != 226 || !song.Temporary || !song.Streamable || song.Downloadable ||
		song.Suffix != "m4a" || song.ContentType != "audio/mp4" {
		t.Fatalf("online song = %+v", song)
	}
	webSong := env.srv.onlineSongDTO(online.Track{Source: "web", Prefix: "url", ID: "https://example.com/a.mp3", Title: "Direct"})
	if webSong.ID != "url:https://example.com/a.mp3" || webSong.Source != "web" || webSong.AlbumArtist != "" || !webSong.Temporary {
		t.Fatalf("web song = %+v", webSong)
	}

	// Hint rows become explicit kind:hint items, never Song objects.
	hint := hintItem(online.Track{
		Source: online.HintSource, Prefix: online.HintPrefix, ID: "other",
		Title: "请先登录 Other", Hint: "登录后可搜索 Other", NoticeCode: "login_required",
	})
	if hint.NoticeCode != "login_required" || hint.Title != "请先登录 Other" ||
		hint.Message != "登录后可搜索 Other" {
		t.Fatalf("hint = %+v", hint)
	}

	localTrack, err := env.store.Track(context.Background(), "so-1")
	if err != nil {
		t.Fatal(err)
	}
	items, err := env.srv.mapSearchTracks(context.Background(), env.user.ID, []online.Track{
		{
			Source: online.HintSource, Prefix: online.HintPrefix, ID: "other",
			Title: "请先登录 Other", Hint: "登录后可搜索 Other", NoticeCode: "login_required",
		},
		{Source: "local", ID: "so-1"},
		{Source: "example", Prefix: "ex", ID: "vid1", Title: "Remote", Uploader: "Uploader", Duration: 100},
		{Source: "local", ID: "so-3"}, // resolved via the store when absent from the local map
	}, map[string]store.Track{"so-1": *localTrack})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 {
		t.Fatalf("mapped items = %+v", items)
	}
	if items[0].Kind != "hint" {
		t.Fatalf("item 0 kind = %q", items[0].Kind)
	}
	if got, ok := items[0].Item.(HintItem); !ok || got.NoticeCode != "login_required" {
		t.Fatalf("item 0 = %#v", items[0].Item)
	}
	if items[1].Kind != "song" || items[1].Item.(Song).ID != "so-1" || items[1].Item.(Song).Title != "Song One" {
		t.Fatalf("item 1 = %+v", items[1])
	}
	if items[2].Kind != "song" || items[2].Item.(Song).ID != "ex:vid1" || items[2].Item.(Song).Source != "example" {
		t.Fatalf("item 2 = %+v", items[2])
	}
	if items[3].Kind != "song" || items[3].Item.(Song).ID != "so-3" {
		t.Fatalf("item 3 = %+v", items[3])
	}

	// Share mapping drops hints, unresolved locals and unplayable locals.
	shareSongs, err := env.srv.shareSongs(context.Background(), env.user.ID, []online.Track{
		{Source: online.HintSource, Prefix: online.HintPrefix, ID: "x"},
		{Source: "local", ID: "so-1"},
		{Source: "local", ID: "missing"},
		{Source: "example", Prefix: "ex", ID: "vid2", Title: "Shared", Uploader: "Uploader"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(shareSongs) != 2 || shareSongs[0].ID != "so-1" || !shareSongs[0].Streamable ||
		shareSongs[1].ID != "ex:vid2" || !shareSongs[1].Streamable {
		t.Fatalf("share songs = %+v", shareSongs)
	}
}

func TestSearchOnlineSongCoverCache(t *testing.T) {
	env := newTestEnv(t)
	startFakeSourcePlugin(t, env.store)
	env.srv.online = online.New(config.External{Enabled: true},
		env.dataDir, env.libraryRoot, env.store, nil, nil, nil, slog.Default())

	rec := env.request(t, http.MethodGet, "/api/v1/search?query=Song&source=example", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("online search = %d %s", rec.Code, rec.Body.String())
	}
	resp := decodeSearchResponse(t, rec)
	var coverArt, songID string
	for _, it := range resp.Items {
		if it.Kind != "song" {
			continue
		}
		var song Song
		if err := json.Unmarshal(it.Item, &song); err != nil {
			t.Fatal(err)
		}
		if song.Source == "example" {
			if !song.Temporary {
				t.Fatalf("online search song temporary=false: %+v", song)
			}
			songID, coverArt = song.ID, song.CoverArt
			break
		}
	}
	if songID != "ex:dQw4w9WgXcQ" || !strings.HasPrefix(coverArt, "oc-") {
		t.Fatalf("online song id=%q coverArt=%q, want virtual id with online cover", songID, coverArt)
	}
	detailRec := env.request(t, http.MethodGet, "/api/v1/songs/"+songID, nil, nil)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("online song detail = %d %s", detailRec.Code, detailRec.Body.String())
	}
	var detail Song
	if err := json.Unmarshal(detailRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != songID || !detail.Temporary || detail.CoverArt == "" || detail.LyricRequest != nil {
		t.Fatalf("online song detail = %+v", detail)
	}
	// Direct high-precision requests for a temporary song are rejected.
	rec = env.request(t, http.MethodPost, "/api/v1/songs/"+songID+"/lyrics/request",
		map[string]any{"observedVersion": ""}, nil)
	if rec.Code != http.StatusConflict || env.decodeError(t, rec).Code != CodeConflict {
		t.Fatalf("temporary lyric request = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/"+songID+"/lyrics/request", nil, nil)
	if rec.Code != http.StatusConflict || env.decodeError(t, rec).Code != CodeConflict {
		t.Fatalf("temporary lyric request progress = %d %s", rec.Code, rec.Body.String())
	}
	// Without plugin lyrics, the lyrics endpoint returns the fixed notice as
	// plain text and disables the high-precision request action.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/"+songID+"/lyrics", nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") == "" {
		t.Fatalf("temporary lyrics = %d %s", rec.Code, rec.Body.String())
	}
	var lyrics LyricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &lyrics); err != nil {
		t.Fatal(err)
	}
	if len(lyrics.Layers) != 1 || lyrics.Layers[0].Synced || len(lyrics.Layers[0].Lines) != 1 ||
		lyrics.Layers[0].Lines[0].Text != temporaryOnlineLyricsNotice ||
		lyrics.Request.CanRequest || lyrics.Request.State != "none" {
		t.Fatalf("temporary lyrics response = %+v", lyrics)
	}

	// The cover endpoint lazily fetches the plugin thumbnail into the core
	// cover cache and serves it as JPEG.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+coverArt, nil, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.HasPrefix(rec.Body.String(), "\xff\xd8\xff") {
		t.Fatalf("online cover = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if _, err := os.Stat(filepath.Join(env.coversDir, strings.Split(coverArt, "~")[0]+".jpg")); err != nil {
		t.Fatalf("cover not cached in core covers dir: %v", err)
	}
}

func TestTemporaryOnlineLyricsFromPlugin(t *testing.T) {
	env := newTestEnv(t)
	startFakeSourcePluginWithLyrics(t, env.store, "[00:01.00]Hello\n[00:03.00]World\n")
	env.srv.online = online.New(config.External{Enabled: true},
		env.dataDir, env.libraryRoot, env.store, nil, nil, nil, slog.Default())

	rec := env.request(t, http.MethodGet, "/api/v1/songs/ex:dQw4w9WgXcQ/lyrics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("temporary plugin lyrics = %d %s", rec.Code, rec.Body.String())
	}
	var body LyricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.SongID != "ex:dQw4w9WgXcQ" || body.Request.CanRequest || body.Request.State != "none" ||
		len(body.Layers) != 1 || !body.Layers[0].Synced || len(body.Layers[0].Lines) != 2 ||
		body.Layers[0].Lines[0].Text != "Hello" || body.Layers[0].Lines[1].Text != "World" {
		t.Fatalf("temporary plugin lyrics response = %+v", body)
	}
	// Conditional requests reuse the same temporary lyric payload.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/songs/ex:dQw4w9WgXcQ/lyrics", nil)
	req.Header.Set("Authorization", "Bearer "+env.token)
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	notModified := httptest.NewRecorder()
	env.srv.ServeHTTP(notModified, req)
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("temporary lyrics conditional = %d %s", notModified.Code, notModified.Body.String())
	}
}

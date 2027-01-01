package apiv1

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestFMRouteSpecs(t *testing.T) {
	routes := webFMRoutes()
	if len(routes) != 2 {
		t.Fatalf("FM routes = %d want 2", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("incomplete route: %+v", spec)
		}
		if spec.Tag != tagFM || spec.Auth != AuthUser {
			t.Fatalf("route %s %s tag/auth = %q/%q", spec.Method, spec.Pattern, spec.Tag, spec.Auth)
		}
		key := spec.Method + " " + spec.Pattern
		if _, dup := byKey[key]; dup {
			t.Fatalf("duplicate route %s", key)
		}
		byKey[key] = spec
	}
	get, ok := byKey["GET /api/v1/fm"]
	if !ok {
		t.Fatal("missing GET /api/v1/fm")
	}
	if len(get.QueryParams) != 5 ||
		get.QueryParams[0].Name != "cover" || get.QueryParams[1].Name != "log" ||
		get.QueryParams[2].Name != "width" || get.QueryParams[3].Name != "height" ||
		get.QueryParams[4].Name != "format" {
		t.Fatalf("GET query params = %+v", get.QueryParams)
	}
	if !routeHasResponse(get, http.StatusOK, FMMixResponse{}) ||
		!routeHasResponse(get, http.StatusNotFound, ErrorResponse{}) {
		t.Fatalf("GET responses = %+v", get.ResponseTypes)
	}
	post, ok := byKey["POST /api/v1/fm"]
	if !ok {
		t.Fatal("missing POST /api/v1/fm")
	}
	if reflect.TypeOf(post.RequestType) != reflect.TypeOf(FMActionRequest{}) {
		t.Fatalf("POST request type = %T want FMActionRequest", post.RequestType)
	}
	if !routeHasResponse(post, http.StatusNoContent, nil) ||
		!routeHasResponse(post, http.StatusConflict, ErrorResponse{}) ||
		!routeHasResponse(post, http.StatusBadRequest, ErrorResponse{}) {
		t.Fatalf("POST responses = %+v", post.ResponseTypes)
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

func routeHasResponse(spec RouteSpec, status int, typ any) bool {
	for _, resp := range spec.ResponseTypes {
		if resp.Status == status && reflect.TypeOf(resp.Type) == reflect.TypeOf(typ) && resp.Description != "" {
			return true
		}
	}
	return false
}

func TestFMGetAuthCoverAndLogNotFound(t *testing.T) {
	env := newTestEnv(t)

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/fm", nil},
		{http.MethodGet, "/api/v1/fm?cover=1", nil},
		{http.MethodGet, "/api/v1/fm?log=2026-01-01T00:00:00Z", nil},
		{http.MethodPost, "/api/v1/fm", map[string]any{"refresh": true}},
	} {
		rec := env.requestNoAuth(t, tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
			t.Fatalf("unauth %s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	rec := env.request(t, http.MethodGet, "/api/v1/fm?cover=1", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("cover = %d bodylen=%d", rec.Code, rec.Body.Len())
	}
	b := rec.Body.Bytes()
	if len(b) < 3 || b[0] != 0xff || b[1] != 0xd8 || b[2] != 0xff {
		t.Fatalf("cover is not JPEG: %x", b[:min(len(b), 8)])
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("cover content-type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=86400" {
		t.Fatalf("cover cache-control = %q", got)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/fm?log=2026-01-01T00:00:00Z", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing log = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("log cache-control = %q", got)
	}
}

func TestFMMixEnrichmentAndPrivateLog(t *testing.T) {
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

	logEntry := &store.FMLog{
		Model:            "model-x",
		System:           "system-prompt",
		Input:            "seed-input",
		Response:         "private-response",
		Profile:          "profile-text",
		ModelMS:          12,
		ElapsedMS:        34,
		PromptTokens:     1,
		CompletionTokens: 2,
		TotalTokens:      3,
		Matches:          []store.FMMatch{{Artist: "A", Title: "B", Result: "命中", Source: "local"}},
		Filler:           2,
	}
	batch := store.FMBatch{
		Note: "AI 推荐",
		Songs: []store.FMSong{
			{ID: "so-1", Title: "Song One", Artist: "Artist One", Source: "local", Duration: 180},
			{ID: "so-gone", Title: "Gone", Artist: "Nobody", Source: "local", Duration: 10},
			previewSong,
		},
		Log: logEntry,
	}
	if err := env.store.PublishFM(ctx, env.user.ID, store.FMMix{}, batch); err != nil {
		t.Fatalf("publish FM: %v", err)
	}
	if err := env.store.SetUserAIRecommendation(ctx, env.user.ID, true); err != nil {
		t.Fatalf("enable AI recommendation: %v", err)
	}
	if err := env.store.SetFMDiscovery(ctx, env.user.ID, true); err != nil {
		t.Fatalf("set discovery: %v", err)
	}
	if err := env.store.SetStarV1(ctx, env.user.ID, "track", "so-1", true); err != nil {
		t.Fatalf("star so-1: %v", err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/fm", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("FM GET = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("FM GET cache-control = %q", got)
	}
	if strings.Contains(rec.Body.String(), "private-response") {
		t.Fatal("FM polling leaked the private recommendation log")
	}
	var resp FMMixResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode FM mix %q: %v", rec.Body.String(), err)
	}
	if !resp.Discover || resp.Running || len(resp.Batches) != 1 {
		t.Fatalf("mix = %+v", resp)
	}
	if resp.Starred["so-1"] != true || resp.Starred[previewID] != false {
		t.Fatalf("starred = %+v", resp.Starred)
	}
	if strings.Contains(rec.Body.String(), `"pending"`) {
		t.Fatalf("FM mix still exposes pending map: %s", rec.Body.String())
	}
	batchResp := resp.Batches[0]
	if batchResp.Changed == "" || batchResp.Note != "AI 推荐" || !batchResp.HasLog || len(batchResp.Songs) != 2 {
		t.Fatalf("batch = %+v", batchResp)
	}
	var gotLocal, gotPreview *FMSongDTO
	for i := range batchResp.Songs {
		switch batchResp.Songs[i].ID {
		case "so-1":
			gotLocal = &batchResp.Songs[i]
		case previewID:
			gotPreview = &batchResp.Songs[i]
		default:
			t.Fatalf("unexpected song %+v", batchResp.Songs[i])
		}
	}
	if gotLocal == nil || gotLocal.Source != "local" || gotLocal.ArtistID != "ar-1" ||
		gotLocal.AlbumID != "al-1" || gotLocal.Album != "Album One" || gotLocal.Cover != env.coverRef("al-1") ||
		gotLocal.Title != "Song One" || gotLocal.Artist != "Artist One" || gotLocal.Duration != 180 {
		t.Fatalf("local song = %+v", gotLocal)
	}
	if gotPreview == nil || gotPreview.Source != "example" || gotPreview.Title != "Preview" ||
		gotPreview.Duration != 99 || gotPreview.DownloadState != "" {
		t.Fatalf("preview song = %+v", gotPreview)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/fm?log="+url.QueryEscape(batchResp.Changed), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("FM log = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("FM log cache-control = %q", got)
	}
	var logResp FMLogDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &logResp); err != nil {
		t.Fatalf("decode FM log %q: %v", rec.Body.String(), err)
	}
	if logResp.Model != "model-x" || logResp.Response != "private-response" || logResp.Profile != "profile-text" ||
		logResp.ModelMS != 12 || logResp.ElapsedMS != 34 || logResp.PromptTokens != 1 ||
		logResp.CompletionTokens != 2 || logResp.TotalTokens != 3 || logResp.Filler != 2 ||
		len(logResp.Matches) != 1 || logResp.Matches[0].Result != "命中" {
		t.Fatalf("log = %+v", logResp)
	}
}

func TestFMPostActionsAndValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	path := "/api/v1/fm"

	rec := env.request(t, http.MethodPost, path, []byte("{"), http.Header{"Content-Type": {"application/json"}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed body = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, path, FMActionRequest{}, nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("empty action = %d %s", rec.Code, rec.Body.String())
	}
	unknownStar := true
	rec = env.request(t, http.MethodPost, path, FMActionRequest{ID: "not-in-batch", Star: &unknownStar}, nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("unknown star = %d %s", rec.Code, rec.Body.String())
	}

	// Publish an explicit batch containing so-1 and a preview so POST actions have known ids.
	previewSong := store.FMSong{Title: "Preview", Source: "example", Prefix: "ex", RemoteID: "abcdefghijk"}
	pt, err := env.store.EnsurePluginTrack(ctx, "example", "ex", "abcdefghijk", previewSong.Title, previewSong.Artist, 0)
	if err != nil {
		t.Fatalf("reserve plugin track: %v", err)
	}
	previewID := pt.ID
	previewSong.ID = previewID
	currentMix, err := env.store.FMMix(ctx, env.user.ID)
	if err != nil {
		t.Fatalf("read FM mix: %v", err)
	}
	if err := env.store.PublishFM(ctx, env.user.ID, currentMix, store.FMBatch{
		Note:  "manual",
		Songs: []store.FMSong{{ID: "so-1", Title: "Song One", Artist: "Artist One", Source: "local", Duration: 180}, previewSong},
	}); err != nil {
		t.Fatalf("publish FM: %v", err)
	}

	// Star and unstar a known local song.
	rec = env.request(t, http.MethodPost, path, map[string]any{"id": "so-1", "star": true}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("star so-1 = %d %s", rec.Code, rec.Body.String())
	}
	ann, err := env.store.Annotations(ctx, env.user.ID, "track", []string{"so-1"})
	if err != nil || !ann["so-1"].Starred() {
		t.Fatalf("so-1 starred ann=%+v err=%v", ann, err)
	}
	rec = env.request(t, http.MethodPost, path, map[string]any{"id": "so-1", "star": false}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unstar so-1 = %d %s", rec.Code, rec.Body.String())
	}
	ann, err = env.store.Annotations(ctx, env.user.ID, "track", []string{"so-1"})
	if err != nil || ann["so-1"].Starred() {
		t.Fatalf("so-1 unstarred ann=%+v err=%v", ann, err)
	}

	// Starring a preview while online is disabled fails with a v1 error (the download cannot start).
	rec = env.request(t, http.MethodPost, path, map[string]any{"id": previewID, "star": true}, nil)
	if rec.Code != http.StatusInternalServerError || env.decodeError(t, rec).Code != CodeInternalError {
		t.Fatalf("preview star disabled = %d %s", rec.Code, rec.Body.String())
	}

	// Discovery requires the administrator to enable AI recommendations first.
	rec = env.request(t, http.MethodPost, path, map[string]any{"discover": true}, nil)
	if rec.Code != http.StatusForbidden || env.decodeError(t, rec).Code != CodeForbidden {
		t.Fatalf("discover without permission = %d %s", rec.Code, rec.Body.String())
	}
	if err := env.store.SetUserAIRecommendation(ctx, env.user.ID, true); err != nil {
		t.Fatalf("enable AI recommendation: %v", err)
	}

	// Discovery preference persists and triggers an async refresh.
	rec = env.request(t, http.MethodPost, path, map[string]any{"discover": true}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("discover = %d %s", rec.Code, rec.Body.String())
	}
	waitFMRefreshDone(t, env, env.user.ID)
	mix, err := env.store.FMMix(ctx, env.user.ID)
	if err != nil || !mix.Discover {
		t.Fatalf("mix after discover = %+v err=%v", mix, err)
	}

	// Refresh triggers another async update and returns 204.
	rec = env.request(t, http.MethodPost, path, map[string]any{"refresh": true}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body.String())
	}
	waitFMRefreshDone(t, env, env.user.ID)
}

func waitFMRefreshDone(t *testing.T, env *testEnv, uid string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for env.online.FMRunning(uid) {
		if time.Now().After(deadline) {
			t.Fatal("FM refresh did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

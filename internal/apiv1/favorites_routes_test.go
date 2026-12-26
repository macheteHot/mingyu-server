package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func decodeFavoriteSummary(t *testing.T, body []byte) FavoriteLists {
	t.Helper()
	var out FavoriteLists
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode favorites summary %q: %v", body, err)
	}
	return out
}

func TestFavoritesEmptySummary(t *testing.T) {
	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/v1/favorites", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	// Empty collections must encode as [] rather than null.
	var raw struct {
		Songs   map[string]json.RawMessage `json:"songs"`
		Albums  map[string]json.RawMessage `json:"albums"`
		Artists map[string]json.RawMessage `json:"artists"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for name, obj := range map[string]map[string]json.RawMessage{
		"songs": raw.Songs, "albums": raw.Albums, "artists": raw.Artists,
	} {
		if string(obj["items"]) != "[]" {
			t.Fatalf("%s.items = %s, want []", name, obj["items"])
		}
		if string(obj["total"]) != "0" || string(obj["offset"]) != "0" || string(obj["limit"]) != "100" {
			t.Fatalf("%s pagination = total:%s offset:%s limit:%s", name, obj["total"], obj["offset"], obj["limit"])
		}
	}
	out := decodeFavoriteSummary(t, rec.Body.Bytes())
	if out.Songs.Items == nil || out.Albums.Items == nil || out.Artists.Items == nil {
		t.Fatalf("nil item slices: %+v", out)
	}
	if len(out.Songs.Items) != 0 || len(out.Albums.Items) != 0 || len(out.Artists.Items) != 0 {
		t.Fatalf("expected empty summary: %+v", out)
	}
}

func TestFavoritesStarListPaginationAndUnstar(t *testing.T) {
	env := newTestEnv(t)

	// Star one song, one album and one artist.
	stars := []string{
		"/api/v1/favorites/songs/so-1",
		"/api/v1/favorites/albums/al-1",
		"/api/v1/favorites/artists/ar-1",
	}
	for _, path := range stars {
		rec := env.request(t, http.MethodPut, path, nil, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("PUT %s body = %q, want empty", path, rec.Body.String())
		}
	}

	// Star two more songs for pagination.
	for _, path := range []string{
		"/api/v1/favorites/songs/so-2",
		"/api/v1/favorites/songs/so-3",
	} {
		if rec := env.request(t, http.MethodPut, path, nil, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	rec := env.request(t, http.MethodGet, "/api/v1/favorites", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary status = %d body=%s", rec.Code, rec.Body.String())
	}
	summary := decodeFavoriteSummary(t, rec.Body.Bytes())
	if summary.Songs.Total != 3 || len(summary.Songs.Items) != 3 ||
		summary.Albums.Total != 1 || len(summary.Albums.Items) != 1 ||
		summary.Artists.Total != 1 || len(summary.Artists.Items) != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	for _, song := range summary.Songs.Items {
		if !song.Starred || song.StarredAt == nil || *song.StarredAt == "" {
			t.Fatalf("song not marked starred: %+v", song)
		}
	}
	if !summary.Albums.Items[0].Starred || summary.Albums.Items[0].StarredAt == nil {
		t.Fatalf("album not marked starred: %+v", summary.Albums.Items[0])
	}
	if !summary.Artists.Items[0].Starred || summary.Artists.Items[0].StarredAt == nil {
		t.Fatalf("artist not marked starred: %+v", summary.Artists.Items[0])
	}

	// Type list with pagination.
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/songs?limit=2&offset=0", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("songs page status = %d body=%s", rec.Code, rec.Body.String())
	}
	var songPage Paginated[Song]
	if err := json.Unmarshal(rec.Body.Bytes(), &songPage); err != nil {
		t.Fatal(err)
	}
	if songPage.Total != 3 || len(songPage.Items) != 2 || songPage.Offset != 0 || songPage.Limit != 2 {
		t.Fatalf("song page = %+v", songPage)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/songs?limit=2&offset=2", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("songs offset status = %d body=%s", rec.Code, rec.Body.String())
	}
	songPage = Paginated[Song]{}
	if err := json.Unmarshal(rec.Body.Bytes(), &songPage); err != nil {
		t.Fatal(err)
	}
	if songPage.Total != 3 || len(songPage.Items) != 1 || songPage.Offset != 2 || songPage.Limit != 2 {
		t.Fatalf("song offset page = %+v", songPage)
	}
	// Default limit is 50 and limit is capped at 200.
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/albums", nil, nil)
	var albumPage Paginated[Album]
	if err := json.Unmarshal(rec.Body.Bytes(), &albumPage); err != nil {
		t.Fatal(err)
	}
	if albumPage.Total != 1 || len(albumPage.Items) != 1 || albumPage.Limit != 50 {
		t.Fatalf("album page = %+v", albumPage)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/artists?limit=999", nil, nil)
	var artistPage Paginated[ArtistSummary]
	if err := json.Unmarshal(rec.Body.Bytes(), &artistPage); err != nil {
		t.Fatal(err)
	}
	if artistPage.Total != 1 || len(artistPage.Items) != 1 || artistPage.Limit != 200 {
		t.Fatalf("artist page = %+v", artistPage)
	}
	if artistPage.Items[0].ID != "ar-1" || !artistPage.Items[0].Starred || artistPage.Items[0].StarredAt == nil {
		t.Fatalf("artist item = %+v", artistPage.Items[0])
	}

	// Unstar is idempotent and removes the item from lists.
	for i := 0; i < 2; i++ {
		rec = env.request(t, http.MethodDelete, "/api/v1/favorites/songs/so-1", nil, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE #%d status = %d body=%s", i, rec.Code, rec.Body.String())
		}
	}
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/songs", nil, nil)
	songPage = Paginated[Song]{}
	if err := json.Unmarshal(rec.Body.Bytes(), &songPage); err != nil {
		t.Fatal(err)
	}
	if songPage.Total != 2 || len(songPage.Items) != 2 {
		t.Fatalf("songs after unstar = %+v", songPage)
	}
	for _, song := range songPage.Items {
		if song.ID == "so-1" {
			t.Fatalf("so-1 still listed after unstar: %+v", song)
		}
	}
	for _, path := range []string{
		"/api/v1/favorites/albums/al-1",
		"/api/v1/favorites/artists/ar-1",
	} {
		if rec := env.request(t, http.MethodDelete, path, nil, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	rec = env.request(t, http.MethodGet, "/api/v1/favorites", nil, nil)
	summary = decodeFavoriteSummary(t, rec.Body.Bytes())
	if summary.Songs.Total != 2 || summary.Albums.Total != 0 || summary.Artists.Total != 0 {
		t.Fatalf("summary after unstar = %+v", summary)
	}
}

func TestFavoritesErrorsAndAuth(t *testing.T) {
	env := newTestEnv(t)

	// Unauthenticated requests are rejected with 401 invalid_token.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/favorites"},
		{http.MethodGet, "/api/v1/favorites/songs"},
		{http.MethodPut, "/api/v1/favorites/songs/so-1"},
		{http.MethodDelete, "/api/v1/favorites/songs/so-1"},
	} {
		rec := env.requestNoAuth(t, tc.method, tc.path, nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s unauth status = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		errBody := env.decodeError(t, rec)
		if errBody.Code != CodeInvalidToken {
			t.Fatalf("%s %s error code = %q", tc.method, tc.path, errBody.Code)
		}
	}

	// Invalid type is 422 validation_failed.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/favorites/playlists"},
		{http.MethodPut, "/api/v1/favorites/playlists/pl-1"},
		{http.MethodDelete, "/api/v1/favorites/tracks/so-1"},
	} {
		rec := env.request(t, tc.method, tc.path, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s %s invalid type status = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if eb := env.decodeError(t, rec); eb.Code != CodeValidationFailed {
			t.Fatalf("%s %s error code = %q", tc.method, tc.path, eb.Code)
		}
	}

	// Unknown ids are 404 not_found for both star and unstar.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/api/v1/favorites/songs/so-unknown"},
		{http.MethodDelete, "/api/v1/favorites/songs/so-unknown"},
		{http.MethodPut, "/api/v1/favorites/albums/al-unknown"},
		{http.MethodDelete, "/api/v1/favorites/artists/ar-unknown"},
	} {
		rec := env.request(t, tc.method, tc.path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s unknown id status = %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if eb := env.decodeError(t, rec); eb.Code != CodeNotFound {
			t.Fatalf("%s %s error code = %q", tc.method, tc.path, eb.Code)
		}
	}
}

func TestFavoritesStarOwnAnnotation(t *testing.T) {
	env := newTestEnv(t)
	if err := env.store.SetStar(t.Context(), env.user.ID, "track", "so-1", true); err != nil {
		t.Fatalf("SetStar: %v", err)
	}
	rec := env.request(t, http.MethodPut, "/api/v1/favorites/songs/so-1", nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("v1 star status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/songs", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", rec.Code, rec.Body.String())
	}
	var page Paginated[Song]
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "so-1" || !page.Items[0].Starred {
		t.Fatalf("v1 favorites = %+v", page)
	}
	if rec := env.request(t, http.MethodDelete, "/api/v1/favorites/songs/so-1", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("v1 unstar status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/favorites/songs", nil, nil)
	page = Paginated[Song]{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("v1 favorites after unstar = %+v", page)
	}
}

func TestFavoritesRouteRegistry(t *testing.T) {
	want := map[string]bool{
		"GET /api/v1/favorites":                false,
		"GET /api/v1/favorites/{type}":         false,
		"PUT /api/v1/favorites/{type}/{id}":    false,
		"DELETE /api/v1/favorites/{type}/{id}": false,
	}
	for _, spec := range AllRoutes() {
		key := spec.Method + " " + spec.Pattern
		if _, ok := want[key]; !ok {
			continue
		}
		want[key] = true
		if spec.Handler == nil || spec.Auth != AuthUser || spec.Tag != TagFavorites ||
			spec.Summary == "" || len(spec.ResponseTypes) == 0 {
			t.Fatalf("incomplete favorites route %s: %+v", key, spec)
		}
	}
	for key, found := range want {
		if !found {
			t.Fatalf("missing favorites route %s", key)
		}
	}
	// Every favorites route spec mentions the documented status codes.
	specs := map[string]RouteSpec{}
	for _, spec := range AllRoutes() {
		if spec.Tag == TagFavorites {
			specs[spec.Method+" "+spec.Pattern] = spec
		}
	}
	hasStatus := func(spec RouteSpec, status int) bool {
		for _, r := range spec.ResponseTypes {
			if r.Status == status {
				return true
			}
		}
		return false
	}
	for key, spec := range specs {
		if !hasStatus(spec, http.StatusUnauthorized) || !hasStatus(spec, http.StatusForbidden) {
			t.Fatalf("%s missing auth response metadata: %+v", key, spec.ResponseTypes)
		}
		if strings.HasPrefix(spec.Method, "PUT") || strings.HasPrefix(spec.Method, "DELETE") {
			if !hasStatus(spec, http.StatusNoContent) || !hasStatus(spec, http.StatusNotFound) ||
				!hasStatus(spec, http.StatusUnprocessableEntity) {
				t.Fatalf("%s missing mutation response metadata: %+v", key, spec.ResponseTypes)
			}
		}
	}
}

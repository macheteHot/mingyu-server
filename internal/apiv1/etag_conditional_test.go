package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func etagTestRequest(t *testing.T, env *testEnv, token, method, path string, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	h := http.Header{}
	for key, vals := range headers {
		for _, v := range vals {
			h.Add(key, v)
		}
	}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return env.request(t, method, path, nil, h)
}

func etagTestFirst(t *testing.T, env *testEnv, token, path string) string {
	t.Helper()
	rec := etagTestRequest(t, env, token, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d body=%s", path, rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("GET %s ETag = %q", path, etag)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("GET %s Cache-Control = %q", path, got)
	}
	if got := rec.Header().Get("Vary"); got != "Authorization" {
		t.Fatalf("GET %s Vary = %q", path, got)
	}
	return etag
}

func etagTestAssertConditional(t *testing.T, env *testEnv, token, path string) string {
	t.Helper()
	etag := etagTestFirst(t, env, token, path)

	notModified := etagTestRequest(t, env, token, http.MethodGet, path,
		http.Header{"If-None-Match": {etag}})
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("GET %s If-None-Match status = %d body=%s", path, notModified.Code, notModified.Body.String())
	}
	if notModified.Body.Len() != 0 {
		t.Fatalf("GET %s 304 body = %q", path, notModified.Body.String())
	}
	if notModified.Header().Get("ETag") != etag {
		t.Fatalf("GET %s 304 ETag = %q want %q", path, notModified.Header().Get("ETag"), etag)
	}
	if got := notModified.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("GET %s 304 Cache-Control = %q", path, got)
	}
	if got := notModified.Header().Get("Vary"); got != "Authorization" {
		t.Fatalf("GET %s 304 Vary = %q", path, got)
	}

	weak := etagTestRequest(t, env, token, http.MethodGet, path,
		http.Header{"If-None-Match": {`"other", W/` + etag}})
	if weak.Code != http.StatusNotModified {
		t.Fatalf("GET %s weak/multi If-None-Match status = %d", path, weak.Code)
	}
	return etag
}

func etagTestExpectChanged(t *testing.T, env *testEnv, token, path, oldETag string) string {
	t.Helper()
	rec := etagTestRequest(t, env, token, http.MethodGet, path,
		http.Header{"If-None-Match": {oldETag}})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s after change status = %d body=%s", path, rec.Code, rec.Body.String())
	}
	newETag := rec.Header().Get("ETag")
	if newETag == "" || newETag == oldETag {
		t.Fatalf("GET %s ETag did not change: old=%q new=%q", path, oldETag, newETag)
	}
	return newETag
}

func TestConditionalETagAllTargetRoutes(t *testing.T) {
	env := newTestEnv(t)
	_, bobToken := playlistTestUserToken(t, env, "etag-bob")
	paths := []string{
		"/api/v1/playlists",
		"/api/v1/favorites",
		"/api/v1/favorites/songs",
		"/api/v1/favorites/albums",
		"/api/v1/favorites/artists",
		"/api/v1/albums",
		"/api/v1/albums/al-1",
		"/api/v1/artists",
		"/api/v1/artists/ar-1",
		"/api/v1/songs",
		"/api/v1/songs/so-1",
		"/api/v1/smart-playlists",
		"/api/v1/artists/ar-1/top-songs",
		"/api/v1/songs/so-1/similar",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			aliceETag := etagTestAssertConditional(t, env, env.token, path)

			// Another user must not validate against Alice's ETag.
			bobRec := etagTestRequest(t, env, bobToken, http.MethodGet, path,
				http.Header{"If-None-Match": {aliceETag}})
			if bobRec.Code != http.StatusOK {
				t.Fatalf("bob GET %s with alice ETag status = %d body=%s", path, bobRec.Code, bobRec.Body.String())
			}
			bobETag := bobRec.Header().Get("ETag")
			if bobETag == "" || bobETag == aliceETag {
				t.Fatalf("bob GET %s ETag = %q alice=%q", path, bobETag, aliceETag)
			}
			bobNotModified := etagTestRequest(t, env, bobToken, http.MethodGet, path,
				http.Header{"If-None-Match": {bobETag}})
			if bobNotModified.Code != http.StatusNotModified || bobNotModified.Body.Len() != 0 {
				t.Fatalf("bob GET %s conditional status = %d body=%q", path, bobNotModified.Code, bobNotModified.Body.String())
			}
		})
	}
}

func TestConditionalETagQueryAndPathVariants(t *testing.T) {
	env := newTestEnv(t)
	for _, path := range []string{"/api/v1/favorites/songs/so-1", "/api/v1/favorites/songs/so-2"} {
		if rec := env.request(t, http.MethodPut, path, nil, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	cases := []struct {
		name  string
		pathA string
		pathB string
	}{
		{"playlists limit", "/api/v1/playlists?limit=1", "/api/v1/playlists?limit=2"},
		{"favorites list pagination", "/api/v1/favorites/songs?limit=1&offset=0", "/api/v1/favorites/songs?limit=1&offset=1"},
		{"favorites type path", "/api/v1/favorites/songs", "/api/v1/favorites/albums"},
		{"albums sort", "/api/v1/albums?sort=title", "/api/v1/albums?sort=year"},
		{"albums filter", "/api/v1/albums?genre=Rock", "/api/v1/albums?genre=Jazz"},
		{"albums detail id", "/api/v1/albums/al-1", "/api/v1/albums/al-2"},
		{"artists sort", "/api/v1/artists?sort=name", "/api/v1/artists?sort=recent"},
		{"artists detail limits", "/api/v1/artists/ar-1?albumLimit=1", "/api/v1/artists/ar-1?topSongLimit=1"},
		{"artists detail id", "/api/v1/artists/ar-1", "/api/v1/artists/ar-2"},
		{"songs sort", "/api/v1/songs?sort=title", "/api/v1/songs?sort=duration"},
		{"songs filter", "/api/v1/songs?artistId=ar-1", "/api/v1/songs?artistId=ar-2"},
		{"songs detail id", "/api/v1/songs/so-1", "/api/v1/songs/so-2"},
		{"top songs limit", "/api/v1/artists/ar-1/top-songs?limit=1", "/api/v1/artists/ar-1/top-songs?limit=2"},
		{"similar limit", "/api/v1/songs/so-1/similar?limit=1", "/api/v1/songs/so-1/similar?limit=2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			etagA := etagTestFirst(t, env, env.token, tc.pathA)
			recB := etagTestRequest(t, env, env.token, http.MethodGet, tc.pathB,
				http.Header{"If-None-Match": {etagA}})
			if recB.Code != http.StatusOK {
				t.Fatalf("GET %s with %s ETag status = %d body=%s", tc.pathB, tc.pathA, recB.Code, recB.Body.String())
			}
			etagB := recB.Header().Get("ETag")
			if etagB == "" || etagB == etagA {
				t.Fatalf("ETags must differ for %s vs %s: a=%q b=%q", tc.pathA, tc.pathB, etagA, etagB)
			}
		})
	}
}

func TestConditionalETagSkipsErrors(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		path   string
		status int
	}{
		{"/api/v1/albums/al-missing", http.StatusNotFound},
		{"/api/v1/artists/ar-missing", http.StatusNotFound},
		{"/api/v1/artists/ar-missing/top-songs", http.StatusNotFound},
		{"/api/v1/songs/so-missing", http.StatusNotFound},
		{"/api/v1/songs/so-missing/similar", http.StatusNotFound},
		{"/api/v1/favorites/playlists", http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		rec := env.request(t, http.MethodGet, tc.path, nil, nil)
		if rec.Code != tc.status {
			t.Fatalf("GET %s status = %d want %d body=%s", tc.path, rec.Code, tc.status, rec.Body.String())
		}
		if etag := rec.Header().Get("ETag"); etag != "" {
			t.Fatalf("GET %s error ETag = %q", tc.path, etag)
		}
	}
}

func TestConditionalETagPlaylistListChanges(t *testing.T) {
	env := newTestEnv(t)
	path := "/api/v1/playlists"
	etag := etagTestAssertConditional(t, env, env.token, path)

	// Creating a playlist changes the list.
	rec := env.request(t, http.MethodPost, path, CreatePlaylistRequest{Name: "Second", SongIDs: []string{"so-3"}}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create playlist status = %d body=%s", rec.Code, rec.Body.String())
	}
	etag = etagTestExpectChanged(t, env, env.token, path, etag)

	// Renaming a playlist changes the list.
	name := "Renamed Playlist"
	rec = env.request(t, http.MethodPatch, path+"/"+env.playlistID, UpdatePlaylistRequest{Name: &name}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename playlist status = %d body=%s", rec.Code, rec.Body.String())
	}
	etag = etagTestExpectChanged(t, env, env.token, path, etag)

	// Adding an entry changes the list.
	rec = env.request(t, http.MethodPost, path+"/"+env.playlistID+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-3"}, Position: "bottom"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("add entry status = %d body=%s", rec.Code, rec.Body.String())
	}
	etag = etagTestExpectChanged(t, env, env.token, path, etag)

	// Reordering entries changes the list.
	detail := playlistTestDecodeDetail(t, rec)
	entryIDs := make([]string, 0, len(detail.Entries))
	for i := len(detail.Entries) - 1; i >= 0; i-- {
		entryIDs = append(entryIDs, detail.Entries[i].ID)
	}
	rec = env.request(t, http.MethodPut, path+"/"+env.playlistID+"/entries/order",
		ReorderPlaylistEntriesRequest{EntryIDs: entryIDs}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reorder entries status = %d body=%s", rec.Code, rec.Body.String())
	}
	etag = etagTestExpectChanged(t, env, env.token, path, etag)

	// Removing an entry changes the list.
	detail = playlistTestDecodeDetail(t, rec)
	rec = env.request(t, http.MethodDelete, path+"/"+env.playlistID+"/entries/"+detail.Entries[0].ID, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove entry status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = etagTestExpectChanged(t, env, env.token, path, etag)
}

func TestConditionalETagFavoriteChanges(t *testing.T) {
	env := newTestEnv(t)
	summaryPath := "/api/v1/favorites"
	listPath := "/api/v1/favorites/songs"
	summaryETag := etagTestAssertConditional(t, env, env.token, summaryPath)
	listETag := etagTestAssertConditional(t, env, env.token, listPath)

	if rec := env.request(t, http.MethodPut, "/api/v1/favorites/songs/so-1", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("star song status = %d body=%s", rec.Code, rec.Body.String())
	}
	summaryETag = etagTestExpectChanged(t, env, env.token, summaryPath, summaryETag)
	listETag = etagTestExpectChanged(t, env, env.token, listPath, listETag)

	if rec := env.request(t, http.MethodPut, "/api/v1/favorites/albums/al-1", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("star album status = %d body=%s", rec.Code, rec.Body.String())
	}
	summaryETag = etagTestExpectChanged(t, env, env.token, summaryPath, summaryETag)

	if rec := env.request(t, http.MethodDelete, "/api/v1/favorites/songs/so-1", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("unstar song status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = etagTestExpectChanged(t, env, env.token, summaryPath, summaryETag)
	_ = etagTestExpectChanged(t, env, env.token, listPath, listETag)
}

func TestConditionalETagLibraryMetadataChanges(t *testing.T) {
	t.Run("album", func(t *testing.T) {
		env := newTestEnv(t)
		listETag := etagTestAssertConditional(t, env, env.token, "/api/v1/albums")
		detailETag := etagTestAssertConditional(t, env, env.token, "/api/v1/albums/al-1")

		if err := env.store.UpsertAlbum(t.Context(), store.Album{
			ID: "al-1", Name: "Album One Renamed", ArtistID: "ar-1", CoverArtID: "al-1", Year: 2020,
		}); err != nil {
			t.Fatalf("update album: %v", err)
		}
		etagTestExpectChanged(t, env, env.token, "/api/v1/albums", listETag)
		etagTestExpectChanged(t, env, env.token, "/api/v1/albums/al-1", detailETag)
	})

	t.Run("artist", func(t *testing.T) {
		env := newTestEnv(t)
		listETag := etagTestAssertConditional(t, env, env.token, "/api/v1/artists")
		detailETag := etagTestAssertConditional(t, env, env.token, "/api/v1/artists/ar-1")

		if err := env.store.UpsertArtist(t.Context(), store.Artist{
			ID: "ar-1", Name: "Artist One Renamed", SortName: "Artist One Renamed",
		}); err != nil {
			t.Fatalf("update artist: %v", err)
		}
		etagTestExpectChanged(t, env, env.token, "/api/v1/artists", listETag)
		etagTestExpectChanged(t, env, env.token, "/api/v1/artists/ar-1", detailETag)
	})

	t.Run("song", func(t *testing.T) {
		env := newTestEnv(t)
		listETag := etagTestAssertConditional(t, env, env.token, "/api/v1/songs")
		detailETag := etagTestAssertConditional(t, env, env.token, "/api/v1/songs/so-1")

		track, err := env.store.Track(t.Context(), "so-1")
		if err != nil {
			t.Fatalf("load track: %v", err)
		}
		if _, err := env.store.SaveTrackMetadata(t.Context(), track.ID, store.TrackMetadata{
			Title: "Song One Renamed", Artist: track.ArtistName, Album: track.AlbumName, Year: track.Year,
		}, true, true); err != nil {
			t.Fatalf("update track: %v", err)
		}
		etagTestExpectChanged(t, env, env.token, "/api/v1/songs", listETag)
		etagTestExpectChanged(t, env, env.token, "/api/v1/songs/so-1", detailETag)
	})
}

func TestConditionalETagSmartPlaylistChanges(t *testing.T) {
	env := newTestEnv(t)
	path := "/api/v1/smart-playlists"
	etag := etagTestAssertConditional(t, env, env.token, path)

	rec := env.request(t, http.MethodPost, path,
		CreateSmartPlaylistRequest{Name: "Rock", Rules: "artist=ar-1"}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create smart playlist status = %d body=%s", rec.Code, rec.Body.String())
	}
	etag = etagTestExpectChanged(t, env, env.token, path, etag)

	var created SmartPlaylistDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode smart playlist: %v", err)
	}
	rec = env.request(t, http.MethodDelete, path+"/"+created.ID, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete smart playlist status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = etagTestExpectChanged(t, env, env.token, path, etag)
}

func TestConditionalETagRouteSpecsDocument304(t *testing.T) {
	targets := map[string]bool{
		"GET /api/v1/playlists":              true,
		"GET /api/v1/playlists/{id}":         true,
		"GET /api/v1/favorites":              true,
		"GET /api/v1/favorites/{type}":       true,
		"GET /api/v1/albums":                 true,
		"GET /api/v1/albums/{id}":            true,
		"GET /api/v1/artists":                true,
		"GET /api/v1/artists/{id}":           true,
		"GET /api/v1/artists/{id}/top-songs": true,
		"GET /api/v1/songs":                  true,
		"GET /api/v1/songs/{id}":             true,
		"GET /api/v1/songs/{id}/similar":     true,
		"GET /api/v1/smart-playlists":        true,
	}
	found := map[string]bool{}
	for _, spec := range AllRoutes() {
		key := spec.Method + " " + spec.Pattern
		if !targets[key] {
			continue
		}
		found[key] = true
		if !strings.Contains(spec.Description, "Supports ETag and If-None-Match (304)") {
			t.Fatalf("%s description missing ETag note: %q", key, spec.Description)
		}
		has304 := false
		for _, resp := range spec.ResponseTypes {
			if resp.Status == http.StatusNotModified && resp.Type == nil {
				has304 = true
			}
		}
		if !has304 {
			t.Fatalf("%s missing 304 response definition", key)
		}
	}
	for key := range targets {
		if !found[key] {
			t.Fatalf("route %s not registered", key)
		}
	}
}

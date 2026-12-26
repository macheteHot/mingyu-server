package apiv1

import (
	"net/http"
	"testing"
)

func homeAlbumByID(list []Album, id string) (Album, bool) {
	for _, a := range list {
		if a.ID == id {
			return a, true
		}
	}
	return Album{}, false
}

func homeSongByID(list []Song, id string) (Song, bool) {
	for _, s := range list {
		if s.ID == id {
			return s, true
		}
	}
	return Song{}, false
}

func TestHomeAggregateAndConditionalRequests(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/home", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if vary := rec.Header().Get("Vary"); vary != "Authorization" {
		t.Fatalf("Vary = %q", vary)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}

	home := libDecode[HomeResponse](t, rec)
	if len(home.Albums.Newest) != 2 || len(home.Albums.Random) != 2 ||
		len(home.Albums.Recent) != 0 || len(home.Albums.Frequent) != 0 {
		t.Fatalf("albums = %+v", home.Albums)
	}
	if home.Albums.Recent == nil || home.Albums.Frequent == nil {
		t.Fatal("empty album rails must encode as [] not null")
	}
	if len(home.Playlists) != 1 || home.Playlists[0].ID != env.playlistID ||
		home.Playlists[0].SongCount != 2 {
		t.Fatalf("playlists = %+v", home.Playlists)
	}
	if len(home.RecommendedSongs) != 3 {
		t.Fatalf("recommendedSongs = %+v", home.RecommendedSongs)
	}
	stationKinds := map[string]bool{}
	for _, st := range home.Radio.Stations {
		stationKinds[st.ID] = true
	}
	for _, id := range []string{"fm", "random", "genre:Rock", "genre:Jazz"} {
		if !stationKinds[id] {
			t.Fatalf("missing radio station %q in %+v", id, home.Radio.Stations)
		}
	}
	if len(home.Genres) != 2 {
		t.Fatalf("genres = %+v", home.Genres)
	}
	if home.Genres[0].Name != "Rock" || home.Genres[0].SongCount != 2 || home.Genres[0].AlbumCount != 1 ||
		home.Genres[0].CoverArt != env.coverRef("al-1") {
		t.Fatalf("genres[0] = %+v", home.Genres[0])
	}
	if home.Genres[1].Name != "Jazz" || home.Genres[1].SongCount != 1 ||
		home.Genres[1].CoverArt != env.coverRef("al-2") {
		t.Fatalf("genres[1] = %+v", home.Genres[1])
	}

	// Matching If-None-Match returns an empty 304 with the same ETag.
	rec = env.request(t, http.MethodGet, "/api/v1/home", nil, http.Header{"If-None-Match": {etag}})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != etag {
		t.Fatalf("304 ETag = %q want %q", got, etag)
	}

	// refresh=1 bypasses the cache, regenerates random blocks and rotates ETag.
	rec = env.request(t, http.MethodGet, "/api/v1/home?refresh=1", nil, http.Header{"If-None-Match": {etag}})
	libRequireStatus(t, rec, http.StatusOK)
	refreshedETag := rec.Header().Get("ETag")
	if refreshedETag == "" || refreshedETag == etag {
		t.Fatalf("refreshed ETag = %q old=%q", refreshedETag, etag)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/home", nil, http.Header{"If-None-Match": {refreshedETag}})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("refreshed conditional status = %d", rec.Code)
	}

	// Limit parameters trim each section and participate in the ETag.
	rec = env.request(t, http.MethodGet,
		"/api/v1/home?albumLimit=1&songLimit=1&playlistLimit=1&genreLimit=1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	limitedETag := rec.Header().Get("ETag")
	if limitedETag == refreshedETag {
		t.Fatal("limit changes must change ETag")
	}
	limited := libDecode[HomeResponse](t, rec)
	if len(limited.Albums.Newest) != 1 || len(limited.Albums.Random) != 1 ||
		len(limited.RecommendedSongs) != 1 || len(limited.Playlists) != 1 || len(limited.Genres) != 1 {
		t.Fatalf("limited home = %+v", limited)
	}
}

func TestHomeStarredStateAndCacheInvalidation(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/home", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	beforeETag := rec.Header().Get("ETag")

	for _, path := range []string{"/api/v1/favorites/songs/so-1", "/api/v1/favorites/albums/al-1"} {
		if r := env.request(t, http.MethodPut, path, nil, nil); r.Code != http.StatusNoContent {
			t.Fatalf("PUT %s = %d %s", path, r.Code, r.Body.String())
		}
	}

	rec = env.request(t, http.MethodGet, "/api/v1/home", nil, http.Header{"If-None-Match": {beforeETag}})
	libRequireStatus(t, rec, http.StatusOK)
	afterStarETag := rec.Header().Get("ETag")
	if afterStarETag == beforeETag {
		t.Fatal("starring must change home ETag")
	}
	home := libDecode[HomeResponse](t, rec)
	album, ok := homeAlbumByID(home.Albums.Newest, "al-1")
	if !ok || !album.Starred || album.StarredAt == nil {
		t.Fatalf("starred album = %+v ok=%v", album, ok)
	}
	song, ok := homeSongByID(home.RecommendedSongs, "so-1")
	if !ok || !song.Starred || song.StarredAt == nil {
		t.Fatalf("starred song = %+v ok=%v", song, ok)
	}

	// Playlist mutations invalidate the cached snapshot without refresh=1.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists",
		CreatePlaylistRequest{Name: "Second", SongIDs: []string{"so-3"}}, nil)
	libRequireStatus(t, rec, http.StatusCreated)
	rec = env.request(t, http.MethodGet, "/api/v1/home", nil, http.Header{"If-None-Match": {afterStarETag}})
	libRequireStatus(t, rec, http.StatusOK)
	if rec.Header().Get("ETag") == afterStarETag {
		t.Fatal("playlist creation must change home ETag")
	}
	home = libDecode[HomeResponse](t, rec)
	if len(home.Playlists) != 2 {
		t.Fatalf("playlists after create = %+v", home.Playlists)
	}
}

func TestHomeRequiresAuth(t *testing.T) {
	env := newTestEnv(t)
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/home", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth home status = %d %s", rec.Code, rec.Body.String())
	}
}

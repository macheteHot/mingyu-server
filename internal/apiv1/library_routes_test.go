package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func libDecode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %T body %q: %v", out, rec.Body.String(), err)
	}
	return out
}

func libRequireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d body=%s", rec.Code, want, rec.Body.String())
	}
}

func TestLibraryRoutesUnauthenticated(t *testing.T) {
	env := newTestEnv(t)
	paths := []string{
		"/api/v1/artists",
		"/api/v1/artists/ar-1",
		"/api/v1/artists/ar-1/top-songs",
		"/api/v1/albums",
		"/api/v1/albums/al-1",
		"/api/v1/songs",
		"/api/v1/songs/so-1",
		"/api/v1/songs/random",
		"/api/v1/songs/so-1/similar",
		"/api/v1/genres",
	}
	for _, path := range paths {
		rec := env.requestNoAuth(t, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
		if err := env.decodeError(t, rec); err.Code != CodeInvalidToken {
			t.Fatalf("%s error code = %q", path, err.Code)
		}
	}
}

func TestLibraryArtistsListAndIndex(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/artists", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	list := libDecode[ArtistList](t, rec)
	if list.Total != 2 || len(list.Items) != 2 || list.Offset != 0 || list.Limit != 50 {
		t.Fatalf("artist list = %+v", list)
	}
	if list.Items[0].ID != "ar-1" || list.Items[0].Name != "Artist One" ||
		list.Items[0].Initial != "A" || list.Items[0].CoverArt != "" ||
		list.Items[0].AlbumCount != 1 || list.Items[0].SongCount != 2 || list.Items[0].Starred {
		t.Fatalf("first artist = %+v", list.Items[0])
	}
	if list.Items[1].ID != "ar-2" || list.Items[1].AlbumCount != 1 || list.Items[1].SongCount != 1 {
		t.Fatalf("second artist = %+v", list.Items[1])
	}
	if len(list.Index) != 1 || list.Index[0] != (ArtistIndex{Initial: "A", Count: 2}) {
		t.Fatalf("index = %+v", list.Index)
	}

	// Pagination keeps the full-library index.
	rec = env.request(t, http.MethodGet, "/api/v1/artists?offset=1&limit=1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	page := libDecode[ArtistList](t, rec)
	if page.Total != 2 || page.Offset != 1 || page.Limit != 1 || len(page.Items) != 1 || page.Items[0].ID != "ar-2" {
		t.Fatalf("artist page = %+v", page)
	}
	if len(page.Index) != 1 || page.Index[0] != (ArtistIndex{Initial: "A", Count: 2}) {
		t.Fatalf("page index = %+v", page.Index)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/artists?sort=name", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[ArtistList](t, rec); len(got.Items) != 2 || got.Items[0].ID != "ar-1" {
		t.Fatalf("name sort = %+v", got)
	}

	// Frequent ordering follows recorded plays.
	if err := env.store.RecordPlay(t.Context(), env.user.ID, "so-3", time.Now()); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/artists?sort=frequent", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[ArtistList](t, rec); len(got.Items) != 2 || got.Items[0].ID != "ar-2" {
		t.Fatalf("frequent sort = %+v", got)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/artists?sort=recent", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[ArtistList](t, rec); len(got.Items) != 2 {
		t.Fatalf("recent sort = %+v", got)
	}
}

func TestLibraryArtistsInvalidSortAndLimitCap(t *testing.T) {
	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/v1/artists?sort=bogus", nil, nil)
	libRequireStatus(t, rec, http.StatusUnprocessableEntity)
	if err := env.decodeError(t, rec); err.Code != CodeValidationFailed {
		t.Fatalf("invalid sort error code = %q", err.Code)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/artists?limit=9999", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[ArtistList](t, rec); got.Limit != 200 {
		t.Fatalf("capped limit = %d", got.Limit)
	}
}

func TestLibraryArtistDetailAndTopSongs(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/artists/ar-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	detail := libDecode[ArtistDetail](t, rec)
	if detail.Artist.ID != "ar-1" || detail.Artist.Name != "Artist One" ||
		detail.Artist.AlbumCount != 1 || detail.Artist.SongCount != 2 {
		t.Fatalf("detail artist = %+v", detail.Artist)
	}
	if len(detail.Albums) != 1 || detail.Albums[0].ID != "al-1" || detail.Albums[0].SongCount != 2 {
		t.Fatalf("detail albums = %+v", detail.Albums)
	}
	if len(detail.TopSongs) != 2 || detail.TopSongs[0].ID != "so-1" || detail.TopSongs[1].ID != "so-2" {
		t.Fatalf("detail top songs = %+v", detail.TopSongs)
	}
	if detail.SimilarArtists == nil || len(detail.SimilarArtists) != 0 {
		t.Fatalf("detail similar artists = %+v", detail.SimilarArtists)
	}

	// Add a Rock track under artist two so similar-artist matching has data.
	libs, err := env.store.Libraries(t.Context())
	if err != nil || len(libs) == 0 {
		t.Fatalf("libraries = %v err=%v", libs, err)
	}
	if trackID, err := env.store.UpsertTrack(t.Context(), store.Track{
		ID: "so-4", LibraryID: int(libs[0].ID), ArtistID: "ar-2", AlbumID: "al-2",
		Title: "Song Four", SortTitle: "Song Four", TrackNo: 2, DiscNo: 1,
		Year: 2021, Genre: "Rock", Duration: 190, Suffix: "m4a",
		ContentType: "audio/mp4", DownloadState: "done", FilePath: "Artist Two/Album Two/02 Song Four.m4a",
	}); err != nil {
		t.Fatal(err)
	} else if err := env.store.SetTrackLocked(t.Context(), trackID, true); err != nil {
		t.Fatal(err)
	}
	if err := env.store.RefreshAlbumStats(t.Context()); err != nil {
		t.Fatal(err)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/artists/ar-1?albumLimit=1&topSongLimit=1&similarLimit=5", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	detail = libDecode[ArtistDetail](t, rec)
	if len(detail.Albums) != 1 || len(detail.TopSongs) != 1 || detail.TopSongs[0].ID != "so-1" {
		t.Fatalf("limited detail = %+v", detail)
	}
	if len(detail.SimilarArtists) != 1 {
		t.Fatalf("similar artists = %+v", detail.SimilarArtists)
	}
	sim := detail.SimilarArtists[0]
	if sim.ID != "ar-2" || sim.Name != "Artist Two" || sim.AlbumCount != 1 ||
		sim.SongCount != 2 || sim.Initial != "A" {
		t.Fatalf("similar artist = %+v", sim)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/artists/ar-missing", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
	if err := env.decodeError(t, rec); err.Code != CodeNotFound {
		t.Fatalf("missing artist error = %q", err.Code)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/artists/ar-1/top-songs?limit=1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	top := libDecode[ItemsTotal[Song]](t, rec)
	if top.Total != 1 || len(top.Items) != 1 || top.Items[0].ID != "so-1" {
		t.Fatalf("top songs = %+v", top)
	}
	// Play counts reorder top songs.
	if err := env.store.RecordPlay(t.Context(), env.user.ID, "so-2", time.Now()); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/artists/ar-1/top-songs", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	top = libDecode[ItemsTotal[Song]](t, rec)
	if top.Total != 2 || top.Items[0].ID != "so-2" || top.Items[0].PlayCount != 1 {
		t.Fatalf("top songs after play = %+v", top)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/artists/ar-missing/top-songs", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
}

func TestLibraryAlbumsFiltersSortAndPagination(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/albums?sort=title", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got := libDecode[Paginated[Album]](t, rec)
	if got.Total != 2 || len(got.Items) != 2 || got.Offset != 0 || got.Limit != 50 {
		t.Fatalf("albums = %+v", got)
	}
	if got.Items[0].ID != "al-1" || got.Items[0].Artist != "Artist One" ||
		got.Items[0].SongCount != 2 || got.Items[0].CoverArt != env.coverRef("al-1") {
		t.Fatalf("first album = %+v", got.Items[0])
	}
	if got.Items[1].ID != "al-2" {
		t.Fatalf("second album = %+v", got.Items[1])
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums?sort=year", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[Paginated[Album]](t, rec)
	if len(got.Items) != 2 || got.Items[0].ID != "al-2" || got.Items[1].ID != "al-1" {
		t.Fatalf("year sort = %+v", got)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums?sort=year&limit=1&offset=1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[Paginated[Album]](t, rec)
	if got.Total != 2 || got.Offset != 1 || got.Limit != 1 || len(got.Items) != 1 || got.Items[0].ID != "al-1" {
		t.Fatalf("album page = %+v", got)
	}

	filterCases := []struct {
		name string
		path string
		want []string
	}{
		{"genre rock", "/api/v1/albums?genre=Rock", []string{"al-1"}},
		{"genre jazz", "/api/v1/albums?genre=Jazz", []string{"al-2"}},
		{"artist", "/api/v1/albums?artistId=ar-2", []string{"al-2"}},
		{"from year", "/api/v1/albums?fromYear=2021", []string{"al-2"}},
		{"to year", "/api/v1/albums?toYear=2020", []string{"al-1"}},
		{"year range", "/api/v1/albums?fromYear=2021&toYear=2021&artistId=ar-1", []string{}},
		{"combined", "/api/v1/albums?genre=Rock&artistId=ar-1&fromYear=2020&toYear=2020", []string{"al-1"}},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(t, http.MethodGet, tc.path, nil, nil)
			libRequireStatus(t, rec, http.StatusOK)
			got := libDecode[Paginated[Album]](t, rec)
			if got.Total != len(tc.want) || len(got.Items) != len(tc.want) {
				t.Fatalf("got = %+v, want %v", got, tc.want)
			}
			for i, wantID := range tc.want {
				if got.Items[i].ID != wantID {
					t.Fatalf("items[%d] = %s, want %s", i, got.Items[i].ID, wantID)
				}
			}
		})
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums?sort=random", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[Paginated[Album]](t, rec)
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("random = %+v", got)
	}

	// Play both albums; recent/frequent must respect the caller's annotations.
	if err := env.store.RecordPlay(t.Context(), env.user.ID, "so-2", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := env.store.RecordPlay(t.Context(), env.user.ID, "so-3", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, sortBy := range []string{"recent", "frequent"} {
		rec = env.request(t, http.MethodGet, "/api/v1/albums?sort="+sortBy, nil, nil)
		libRequireStatus(t, rec, http.StatusOK)
		got = libDecode[Paginated[Album]](t, rec)
		if got.Total != 2 || len(got.Items) != 2 || got.Items[0].ID != "al-2" {
			t.Fatalf("%s sort = %+v", sortBy, got)
		}
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums?sort=bogus", nil, nil)
	libRequireStatus(t, rec, http.StatusUnprocessableEntity)
	if err := env.decodeError(t, rec); err.Code != CodeValidationFailed {
		t.Fatalf("invalid album sort error = %q", err.Code)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums?limit=500", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[Paginated[Album]](t, rec); got.Limit != 200 {
		t.Fatalf("album limit cap = %d", got.Limit)
	}
}

func TestLibraryAlbumDetail(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/albums/al-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	detail := libDecode[AlbumDetail](t, rec)
	if detail.Album.ID != "al-1" || detail.Album.Name != "Album One" ||
		detail.Album.ArtistID != "ar-1" || detail.Album.Artist != "Artist One" ||
		detail.Album.Year != 2020 || detail.Album.SongCount != 2 ||
		detail.Album.CoverArt != env.coverRef("al-1") || detail.Album.Starred {
		t.Fatalf("album = %+v", detail.Album)
	}
	if len(detail.Songs) != 2 || detail.Songs[0].ID != "so-1" || detail.Songs[1].ID != "so-2" {
		t.Fatalf("album songs = %+v", detail.Songs)
	}
	if detail.Songs[0].Track != 1 || detail.Songs[1].Track != 2 || detail.Songs[0].AlbumID != "al-1" {
		t.Fatalf("song ordering fields = %+v", detail.Songs)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums/al-missing", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
	if err := env.decodeError(t, rec); err.Code != CodeNotFound {
		t.Fatalf("missing album error = %q", err.Code)
	}

	// An album without any visible tracks is not part of the library.
	if err := env.store.UpsertAlbum(t.Context(), store.Album{
		ID: "al-empty", Name: "Empty Album", ArtistID: "ar-1", CoverArtID: "al-empty", Year: 2022,
	}); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/albums/al-empty", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
}

func TestLibrarySongsFiltersSortAndPagination(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/songs", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got := libDecode[Paginated[Song]](t, rec)
	if got.Total != 3 || len(got.Items) != 3 || got.Offset != 0 || got.Limit != 50 {
		t.Fatalf("songs = %+v", got)
	}
	wantTitleOrder := []string{"so-1", "so-3", "so-2"}
	for i, want := range wantTitleOrder {
		if got.Items[i].ID != want {
			t.Fatalf("title order[%d] = %s, want %s (all=%+v)", i, got.Items[i].ID, want, got.Items)
		}
	}
	first := got.Items[0]
	if first.Title != "Song One" || first.ArtistID != "ar-1" || first.Artist != "Artist One" ||
		first.AlbumID != "al-1" || first.Album != "Album One" ||
		first.Year != 2020 || first.Duration != 180 || first.Source != "local" ||
		!first.Streamable || first.Starred ||
		len(first.Genres) != 1 || first.Genres[0].Name != "Rock" {
		t.Fatalf("first song = %+v", first)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs?sort=duration", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[Paginated[Song]](t, rec)
	wantDurationOrder := []string{"so-1", "so-2", "so-3"}
	for i, want := range wantDurationOrder {
		if got.Items[i].ID != want {
			t.Fatalf("duration order = %+v", got.Items)
		}
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs?sort=year", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[Paginated[Song]](t, rec)
	if got.Items[0].ID != "so-3" || got.Items[1].ID != "so-1" || got.Items[2].ID != "so-2" {
		t.Fatalf("year order = %+v", got.Items)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs?limit=2&offset=1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[Paginated[Song]](t, rec)
	if got.Total != 3 || got.Offset != 1 || got.Limit != 2 || len(got.Items) != 2 ||
		got.Items[0].ID != "so-3" || got.Items[1].ID != "so-2" {
		t.Fatalf("song page = %+v", got)
	}

	filterCases := []struct {
		name string
		path string
		want []string
	}{
		{"genre rock", "/api/v1/songs?genre=Rock", []string{"so-1", "so-2"}},
		{"genre jazz", "/api/v1/songs?genre=Jazz", []string{"so-3"}},
		{"artist", "/api/v1/songs?artistId=ar-2", []string{"so-3"}},
		{"album", "/api/v1/songs?albumId=al-1", []string{"so-1", "so-2"}},
		{"from year", "/api/v1/songs?fromYear=2021", []string{"so-3"}},
		{"to year", "/api/v1/songs?toYear=2020", []string{"so-1", "so-2"}},
		{"combined", "/api/v1/songs?genre=Rock&artistId=ar-1&albumId=al-1&fromYear=2020&toYear=2020", []string{"so-1", "so-2"}},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(t, http.MethodGet, tc.path, nil, nil)
			libRequireStatus(t, rec, http.StatusOK)
			got := libDecode[Paginated[Song]](t, rec)
			if got.Total != len(tc.want) || len(got.Items) != len(tc.want) {
				t.Fatalf("got = %+v, want %v", got, tc.want)
			}
			for i, wantID := range tc.want {
				if got.Items[i].ID != wantID {
					t.Fatalf("items[%d] = %s, want %s", i, got.Items[i].ID, wantID)
				}
			}
		})
	}

	for _, sortBy := range []string{"artist", "album", "added"} {
		rec = env.request(t, http.MethodGet, "/api/v1/songs?sort="+sortBy, nil, nil)
		libRequireStatus(t, rec, http.StatusOK)
		if got := libDecode[Paginated[Song]](t, rec); got.Total != 3 || len(got.Items) != 3 {
			t.Fatalf("%s sort = %+v", sortBy, got)
		}
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs?sort=bogus", nil, nil)
	libRequireStatus(t, rec, http.StatusUnprocessableEntity)
	if err := env.decodeError(t, rec); err.Code != CodeValidationFailed {
		t.Fatalf("invalid song sort error = %q", err.Code)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs?limit=999", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[Paginated[Song]](t, rec); got.Limit != 200 {
		t.Fatalf("song limit cap = %d", got.Limit)
	}
}

func TestLibrarySongDetail(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	song := libDecode[Song](t, rec)
	if song.ID != "so-1" || song.Title != "Song One" || song.ArtistID != "ar-1" ||
		song.Artist != "Artist One" || song.AlbumID != "al-1" || song.Album != "Album One" ||
		song.CoverArt != env.coverRef("al-1") || song.Duration != 180 || song.Source != "local" ||
		!song.Streamable {
		t.Fatalf("song = %+v", song)
	}
	if song.LyricRequest == nil || song.LyricRequest.State != "none" || !song.LyricRequest.CanRequest {
		t.Fatalf("song lyricRequest = %+v", song.LyricRequest)
	}

	if err := env.store.RecordPlay(t.Context(), env.user.ID, "so-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	song = libDecode[Song](t, rec)
	if song.PlayCount != 1 {
		t.Fatalf("play count = %d", song.PlayCount)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-missing", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
	if err := env.decodeError(t, rec); err.Code != CodeNotFound {
		t.Fatalf("missing song error = %q", err.Code)
	}
	// Online is disabled in the test env, so an unresolved virtual ref is 404.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/ex:nonexistent", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
}

func TestLibraryRandomSongsFilters(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/songs/random?size=2", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got := libDecode[ItemsTotal[Song]](t, rec)
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("random songs = %+v", got)
	}
	seen := map[string]bool{}
	for _, s := range got.Items {
		if s.ID == "" || seen[s.ID] {
			t.Fatalf("unexpected random song %+v", got.Items)
		}
		seen[s.ID] = true
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/random?genre=Jazz", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[ItemsTotal[Song]](t, rec)
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != "so-3" {
		t.Fatalf("jazz random = %+v", got)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/random?fromYear=2021&toYear=2021", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[ItemsTotal[Song]](t, rec)
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != "so-3" {
		t.Fatalf("year random = %+v", got)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/random?size=1000", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[ItemsTotal[Song]](t, rec)
	if got.Total != 3 || len(got.Items) != 3 {
		t.Fatalf("capped random = %+v", got)
	}
	if got.Items == nil {
		t.Fatal("random items must not be nil")
	}
}

func TestLibrarySimilarSongs(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/similar?limit=10", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got := libDecode[ItemsOnly[Song]](t, rec)
	if len(got.Items) != 1 || got.Items[0].ID != "so-2" {
		t.Fatalf("similar songs = %+v", got)
	}

	// The requested song is excluded even when it is the only match.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-3/similar", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got = libDecode[ItemsOnly[Song]](t, rec)
	if got.Items == nil {
		t.Fatal("similar items must be [] not null")
	}
	if len(got.Items) != 0 {
		t.Fatalf("so-3 similar (only itself shares its genre) = %+v", got.Items)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-missing/similar", nil, nil)
	libRequireStatus(t, rec, http.StatusNotFound)
	if err := env.decodeError(t, rec); err.Code != CodeNotFound {
		t.Fatalf("missing similar error = %q", err.Code)
	}
}

func TestLibraryGenres(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/genres", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	got := libDecode[ItemsTotal[Genre]](t, rec)
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("genres = %+v", got)
	}
	if got.Items[0] != (Genre{Name: "Jazz", SongCount: 1, AlbumCount: 1}) {
		t.Fatalf("genre[0] = %+v", got.Items[0])
	}
	if got.Items[1] != (Genre{Name: "Rock", SongCount: 2, AlbumCount: 1}) {
		t.Fatalf("genre[1] = %+v", got.Items[1])
	}
}

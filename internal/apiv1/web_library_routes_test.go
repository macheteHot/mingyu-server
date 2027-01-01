package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func webLibDecode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %T body %q: %v", out, rec.Body.String(), err)
	}
	return out
}

func webLibRequireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d body=%s", rec.Code, want, rec.Body.String())
	}
}

func TestWebLibraryRoutesUnauthenticated(t *testing.T) {
	env := newTestEnv(t)
	for _, path := range []string{
		"/api/v1/library/browse",
		"/api/v1/library/browse?kind=songs",
		"/api/v1/player/queue",
		"/api/v1/player/queue?random=1",
	} {
		rec := env.requestNoAuth(t, http.MethodGet, path, nil, nil)
		webLibRequireStatus(t, rec, http.StatusUnauthorized)
		if err := env.decodeError(t, rec); err.Code != CodeInvalidToken {
			t.Fatalf("%s error code = %q", path, err.Code)
		}
	}
}

func TestWebLibraryBrowseDefaultsAndCounts(t *testing.T) {
	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/v1/library/browse", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	got := webLibDecode[BrowseResponse](t, rec)

	if got.Page != 1 || got.PerPage != 60 {
		t.Fatalf("page/perPage = %d/%d", got.Page, got.PerPage)
	}
	if got.Counts != (BrowseCounts{Artists: 2, Albums: 2, Songs: 3}) {
		t.Fatalf("counts = %+v", got.Counts)
	}
	if got.Total != 2 || len(got.Albums) != 2 {
		t.Fatalf("albums total=%d len=%d", got.Total, len(got.Albums))
	}
	if got.Artists == nil || len(got.Artists) != 0 || got.Songs == nil || len(got.Songs) != 0 {
		t.Fatalf("empty lists must be non-nil: artists=%#v songs=%#v", got.Artists, got.Songs)
	}
	if got.Album != nil || got.Artist != nil {
		t.Fatalf("unexpected detail: album=%+v artist=%+v", got.Album, got.Artist)
	}

	byID := map[string]BrowseAlbum{}
	for _, a := range got.Albums {
		byID[a.ID] = a
	}
	a1, ok := byID["al-1"]
	if !ok {
		t.Fatalf("missing al-1 in %+v", got.Albums)
	}
	if a1.Name != "Album One" || a1.ArtistID != "ar-1" || a1.Artist != "Artist One" ||
		a1.Year != 2020 || a1.SongCount != 2 || a1.Duration != 380 || a1.Cover != env.coverRef("al-1") {
		t.Fatalf("al-1 = %+v", a1)
	}
	a2, ok := byID["al-2"]
	if !ok {
		t.Fatalf("missing al-2 in %+v", got.Albums)
	}
	if a2.Name != "Album Two" || a2.ArtistID != "ar-2" || a2.Artist != "Artist Two" ||
		a2.Year != 2021 || a2.SongCount != 1 || a2.Duration != 220 || a2.Cover != env.coverRef("al-2") {
		t.Fatalf("al-2 = %+v", a2)
	}
}

func TestWebLibraryBrowseArtistsDetailAliasAndPagination(t *testing.T) {
	env := newTestEnv(t)
	if err := env.store.SaveArtistProfile(t.Context(), "ar-1", "简介", "别名"); err != nil {
		t.Fatal(err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/library/browse?kind=artists&sort=name", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	got := webLibDecode[BrowseResponse](t, rec)
	if got.Total != 2 || len(got.Artists) != 2 {
		t.Fatalf("artists = %+v", got)
	}
	first := got.Artists[0]
	if first.ID != "ar-1" || first.Name != "Artist One" || first.Cover != "" ||
		first.AlbumCount != 1 || first.SongCount != 2 {
		t.Fatalf("first artist = %+v", first)
	}
	second := got.Artists[1]
	if second.ID != "ar-2" || second.Name != "Artist Two" || second.Cover != "" ||
		second.AlbumCount != 1 || second.SongCount != 1 {
		t.Fatalf("second artist = %+v", second)
	}

	// Alias matches from artist_profile.
	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=artists&q=%E5%88%AB%E5%90%8D", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	alias := webLibDecode[BrowseResponse](t, rec)
	if alias.Total != 1 || len(alias.Artists) != 1 || alias.Artists[0].ID != "ar-1" {
		t.Fatalf("alias search = %+v", alias)
	}

	// Detail artist includes bio/aliases and keeps the list page.
	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=artists&artist=ar-1", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	detail := webLibDecode[BrowseResponse](t, rec)
	if detail.Artist == nil || detail.Artist.ID != "ar-1" || detail.Artist.Name != "Artist One" ||
		detail.Artist.Cover != "" || detail.Artist.AlbumCount != 1 || detail.Artist.SongCount != 2 ||
		detail.Artist.Bio != "简介" || detail.Artist.Aliases != "别名" {
		t.Fatalf("artist detail = %+v", detail.Artist)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=artists&sort=name&perPage=1&page=2", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	page2 := webLibDecode[BrowseResponse](t, rec)
	if page2.Total != 2 || page2.Page != 2 || page2.PerPage != 1 ||
		len(page2.Artists) != 1 || page2.Artists[0].ID != "ar-2" {
		t.Fatalf("artist page2 = %+v", page2)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=artists&perPage=999", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	if capped := webLibDecode[BrowseResponse](t, rec); capped.PerPage != 200 {
		t.Fatalf("capped perPage = %d", capped.PerPage)
	}
}

func TestWebLibraryBrowseAlbumsDetailSearchAndErrors(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&q=Album%20Two", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	got := webLibDecode[BrowseResponse](t, rec)
	if got.Total != 1 || len(got.Albums) != 1 || got.Albums[0].ID != "al-2" {
		t.Fatalf("album search = %+v", got)
	}

	// Artist detail survives an empty search result (used by the Web header).
	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&artist=ar-1&q=absent", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	empty := webLibDecode[BrowseResponse](t, rec)
	if empty.Total != 0 || len(empty.Albums) != 0 {
		t.Fatalf("empty album search = %+v", empty)
	}
	if empty.Artist == nil || empty.Artist.ID != "ar-1" || empty.Artist.SongCount != 2 {
		t.Fatalf("artist detail lost on empty search: %+v", empty.Artist)
	}

	// Album name search does not match the artist name.
	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&q=Artist%20Two", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	if no := webLibDecode[BrowseResponse](t, rec); no.Total != 0 || len(no.Albums) != 0 {
		t.Fatalf("artist-name album search = %+v", no)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&artist=ar-2", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	artistAlbums := webLibDecode[BrowseResponse](t, rec)
	if artistAlbums.Artist == nil || artistAlbums.Artist.ID != "ar-2" ||
		artistAlbums.Total != 1 || len(artistAlbums.Albums) != 1 || artistAlbums.Albums[0].ID != "al-2" {
		t.Fatalf("artist albums = %+v", artistAlbums)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&sort=name&perPage=1&page=2", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	page2 := webLibDecode[BrowseResponse](t, rec)
	if page2.Total != 2 || len(page2.Albums) != 1 || page2.Albums[0].ID != "al-2" {
		t.Fatalf("album page2 = %+v", page2)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&album=missing", nil, nil)
	webLibRequireStatus(t, rec, http.StatusNotFound)
	if err := env.decodeError(t, rec); err.Code != CodeNotFound {
		t.Fatalf("missing album error = %q", err.Code)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=albums&artist=missing", nil, nil)
	webLibRequireStatus(t, rec, http.StatusNotFound)
	if err := env.decodeError(t, rec); err.Code != CodeNotFound {
		t.Fatalf("missing artist error = %q", err.Code)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=bogus", nil, nil)
	webLibRequireStatus(t, rec, http.StatusUnprocessableEntity)
	if err := env.decodeError(t, rec); err.Code != CodeValidationFailed {
		t.Fatalf("unknown kind error = %q", err.Code)
	}
}

func TestWebLibraryBrowseSongsDetailAndFields(t *testing.T) {
	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/v1/library/browse?kind=songs&album=al-1", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	got := webLibDecode[BrowseResponse](t, rec)

	if got.Album == nil || got.Album.ID != "al-1" || got.Album.Name != "Album One" ||
		got.Album.ArtistID != "ar-1" || got.Album.Artist != "Artist One" ||
		got.Album.Year != 2020 || got.Album.SongCount != 2 || got.Album.Duration != 380 ||
		got.Album.Cover != env.coverRef("al-1") {
		t.Fatalf("album detail = %+v", got.Album)
	}
	if got.Total != 2 || len(got.Songs) != 2 {
		t.Fatalf("album songs = %+v", got)
	}
	first := got.Songs[0]
	if first.ID != "so-1" || first.Title != "Song One" || first.AlbumArtist != "Artist One" ||
		first.ArtistID != "ar-1" || first.Artist != "Artist One" ||
		first.AlbumID != "al-1" || first.Album != "Album One" ||
		first.Track != 1 || first.Disc != 1 || first.Year != 2020 ||
		first.Duration != 180 || first.Suffix != "m4a" || first.BitRate != 256 ||
		first.Size != 10 || first.Source != "example" ||
		first.OriginType != "example" || first.OriginID != "vid1" ||
		first.Staged || !first.Locked || first.MetadataPending || first.Note != "" ||
		first.Cover != env.coverRef("al-1") || first.CreatedAt == "" {
		t.Fatalf("songs[0] = %+v", first)
	}
	if got.Songs[1].ID != "so-2" || got.Songs[1].Track != 2 {
		t.Fatalf("songs[1] = %+v", got.Songs[1])
	}

	// Id search returns the local track with source=local and no origin URL.
	rec = env.request(t, http.MethodGet, "/api/v1/library/browse?kind=songs&q=so-3", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	local := webLibDecode[BrowseResponse](t, rec)
	if local.Total != 1 || len(local.Songs) != 1 {
		t.Fatalf("id search = %+v", local)
	}
	so3 := local.Songs[0]
	if so3.ID != "so-3" || so3.Source != "local" || so3.OriginType != "" ||
		so3.OriginID != "" || so3.OriginURL != "" || so3.Cover != env.coverRef("al-2") {
		t.Fatalf("so-3 = %+v", so3)
	}
}

func TestWebLibraryBrowseSongFiltersQualityAndSorting(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	checkTotal := func(query string, want int) BrowseResponse {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/library/browse?"+query, nil, nil)
		webLibRequireStatus(t, rec, http.StatusOK)
		got := webLibDecode[BrowseResponse](t, rec)
		if got.Total != want {
			t.Fatalf("%s total = %d, want %d (%+v)", query, got.Total, want, got)
		}
		return got
	}

	ex := checkTotal("kind=songs&source=example", 2)
	if len(ex.Songs) != 2 || ex.Songs[0].ID != "so-1" || ex.Songs[1].ID != "so-2" {
		t.Fatalf("source=example = %+v", ex.Songs)
	}
	local := checkTotal("kind=songs&source=local", 1)
	if len(local.Songs) != 1 || local.Songs[0].ID != "so-3" {
		t.Fatalf("source=local = %+v", local.Songs)
	}
	checkTotal("kind=songs&format=m4a", 3)
	checkTotal("kind=songs&format=flac", 0)
	checkTotal("kind=songs&quality=lossless", 0)
	checkTotal("kind=songs&quality=high", 0)
	checkTotal("kind=songs&quality=hires", 0)
	checkTotal("kind=songs&quality=duplicates", 0)

	// Descending title sort.
	rec := env.request(t, http.MethodGet, "/api/v1/library/browse?kind=songs&sort=title&order=desc", nil, nil)
	webLibRequireStatus(t, rec, http.StatusOK)
	sorted := webLibDecode[BrowseResponse](t, rec)
	var ids []string
	for _, s := range sorted.Songs {
		ids = append(ids, s.ID)
	}
	if want := []string{"so-2", "so-3", "so-1"}; strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("title desc = %v, want %v", ids, want)
	}

	// Invalid sort values fall back to the default order (legacy browse behavior).
	if bad := checkTotal("kind=songs&sort=bogus", 3); len(bad.Songs) != 3 || bad.Songs[0].ID != "so-1" {
		t.Fatalf("invalid sort = %+v", bad.Songs)
	}

	// Seed hi-res lossless and a duplicate-title pair for the Web quality presets.
	libs, err := env.store.Libraries(ctx)
	if err != nil || len(libs) == 0 {
		t.Fatalf("libraries = %v err=%v", libs, err)
	}
	libID := int(libs[0].ID)
	for _, tr := range []store.Track{
		{
			ID: "so-hi", LibraryID: libID, ArtistID: "ar-1", AlbumID: "al-1",
			Title: "Hi Res", SortTitle: "Hi Res", TrackNo: 3, DiscNo: 1, Year: 2020,
			Genre: "Rock", Duration: 100, Size: 100, Suffix: "flac", ContentType: "audio/flac",
			Codec: "flac", BitRate: 1000, BitDepth: 24, SampleRate: 96000, Channels: 2,
			FilePath: "Artist One/Album One/03 Hi Res.flac", DownloadState: "done",
		},
		{
			ID: "so-dup", LibraryID: libID, ArtistID: "ar-1", AlbumID: "al-1",
			Title: "Hi Res", SortTitle: "Hi Res", TrackNo: 4, DiscNo: 1, Year: 2020,
			Genre: "Rock", Duration: 101, Size: 90, Suffix: "flac", ContentType: "audio/flac",
			Codec: "flac", BitRate: 500, BitDepth: 16, SampleRate: 44100, Channels: 2,
			FilePath: "Artist One/Album One/04 Hi Res.flac", DownloadState: "done",
		},
	} {
		if id, err := env.store.UpsertTrack(ctx, tr); err != nil {
			t.Fatalf("seed %s: %v", tr.ID, err)
		} else if err := env.store.SetTrackLocked(ctx, id, true); err != nil {
			t.Fatalf("lock %s: %v", tr.ID, err)
		}
	}
	if err := env.store.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	lossless := checkTotal("kind=songs&quality=lossless", 2)
	if len(lossless.Songs) != 2 {
		t.Fatalf("lossless = %+v", lossless.Songs)
	}
	checkTotal("kind=songs&quality=high", 2)
	hires := checkTotal("kind=songs&quality=hires", 1)
	if len(hires.Songs) != 1 || hires.Songs[0].ID != "so-hi" {
		t.Fatalf("hires = %+v", hires.Songs)
	}
	checkTotal("kind=songs&quality=duplicates", 2)
	flac := checkTotal("kind=songs&format=flac&source=local", 2)
	if len(flac.Songs) != 2 {
		t.Fatalf("flac local = %+v", flac.Songs)
	}
}

func TestWebPlayerQueueDefaultFiltersAndPagination(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	decodeQueue := func(query string) Paginated[Song] {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/player/queue?"+query, nil, nil)
		webLibRequireStatus(t, rec, http.StatusOK)
		return webLibDecode[Paginated[Song]](t, rec)
	}
	idsOf := func(items []Song) []string {
		out := make([]string, 0, len(items))
		for _, s := range items {
			out = append(out, s.ID)
		}
		return out
	}

	all := decodeQueue("")
	if all.Total != 3 || all.Offset != 0 || all.Limit != 200 || len(all.Items) != 3 {
		t.Fatalf("default queue = %+v", all)
	}
	if got := strings.Join(idsOf(all.Items), ","); got != "so-1,so-2,so-3" {
		t.Fatalf("default queue ids = %s", got)
	}
	first := all.Items[0]
	if first.ID != "so-1" || first.Title != "Song One" || first.ArtistID != "ar-1" ||
		first.Artist != "Artist One" || first.AlbumID != "al-1" || first.Album != "Album One" ||
		first.CoverArt != env.coverRef("al-1") || first.Source != "local" || first.Duration != 180 ||
		!first.Streamable || first.Starred || first.PlayCount != 0 {
		t.Fatalf("first queue song = %+v", first)
	}

	if got := decodeQueue("artist=ar-1"); got.Total != 2 || strings.Join(idsOf(got.Items), ",") != "so-1,so-2" {
		t.Fatalf("artist filter = %+v", got)
	}
	if got := decodeQueue("album=al-2"); got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != "so-3" {
		t.Fatalf("album filter = %+v", got)
	}
	if got := decodeQueue("q=Song%20Two"); got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != "so-2" {
		t.Fatalf("q filter = %+v", got)
	}
	if got := decodeQueue("source=example"); got.Total != 2 || strings.Join(idsOf(got.Items), ",") != "so-1,so-2" {
		t.Fatalf("source filter = %+v", got)
	}
	if got := decodeQueue("source=local"); got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != "so-3" {
		t.Fatalf("local filter = %+v", got)
	}
	if got := decodeQueue("format=m4a"); got.Total != 3 || len(got.Items) != 3 {
		t.Fatalf("format filter = %+v", got)
	}
	if got := decodeQueue("format=flac"); got.Total != 0 || len(got.Items) != 0 || got.Items == nil {
		t.Fatalf("empty format filter = %+v", got)
	}
	if got := decodeQueue("sort=title&order=desc"); strings.Join(idsOf(got.Items), ",") != "so-2,so-3,so-1" {
		t.Fatalf("sort desc = %+v", got)
	}

	page := decodeQueue("limit=2&offset=1")
	if page.Total != 3 || page.Offset != 1 || page.Limit != 2 ||
		strings.Join(idsOf(page.Items), ",") != "so-2,so-3" {
		t.Fatalf("queue page = %+v", page)
	}
	capped := decodeQueue("limit=99999&offset=-5")
	if capped.Limit != 20000 || capped.Offset != 0 || len(capped.Items) != 3 || capped.Total != 3 {
		t.Fatalf("queue caps = %+v", capped)
	}

	// Random mode returns up to limit unique playable tracks and total=len(items).
	for _, tc := range []struct {
		query     string
		wantLen   int
		wantLimit int
	}{
		{"random=1", 3, 200},
		{"random=1&limit=2", 2, 2},
		{"random=1&limit=1", 1, 1},
	} {
		got := decodeQueue(tc.query)
		if got.Total != tc.wantLen || len(got.Items) != tc.wantLen || got.Limit != tc.wantLimit || got.Offset != 0 {
			t.Fatalf("%s = %+v", tc.query, got)
		}
		seen := map[string]bool{}
		for _, s := range got.Items {
			if seen[s.ID] {
				t.Fatalf("%s returned duplicate id %s", tc.query, s.ID)
			}
			seen[s.ID] = true
			if s.ID != "so-1" && s.ID != "so-2" && s.ID != "so-3" {
				t.Fatalf("%s returned unexpected id %s", tc.query, s.ID)
			}
			if !s.Streamable {
				t.Fatalf("%s returned non-playable song %+v", tc.query, s)
			}
		}
	}

	// Tracks without a local file path are excluded from the queue items while
	// the non-random total still reflects the underlying library query total.
	libs, err := env.store.Libraries(ctx)
	if err != nil || len(libs) == 0 {
		t.Fatalf("libraries = %v err=%v", libs, err)
	}
	if id, err := env.store.UpsertTrack(ctx, store.Track{
		ID: "so-virtual", LibraryID: int(libs[0].ID), ArtistID: "ar-1", AlbumID: "al-1",
		Title: "Virtual", SortTitle: "Virtual", Duration: 120, Suffix: "m4a",
		ContentType: "audio/mp4", DownloadState: "none",
	}); err != nil {
		t.Fatal(err)
	} else if err := env.store.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	virtual := decodeQueue("q=so-virtual")
	if virtual.Total != 1 || len(virtual.Items) != 0 {
		t.Fatalf("file-less queue filter = %+v", virtual)
	}
}

func TestWebLibraryRouteMetadata(t *testing.T) {
	routes := AllRoutes()
	var browseSpec, queueSpec *RouteSpec
	for i := range routes {
		switch routes[i].Pattern {
		case "/api/v1/library/browse":
			spec := routes[i]
			browseSpec = &spec
		case "/api/v1/player/queue":
			spec := routes[i]
			queueSpec = &spec
		}
	}
	if browseSpec == nil {
		t.Fatal("missing /api/v1/library/browse route")
	}
	if queueSpec == nil {
		t.Fatal("missing /api/v1/player/queue route")
	}

	checkSpec := func(spec *RouteSpec, tag string) {
		t.Helper()
		if spec.Method != http.MethodGet || spec.Auth != AuthUser || spec.Handler == nil {
			t.Fatalf("%s metadata = %+v", spec.Pattern, spec)
		}
		if spec.Tag != tag || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("%s docs metadata = %+v", spec.Pattern, spec)
		}
	}
	checkSpec(browseSpec, TagLibrary)
	checkSpec(queueSpec, TagPlayback)

	for _, spec := range []*RouteSpec{browseSpec, queueSpec} {
		params := map[string]bool{}
		for _, p := range spec.QueryParams {
			params[p.Name] = true
		}
		for _, name := range []string{"q", "artist", "album", "sort", "order", "source", "format", "quality"} {
			if !params[name] {
				t.Fatalf("%s missing query param %s", spec.Pattern, name)
			}
		}
		if spec.Pattern == "/api/v1/library/browse" {
			for _, name := range []string{"kind", "page", "perPage"} {
				if !params[name] {
					t.Fatalf("%s missing query param %s", spec.Pattern, name)
				}
			}
		} else {
			for _, name := range []string{"random", "limit", "offset"} {
				if !params[name] {
					t.Fatalf("%s missing query param %s", spec.Pattern, name)
				}
			}
		}
	}

	responseType := func(spec *RouteSpec, status int) any {
		t.Helper()
		for _, r := range spec.ResponseTypes {
			if r.Status == status {
				return r.Type
			}
		}
		t.Fatalf("%s missing response type for %d", spec.Pattern, status)
		return nil
	}
	if _, ok := responseType(browseSpec, http.StatusOK).(BrowseResponse); !ok {
		t.Fatalf("browse 200 response type = %T", responseType(browseSpec, http.StatusOK))
	}
	if _, ok := responseType(queueSpec, http.StatusOK).(Paginated[Song]); !ok {
		t.Fatalf("queue 200 response type = %T", responseType(queueSpec, http.StatusOK))
	}
	for _, spec := range []*RouteSpec{browseSpec, queueSpec} {
		if _, ok := responseType(spec, http.StatusUnauthorized).(ErrorResponse); !ok {
			t.Fatalf("%s 401 response type is not ErrorResponse", spec.Pattern)
		}
	}
}

package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func seedV1Artist(t *testing.T, s *Store, id, name, sortName string) {
	t.Helper()
	if err := s.UpsertArtist(context.Background(), Artist{ID: id, Name: name, SortName: sortName}); err != nil {
		t.Fatalf("seed artist %s: %v", id, err)
	}
}

func seedV1Album(t *testing.T, s *Store, id, artistID, name string, year int, coverID string) {
	t.Helper()
	if err := s.UpsertAlbum(context.Background(), Album{
		ID: id, Name: name, ArtistID: artistID, Year: year, CoverArtID: coverID,
	}); err != nil {
		t.Fatalf("seed album %s: %v", id, err)
	}
}

func seedV1Track(t *testing.T, s *Store, libID int64, tr Track) {
	t.Helper()
	tr.LibraryID = int(libID)
	if tr.Suffix == "" {
		tr.Suffix = "mp3"
	}
	if tr.ContentType == "" {
		tr.ContentType = "audio/mpeg"
	}
	if tr.DownloadState == "" {
		tr.DownloadState = "done"
	}
	if tr.FilePath == "" {
		tr.FilePath = tr.ID + ".mp3"
	}
	seedTrack(t, s, tr)
}

func setV1TrackCreated(t *testing.T, s *Store, id, created string) {
	t.Helper()
	if _, err := s.DB().Exec(`update track set created_at = ? where id = ?`, created, id); err != nil {
		t.Fatalf("set track created %s: %v", id, err)
	}
}

func setV1TrackMissing(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := s.DB().Exec(`update track set missing = 1 where id = ?`, id); err != nil {
		t.Fatalf("mark missing %s: %v", id, err)
	}
}

func setV1AlbumCreated(t *testing.T, s *Store, id, created string) {
	t.Helper()
	if _, err := s.DB().Exec(`update album set created_at = ? where id = ?`, created, id); err != nil {
		t.Fatalf("set album created %s: %v", id, err)
	}
}

func artistIDs(list []ArtistStat) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.ID
	}
	return out
}

func TestArtistPageV1AndInitialCounts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")

	seedV1Artist(t, s, "ar-adele", "Adele", "Adele")
	seedV1Artist(t, s, "ar-jay", "Zhou Jielun", "Jay Chou")
	seedV1Artist(t, s, "ar-wang", "Wang Fei", "王菲")
	seedV1Artist(t, s, "ar-beta", "beta band", "")
	seedV1Artist(t, s, "ar-number", "3 Doors Down", "3 Doors Down")
	seedV1Artist(t, s, "ar-hidden", "Hidden", "Hidden")

	seedV1Album(t, s, "al-adele", "ar-adele", "21", 2011, "al-adele")
	seedV1Album(t, s, "al-jay", "ar-jay", "Fantasy", 2001, "al-jay")
	seedV1Album(t, s, "al-wang", "ar-wang", "Sky", 2000, "al-wang")
	seedV1Album(t, s, "al-beta", "ar-beta", "B", 2020, "al-beta")
	seedV1Album(t, s, "al-number", "ar-number", "Number Album", 2023, "al-number")
	seedV1Album(t, s, "al-hidden", "ar-hidden", "H", 2022, "al-hidden")

	seedV1Track(t, s, lib, Track{ID: "so-adele", ArtistID: "ar-adele", AlbumID: "al-adele", Title: "Rolling", SortTitle: "rolling"})
	seedV1Track(t, s, lib, Track{ID: "so-jay1", ArtistID: "ar-jay", AlbumID: "al-jay", Title: "Simple Love", SortTitle: "simple love"})
	seedV1Track(t, s, lib, Track{ID: "so-jay2", ArtistID: "ar-jay", AlbumID: "al-jay", Title: "Nunchucks", SortTitle: "nunchucks"})
	seedV1Track(t, s, lib, Track{ID: "so-wang", ArtistID: "ar-wang", AlbumID: "al-wang", Title: "Red Bean", SortTitle: "red bean"})
	seedV1Track(t, s, lib, Track{ID: "so-beta", ArtistID: "ar-beta", AlbumID: "al-beta", Title: "Beta", SortTitle: "beta"})
	seedV1Track(t, s, lib, Track{ID: "so-number", ArtistID: "ar-number", AlbumID: "al-number", Title: "One Thing", SortTitle: "one thing"})
	seedV1Track(t, s, lib, Track{ID: "so-hidden", ArtistID: "ar-hidden", AlbumID: "al-hidden", Title: "Hidden", SortTitle: "hidden"})

	setV1TrackCreated(t, s, "so-adele", "2021-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-jay1", "2020-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-jay2", "2020-06-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-wang", "2019-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-beta", "2022-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-number", "2018-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-hidden", "2023-01-01T00:00:00Z")
	setV1TrackMissing(t, s, "so-hidden")
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	// adele: 3 plays, jay: 1 play.
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := s.RecordPlay(ctx, "u1", "so-adele", base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordPlay(ctx, "u1", "so-jay1", base); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		sortBy string
		want   []string
	}{
		{"sortName default", "", []string{"ar-number", "ar-adele", "ar-beta", "ar-jay", "ar-wang"}},
		{"sortName explicit", "sortName", []string{"ar-number", "ar-adele", "ar-beta", "ar-jay", "ar-wang"}},
		{"name", "name", []string{"ar-number", "ar-adele", "ar-beta", "ar-wang", "ar-jay"}},
		{"recent", "recent", []string{"ar-beta", "ar-adele", "ar-jay", "ar-wang", "ar-number"}},
		{"frequent", "frequent", []string{"ar-adele", "ar-jay", "ar-number", "ar-beta", "ar-wang"}},
		{"unknown falls back to sortName", "bogus", []string{"ar-number", "ar-adele", "ar-beta", "ar-jay", "ar-wang"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list, total, err := s.ArtistPageV1(ctx, tc.sortBy, 50, 0)
			if err != nil {
				t.Fatalf("ArtistPageV1: %v", err)
			}
			if total != 5 {
				t.Fatalf("total = %d, want 5", total)
			}
			if got := artistIDs(list); !equalStrings(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
		})
	}

	page, total, err := s.ArtistPageV1(ctx, "sortName", 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || !equalStrings(artistIDs(page), []string{"ar-adele", "ar-beta"}) {
		t.Fatalf("page = %v total=%d, want [ar-adele ar-beta] total=5", artistIDs(page), total)
	}

	initials, err := s.ArtistInitialCounts(ctx)
	if err != nil {
		t.Fatalf("ArtistInitialCounts: %v", err)
	}
	wantInitials := []InitialCount{
		{Initial: "A", Count: 1},
		{Initial: "B", Count: 1},
		{Initial: "J", Count: 1},
		{Initial: "#", Count: 2},
	}
	if len(initials) != len(wantInitials) {
		t.Fatalf("initials = %+v, want %+v", initials, wantInitials)
	}
	for i := range wantInitials {
		if initials[i] != wantInitials[i] {
			t.Fatalf("initials = %+v, want %+v", initials, wantInitials)
		}
	}

	if got := ArtistInitial(" jay chou", "ignored"); got != "J" {
		t.Fatalf("ArtistInitial(sort) = %q, want J", got)
	}
	if got := ArtistInitial("", "beta"); got != "B" {
		t.Fatalf("ArtistInitial(fallback name) = %q, want B", got)
	}
	if got := ArtistInitial("", "周杰伦"); got != "#" {
		t.Fatalf("ArtistInitial(cjk) = %q, want #", got)
	}
}

func TestAlbumPageV1FiltersAndSorts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedUser(t, s, "u2", "bob")

	seedV1Artist(t, s, "ar-a", "Alpha", "Alpha")
	seedV1Artist(t, s, "ar-b", "Zulu", "Beta")

	seedV1Album(t, s, "al-1", "ar-a", "Zeta", 2001, "cov1")
	seedV1Album(t, s, "al-2", "ar-b", "Alpha Album", 2010, "cov2")
	seedV1Album(t, s, "al-3", "ar-a", "Middle", 0, "cov3")
	seedV1Album(t, s, "al-empty", "ar-a", "Empty", 2020, "cov4")

	seedV1Track(t, s, lib, Track{ID: "so-1", ArtistID: "ar-a", AlbumID: "al-1", Title: "One", SortTitle: "one", Year: 2001, Genre: "Rock", Duration: 100})
	seedV1Track(t, s, lib, Track{ID: "so-2", ArtistID: "ar-a", AlbumID: "al-1", Title: "Two", SortTitle: "two", Year: 2001, Genre: "Jazz", Duration: 50})
	seedV1Track(t, s, lib, Track{ID: "so-3", ArtistID: "ar-b", AlbumID: "al-2", Title: "Three", SortTitle: "three", Year: 2010, Genre: "Rock", Duration: 120})
	seedV1Track(t, s, lib, Track{ID: "so-4", ArtistID: "ar-a", AlbumID: "al-3", Title: "Four", SortTitle: "four", Year: 0, Genre: "Pop", Duration: 70})

	setV1AlbumCreated(t, s, "al-1", "2020-01-01T00:00:00Z")
	setV1AlbumCreated(t, s, "al-2", "2022-01-01T00:00:00Z")
	setV1AlbumCreated(t, s, "al-3", "2021-01-01T00:00:00Z")
	setV1AlbumCreated(t, s, "al-empty", "2024-01-01T00:00:00Z")
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	// u1: al-2 played twice (newer), al-1 once. u2: al-1 once (newest).
	t1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	if err := s.RecordPlay(ctx, "u1", "so-2", t1); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-3", t1.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-3", t1.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlay(ctx, "u2", "so-1", t1.Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	sortCases := []struct {
		name string
		f    AlbumFilterV1
		want []string
	}{
		{"newest default", AlbumFilterV1{}, []string{"al-2", "al-3", "al-1"}},
		{"newest explicit", AlbumFilterV1{Sort: "newest"}, []string{"al-2", "al-3", "al-1"}},
		{"title", AlbumFilterV1{Sort: "title"}, []string{"al-2", "al-3", "al-1"}},
		{"year desc", AlbumFilterV1{Sort: "year"}, []string{"al-2", "al-1", "al-3"}},
		{"artist", AlbumFilterV1{Sort: "artist"}, []string{"al-1", "al-3", "al-2"}},
		{"recent u1", AlbumFilterV1{Sort: "recent", UserID: "u1"}, []string{"al-2", "al-1"}},
		{"frequent u1", AlbumFilterV1{Sort: "frequent", UserID: "u1"}, []string{"al-2", "al-1"}},
		{"recent u2", AlbumFilterV1{Sort: "recent", UserID: "u2"}, []string{"al-1"}},
	}
	for _, tc := range sortCases {
		t.Run(tc.name, func(t *testing.T) {
			list, total, err := s.AlbumPageV1(ctx, tc.f, 50, 0)
			if err != nil {
				t.Fatalf("AlbumPageV1: %v", err)
			}
			if total != len(tc.want) {
				t.Fatalf("total = %d, want %d", total, len(tc.want))
			}
			if got := albumIDs(list); !equalStrings(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
		})
	}

	// Random keeps total and returns exactly the filtered set.
	rnd, total, err := s.AlbumPageV1(ctx, AlbumFilterV1{Sort: "random"}, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(rnd) != 3 {
		t.Fatalf("random total=%d len=%d, want 3/3", total, len(rnd))
	}
	seen := map[string]bool{}
	for _, a := range rnd {
		seen[a.ID] = true
	}
	for _, id := range []string{"al-1", "al-2", "al-3"} {
		if !seen[id] {
			t.Fatalf("random missing %s in %v", id, albumIDs(rnd))
		}
	}

	filterCases := []struct {
		name string
		f    AlbumFilterV1
		want []string
	}{
		{"genre rock", AlbumFilterV1{Genre: "Rock"}, []string{"al-2", "al-1"}},
		{"artist a", AlbumFilterV1{ArtistID: "ar-a"}, []string{"al-3", "al-1"}},
		{"year range", AlbumFilterV1{FromYear: 2005, ToYear: 2015}, []string{"al-2"}},
		{"toYear excludes year 0", AlbumFilterV1{ToYear: 2001}, []string{"al-1"}},
		{"combined filters", AlbumFilterV1{Genre: "Rock", ArtistID: "ar-a", FromYear: 2000, ToYear: 2005}, []string{"al-1"}},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			list, total, err := s.AlbumPageV1(ctx, tc.f, 50, 0)
			if err != nil {
				t.Fatalf("AlbumPageV1: %v", err)
			}
			if total != len(tc.want) {
				t.Fatalf("total = %d, want %d", total, len(tc.want))
			}
			if got := albumIDs(list); !equalStrings(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
		})
	}

	// Album summary joins the artist name.
	list, _, err := s.AlbumPageV1(ctx, AlbumFilterV1{ArtistID: "ar-b"}, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ArtistName != "Zulu" || list[0].CoverArtID != "cov2" {
		t.Fatalf("album = %+v, want ArtistName Zulu cover cov2", list)
	}

	page, total, err := s.AlbumPageV1(ctx, AlbumFilterV1{}, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || !equalStrings(albumIDs(page), []string{"al-3"}) {
		t.Fatalf("page = %v total=%d, want [al-3] total=3", albumIDs(page), total)
	}
}

func TestSongPageV1FiltersAndSorts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)

	seedV1Artist(t, s, "ar-a", "Alpha", "Alpha")
	seedV1Artist(t, s, "ar-b", "Beta", "Beta")
	seedV1Album(t, s, "al-a", "ar-a", "A Album", 2005, "al-a")
	seedV1Album(t, s, "al-b", "ar-b", "B Album", 2010, "al-b")

	seedV1Track(t, s, lib, Track{ID: "so-1", ArtistID: "ar-a", AlbumID: "al-a", Title: "Delta", SortTitle: "delta", Year: 2005, Genre: "Rock", Duration: 200, DiscNo: 1, TrackNo: 2})
	seedV1Track(t, s, lib, Track{ID: "so-2", ArtistID: "ar-b", AlbumID: "al-b", Title: "Alpha", SortTitle: "alpha", Year: 2010, Genre: "Pop", Duration: 100, DiscNo: 2, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-3", ArtistID: "ar-a", AlbumID: "al-a", Title: "Charlie", SortTitle: "charlie", Year: 2000, Genre: "Rock", Duration: 300, DiscNo: 1, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-4", ArtistID: "ar-b", AlbumID: "al-b", Title: "Bravo", SortTitle: "bravo", Year: 2015, Genre: "Jazz", Duration: 150, DiscNo: 1, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-0", ArtistID: "ar-a", AlbumID: "al-a", Title: "Zero", SortTitle: "zero", Year: 0, Genre: "Ambient", Duration: 10, DiscNo: 2, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-missing", ArtistID: "ar-a", AlbumID: "al-a", Title: "Missing", SortTitle: "missing", Year: 2005, Genre: "Rock", Duration: 20, DiscNo: 3, TrackNo: 1})

	setV1TrackCreated(t, s, "so-1", "2021-03-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-2", "2020-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-3", "2022-02-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-4", "2019-01-01T00:00:00Z")
	setV1TrackCreated(t, s, "so-0", "2018-01-01T00:00:00Z")
	setV1TrackMissing(t, s, "so-missing")

	sortCases := []struct {
		name   string
		sortBy string
		want   []string
	}{
		{"title default", "", []string{"so-2", "so-4", "so-3", "so-1", "so-0"}},
		{"title", "title", []string{"so-2", "so-4", "so-3", "so-1", "so-0"}},
		{"artist", "artist", []string{"so-3", "so-1", "so-0", "so-4", "so-2"}},
		{"album", "album", []string{"so-3", "so-1", "so-0", "so-4", "so-2"}},
		{"added desc", "added", []string{"so-3", "so-1", "so-2", "so-4", "so-0"}},
		{"year desc", "year", []string{"so-4", "so-2", "so-1", "so-3", "so-0"}},
		{"duration asc", "duration", []string{"so-0", "so-2", "so-4", "so-1", "so-3"}},
	}
	for _, tc := range sortCases {
		t.Run(tc.name, func(t *testing.T) {
			list, total, err := s.SongPageV1(ctx, SongFilterV1{Sort: tc.sortBy}, 50, 0)
			if err != nil {
				t.Fatalf("SongPageV1: %v", err)
			}
			if total != 5 {
				t.Fatalf("total = %d, want 5 (missing excluded)", total)
			}
			if got := trackIDs(list); !equalStrings(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
		})
	}

	filterCases := []struct {
		name string
		f    SongFilterV1
		want []string
	}{
		{"genre rock", SongFilterV1{Genre: "Rock"}, []string{"so-3", "so-1"}},
		{"artist b", SongFilterV1{ArtistID: "ar-b"}, []string{"so-2", "so-4"}},
		{"album b", SongFilterV1{AlbumID: "al-b"}, []string{"so-2", "so-4"}},
		{"year range", SongFilterV1{FromYear: 2005, ToYear: 2012}, []string{"so-2", "so-1"}},
		{"combined", SongFilterV1{AlbumID: "al-b", Genre: "Jazz"}, []string{"so-4"}},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			list, total, err := s.SongPageV1(ctx, tc.f, 50, 0)
			if err != nil {
				t.Fatalf("SongPageV1: %v", err)
			}
			if total != len(tc.want) {
				t.Fatalf("total = %d, want %d", total, len(tc.want))
			}
			if got := trackIDs(list); !equalStrings(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
		})
	}

	page, total, err := s.SongPageV1(ctx, SongFilterV1{}, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || !equalStrings(trackIDs(page), []string{"so-4", "so-3"}) {
		t.Fatalf("page = %v total=%d, want [so-4 so-3] total=5", trackIDs(page), total)
	}

	// Joined artist/album names are populated for the handler's Song shape.
	one, _, err := s.SongPageV1(ctx, SongFilterV1{AlbumID: "al-b", Sort: "title"}, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(one) != 1 || one[0].ArtistName != "Beta" || one[0].AlbumName != "B Album" || one[0].AlbumArtistName != "Beta" {
		t.Fatalf("song = %+v, want joined names", one)
	}
}

func TestRandomTracksV1GenresAndAlbumTracks(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)

	seedV1Artist(t, s, "ar-x", "X", "X")
	seedV1Album(t, s, "al-x", "ar-x", "X Album", 2010, "al-x")
	seedV1Album(t, s, "al-y", "ar-x", "Y Album", 2010, "al-y")

	seedV1Track(t, s, lib, Track{ID: "so-2", ArtistID: "ar-x", AlbumID: "al-x", Title: "Zed", SortTitle: "zed", Year: 2005, Genre: "Rock", DiscNo: 1, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-4", ArtistID: "ar-x", AlbumID: "al-x", Title: "Alpha", SortTitle: "alpha", Year: 2012, Genre: "Rock", DiscNo: 1, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-1", ArtistID: "ar-x", AlbumID: "al-x", Title: "Beta", SortTitle: "beta", Year: 2010, Genre: "Rock", DiscNo: 1, TrackNo: 2})
	seedV1Track(t, s, lib, Track{ID: "so-3", ArtistID: "ar-x", AlbumID: "al-x", Title: "Gamma", SortTitle: "gamma", Year: 2010, Genre: "Pop", DiscNo: 2, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-5", ArtistID: "ar-x", AlbumID: "al-y", Title: "Epsilon", SortTitle: "epsilon", Year: 2010, Genre: "Rock", DiscNo: 1, TrackNo: 1})
	seedV1Track(t, s, lib, Track{ID: "so-6", ArtistID: "ar-x", AlbumID: "al-x", Title: "Missing", SortTitle: "missing", Year: 2010, Genre: "Rock", DiscNo: 1, TrackNo: 3})
	setV1TrackMissing(t, s, "so-6")
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	// Album track order: disc, track, title (sort title), id.
	albumTracks, err := s.AlbumTracksV1(ctx, "al-x")
	if err != nil {
		t.Fatalf("AlbumTracksV1: %v", err)
	}
	wantAlbum := []string{"so-4", "so-2", "so-1", "so-3"}
	if got := trackIDs(albumTracks); !equalStrings(got, wantAlbum) {
		t.Fatalf("album tracks = %v, want %v", got, wantAlbum)
	}

	genres, err := s.GenresV1(ctx)
	if err != nil {
		t.Fatalf("GenresV1: %v", err)
	}
	wantGenres := []GenreStat{
		{Name: "Pop", SongCount: 1, AlbumCount: 1},
		{Name: "Rock", SongCount: 4, AlbumCount: 2},
	}
	if len(genres) != len(wantGenres) {
		t.Fatalf("genres = %+v, want %+v", genres, wantGenres)
	}
	for i := range wantGenres {
		if genres[i] != wantGenres[i] {
			t.Fatalf("genres = %+v, want %+v", genres, wantGenres)
		}
	}

	all, err := s.RandomTracksV1(ctx, 3, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("random size = %d, want 3", len(all))
	}
	for _, tr := range all {
		if tr.ID == "so-6" {
			t.Fatal("random returned a missing track")
		}
	}

	rock, err := s.RandomTracksV1(ctx, 10, "Rock", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rock) != 4 {
		t.Fatalf("random rock = %d, want 4: %v", len(rock), trackIDs(rock))
	}
	for _, tr := range rock {
		if tr.Genre != "Rock" || tr.Missing {
			t.Fatalf("unexpected rock track %+v", tr)
		}
	}

	year2010, err := s.RandomTracksV1(ctx, 10, "", 2010, 2010)
	if err != nil {
		t.Fatal(err)
	}
	if len(year2010) != 3 {
		t.Fatalf("random year 2010 = %v, want 3 tracks", trackIDs(year2010))
	}
	for _, tr := range year2010 {
		if tr.Year != 2010 {
			t.Fatalf("year = %d, want 2010", tr.Year)
		}
	}

	none, err := s.RandomTracksV1(ctx, 10, "Classical", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if none == nil || len(none) != 0 {
		t.Fatalf("random no match = %#v, want empty non-nil", none)
	}
}

func TestArtistDetailV1AndRelatedHelpers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")

	seedV1Artist(t, s, "ar-1", "Artist One", "Artist One")
	seedV1Artist(t, s, "ar-2", "Artist Two", "Artist Two")
	seedV1Artist(t, s, "ar-hidden", "Hidden", "Hidden")
	seedV1Album(t, s, "al-1", "ar-1", "Album One", 2001, "covA")
	seedV1Album(t, s, "al-2", "ar-2", "Album Two", 2002, "covB")
	seedV1Album(t, s, "al-hidden", "ar-hidden", "Album H", 2003, "covH")

	seedV1Track(t, s, lib, Track{ID: "so-1", ArtistID: "ar-1", AlbumID: "al-1", Title: "Song One", SortTitle: "song one", Genre: "Rock"})
	seedV1Track(t, s, lib, Track{ID: "so-2", ArtistID: "ar-2", AlbumID: "al-2", Title: "Song Two", SortTitle: "song two", Genre: "Rock"})
	seedV1Track(t, s, lib, Track{ID: "so-hidden", ArtistID: "ar-hidden", AlbumID: "al-hidden", Title: "Gone", SortTitle: "gone", Genre: "Rock"})
	setV1TrackMissing(t, s, "so-hidden")
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-1", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	detail, err := s.ArtistDetailV1(ctx, "ar-1")
	if err != nil {
		t.Fatalf("ArtistDetailV1: %v", err)
	}
	if detail.ID != "ar-1" || detail.AlbumCount != 1 || detail.SongCount != 1 || detail.CoverArtID != "" {
		t.Fatalf("detail = %+v", detail)
	}
	if err := s.SetArtistCover(ctx, "ar-1"); err != nil {
		t.Fatal(err)
	}
	if covered, err := s.ArtistDetailV1(ctx, "ar-1"); err != nil || covered.CoverArtID != "ar-1" {
		t.Fatalf("artist cover detail = %+v, %v", covered, err)
	}
	if _, err := s.ArtistDetailV1(ctx, "ar-hidden"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hidden artist err = %v, want ErrNotFound", err)
	}
	if _, err := s.ArtistDetailV1(ctx, "ar-unknown"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown artist err = %v, want ErrNotFound", err)
	}

	albums, err := s.AlbumsByArtist(ctx, "ar-1")
	if err != nil || len(albums) != 1 || albums[0].ID != "al-1" {
		t.Fatalf("AlbumsByArtist = %v, %v", albumIDs(albums), err)
	}
	top, err := s.TopSongs(ctx, "ar-1", 10)
	if err != nil || len(top) != 1 || top[0].ID != "so-1" {
		t.Fatalf("TopSongs = %v, %v", trackIDs(top), err)
	}
	similar, err := s.SimilarArtists(ctx, "ar-1", 10)
	if err != nil || len(similar) != 1 || similar[0].ID != "ar-2" {
		t.Fatalf("SimilarArtists = %+v, %v", similar, err)
	}
}

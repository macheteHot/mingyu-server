package store

import (
	"context"
	"testing"
)

func TestSongPageSortsColumns(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-z", "Zed", "Zebra")
	seedAlbum(t, s, "al-a", "Amy", "Alpha")
	seedAlbum(t, s, "al-m", "Mike", "Mango")

	base := Track{
		LibraryID:     int(lib),
		ContentType:   "audio/mp4",
		DownloadState: "done",
	}
	a := base
	a.ID, a.AlbumID, a.ArtistID = "so-a", "al-z", "ar-Zed"
	a.Title, a.SortTitle, a.Year, a.Duration, a.Suffix, a.FilePath = "Beta", "beta", 2001, 120, "flac", "a.flac"
	a.CreatedAt = "2020-01-01T00:00:00Z"
	seedTrack(t, s, a)

	b := base
	b.ID, b.AlbumID, b.ArtistID = "so-b", "al-a", "ar-Amy"
	b.Title, b.SortTitle, b.Year, b.Duration, b.Suffix, b.FilePath = "Alpha", "alpha", 2003, 60, "m4a", "b.m4a"
	b.CreatedAt = "2021-01-01T00:00:00Z"
	seedTrack(t, s, b)

	c := base
	c.ID, c.AlbumID, c.ArtistID = "so-c", "al-m", "ar-Mike"
	c.Title, c.SortTitle, c.Year, c.Duration, c.Suffix, c.FilePath = "Gamma", "gamma", 2002, 180, "mp3", "c.mp3"
	c.CreatedAt = "2022-01-01T00:00:00Z"
	seedTrack(t, s, c)

	cases := []struct {
		name   string
		sortBy string
		order  string
		want   []string
	}{
		{name: "title asc", sortBy: "title", order: "asc", want: []string{"so-b", "so-a", "so-c"}},
		{name: "title desc", sortBy: "title", order: "desc", want: []string{"so-c", "so-a", "so-b"}},
		{name: "artist asc", sortBy: "artist", order: "asc", want: []string{"so-b", "so-c", "so-a"}},
		{name: "album asc", sortBy: "album", order: "asc", want: []string{"so-b", "so-c", "so-a"}},
		{name: "year asc", sortBy: "year", order: "asc", want: []string{"so-a", "so-c", "so-b"}},
		{name: "duration desc", sortBy: "duration", order: "desc", want: []string{"so-c", "so-a", "so-b"}},
		{name: "format asc", sortBy: "format", order: "asc", want: []string{"so-a", "so-b", "so-c"}},
		{name: "added asc", sortBy: "added", order: "asc", want: []string{"so-a", "so-b", "so-c"}},
		{name: "added desc", sortBy: "added", order: "desc", want: []string{"so-c", "so-b", "so-a"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tracks, total, err := s.SongPage(ctx, "", "", "", tc.sortBy, tc.order, 10, 0)
			if err != nil {
				t.Fatalf("song page: %v", err)
			}
			if total != 3 {
				t.Fatalf("total = %d, want 3", total)
			}
			got := make([]string, len(tracks))
			for i, track := range tracks {
				got[i] = track.ID
			}
			if !equalStrings(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestArtistAndAlbumPageDeferredPagination(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-z", "Zed", "Zebra")
	seedAlbum(t, s, "al-a", "Amy", "Alpha")
	seedAlbum(t, s, "al-m", "Mike", "Mango")
	base := Track{
		LibraryID: int(lib), ContentType: "audio/mp4", DownloadState: "done",
		Title: "x", SortTitle: "x", Duration: 60, Suffix: "flac",
	}
	for i, id := range []string{"al-z", "al-a", "al-m"} {
		tr := base
		tr.ID = "so-" + id
		tr.AlbumID = id
		tr.ArtistID = "ar-" + map[string]string{"al-z": "Zed", "al-a": "Amy", "al-m": "Mike"}[id]
		tr.FilePath = id + ".flac"
		tr.CreatedAt = []string{"2020-01-01T00:00:00Z", "2022-01-01T00:00:00Z", "2021-01-01T00:00:00Z"}[i]
		seedTrack(t, s, tr)
	}
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatalf("refresh stats: %v", err)
	}

	artists, total, err := s.ArtistPage(ctx, "", "name", 1, 1)
	if err != nil || total != 3 || len(artists) != 1 || artists[0].Name != "Mike" ||
		artists[0].SongCount != 1 || artists[0].AlbumCount != 1 {
		t.Fatalf("ArtistPage(name,1,1) = %+v total=%d err=%v", artists, total, err)
	}
	artists, _, err = s.ArtistPage(ctx, "", "added", 2, 1)
	if err != nil || len(artists) != 2 || artists[0].Name != "Mike" || artists[1].Name != "Zed" {
		t.Fatalf("ArtistPage(added,2,1) = %+v err=%v", artists, err)
	}

	albums, total, err := s.AlbumPage(ctx, "", "", "name", 1, 1)
	if err != nil || total != 3 || len(albums) != 1 || albums[0].Name != "Mango" {
		t.Fatalf("AlbumPage(name,1,1) = %+v total=%d err=%v", albums, total, err)
	}
	albums, _, err = s.AlbumPage(ctx, "", "", "added", 2, 1)
	if err != nil || len(albums) != 2 || albums[0].Name != "Mango" || albums[1].Name != "Zebra" {
		t.Fatalf("AlbumPage(added,2,1) = %+v err=%v", albums, err)
	}
}

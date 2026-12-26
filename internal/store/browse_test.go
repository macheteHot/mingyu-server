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

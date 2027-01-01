package store

import (
	"context"
	"testing"
)

func TestCleanupTracksFilters(t *testing.T) {
	s := newTestStore(t)
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-a", "周杰伦", "叶惠美")
	seedAlbum(t, s, "al-b", "周杰伦", "十一月的萧邦")
	seedUnlockedTrack(t, s, Track{
		ID: "so-a", LibraryID: int(lib), ArtistID: "ar-周杰伦", AlbumID: "al-a",
		Title: "晴天", ArtistName: "周杰伦", AlbumName: "叶惠美", Year: 2003,
		Genre: "Pop", Duration: 269, Size: 100, Suffix: "m4a",
		FilePath: "a.m4a", OriginType: "example", OriginID: "ex-1", DownloadState: "done",
	})
	seedUnlockedTrack(t, s, Track{
		ID: "so-b", LibraryID: int(lib), ArtistID: "ar-周杰伦", AlbumID: "al-b",
		Title: "夜曲", ArtistName: "周杰伦", AlbumName: "十一月的萧邦", Year: 2005,
		Genre: "Rock", Duration: 226, Size: 100, Suffix: "m4a",
		FilePath: "b.m4a", OriginType: "other", OriginID: "ot-2", DownloadState: "done",
	})
	ctx := context.Background()
	cases := []struct {
		name   string
		filter CleanupFilter
		want   []string
	}{
		{"all", CleanupFilter{}, []string{"so-a", "so-b"}},
		{"free text title", CleanupFilter{Query: "晴天"}, []string{"so-a"}},
		{"free text source", CleanupFilter{Query: "example"}, []string{"so-a"}},
		{"free text origin id", CleanupFilter{Query: "ot-2"}, []string{"so-b"}},
		{"free text genre", CleanupFilter{Query: "rock"}, []string{"so-b"}},
		{"free text path", CleanupFilter{Query: "a.m4a"}, []string{"so-a"}},
		{"source filter", CleanupFilter{Sources: []string{"other"}}, []string{"so-b"}},
		{"multi source", CleanupFilter{Sources: []string{"other", "example"}}, []string{"so-a", "so-b"}},
		{"title", CleanupFilter{Title: "夜曲"}, []string{"so-b"}},
		{"artist", CleanupFilter{Artist: "周杰伦"}, []string{"so-a", "so-b"}},
		{"album", CleanupFilter{Album: "叶惠美"}, []string{"so-a"}},
		{"album artist", CleanupFilter{AlbumArtist: "周杰伦"}, []string{"so-a", "so-b"}},
		{"genre", CleanupFilter{Genre: "pop"}, []string{"so-a"}},
		{"year", CleanupFilter{Year: 2005}, []string{"so-b"}},
		{"pending", CleanupFilter{Status: "pending"}, []string{"so-a", "so-b"}},
		{"no match", CleanupFilter{Sources: []string{"example"}, Year: 2005}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tracks, total, err := s.CleanupTracks(ctx, "clean:", tc.filter, 30, 0)
			if err != nil {
				t.Fatalf("CleanupTracks: %v", err)
			}
			if total != len(tc.want) {
				t.Fatalf("total = %d, want %d", total, len(tc.want))
			}
			got := map[string]bool{}
			for _, tr := range tracks {
				got[tr.ID] = true
			}
			for _, id := range tc.want {
				if !got[id] {
					t.Fatalf("missing %s in %+v", id, tracks)
				}
			}
		})
	}
}

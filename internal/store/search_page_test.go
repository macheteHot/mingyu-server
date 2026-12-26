package store

import (
	"slices"
	"testing"
)

func TestSearchPageEmptyQueryAndSongOffset(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-a", "Artist", "Album")
	for _, spec := range []struct{ id, title string }{
		{"so-b", "Beta"},
		{"so-a", "Alpha"},
		{"so-c", "Gamma"},
	} {
		seedTrack(t, s, Track{
			ID: spec.id, LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-a",
			Title: spec.title, SortTitle: spec.title, Duration: 60, Suffix: "m4a",
			ContentType: "audio/mp4", FilePath: spec.id + ".m4a", DownloadState: "done",
		})
	}
	_, _, tracks, err := s.SearchPage(ctx, "", 0, 0, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ids := trackIDs(tracks); !slices.Equal(ids, []string{"so-a", "so-b"}) {
		t.Fatalf("empty page 1 = %v", ids)
	}
	_, _, tracks, err = s.SearchPage(ctx, "  ", 0, 0, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ids := trackIDs(tracks); !slices.Equal(ids, []string{"so-b", "so-c"}) {
		t.Fatalf("empty page 2 = %v", ids)
	}
	// Non-empty queries also honor the song offset.
	_, _, tracks, err = s.SearchPage(ctx, "a", 0, 0, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 {
		t.Fatalf("non-empty offset = %v", trackIDs(tracks))
	}
}

func trackIDs(tracks []Track) []string {
	out := make([]string, len(tracks))
	for i, t := range tracks {
		out[i] = t.ID
	}
	return out
}

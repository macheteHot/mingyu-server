package store

import (
	"context"
	"testing"
)

func TestDuplicateAlbumRepairQueries(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)

	if err := st.UpsertArtist(ctx, Artist{ID: "ar-a", Name: "A", SortName: "A"}); err != nil {
		t.Fatalf("artist: %v", err)
	}
	if err := st.UpsertArtist(ctx, Artist{ID: "ar-ab", Name: "A;B", SortName: "A;B"}); err != nil {
		t.Fatalf("artist: %v", err)
	}
	if err := st.UpsertAlbum(ctx, Album{ID: "al-1", Name: "Same", ArtistID: "ar-a", CoverArtID: "al-1"}); err != nil {
		t.Fatalf("album: %v", err)
	}
	if err := st.UpsertAlbum(ctx, Album{ID: "al-2", Name: "Same", ArtistID: "ar-ab", CoverArtID: "al-2"}); err != nil {
		t.Fatalf("album: %v", err)
	}
	if err := st.UpsertAlbum(ctx, Album{ID: "al-3", Name: "Other", ArtistID: "ar-a", CoverArtID: "al-3"}); err != nil {
		t.Fatalf("album: %v", err)
	}
	for _, tr := range []Track{
		{ID: "so-1", LibraryID: int(lib), ArtistID: "ar-a", AlbumID: "al-1", Title: "one",
			SortTitle: "one", Suffix: "m4a", ContentType: "audio/mp4", FilePath: "a/1.m4a", DownloadState: "done"},
		{ID: "so-2", LibraryID: int(lib), ArtistID: "ar-ab", AlbumID: "al-2", Title: "two",
			SortTitle: "two", Suffix: "m4a", ContentType: "audio/mp4", FilePath: "a/2.m4a", DownloadState: "done"},
		{ID: "so-3", LibraryID: int(lib), ArtistID: "ar-a", AlbumID: "al-3", Title: "three",
			SortTitle: "three", Suffix: "m4a", ContentType: "audio/mp4", FilePath: "a/3.m4a", DownloadState: "done"},
	} {
		seedTrack(t, st, tr)
	}

	tracks, err := st.TracksInDuplicateAlbums(ctx)
	if err != nil {
		t.Fatalf("duplicates: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("duplicate tracks = %d, want 2", len(tracks))
	}

	// Move one track to the canonical album, then prune what is left empty.
	if err := st.SetTrackLocked(ctx, "so-2", false); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if _, err := st.UpsertTrack(ctx, Track{
		ID: "so-2", LibraryID: int(lib), ArtistID: "ar-a", AlbumID: "al-1", Title: "two",
		SortTitle: "two", Suffix: "m4a", ContentType: "audio/mp4", FilePath: "a/2.m4a", DownloadState: "done",
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := st.RefreshAlbumStats(ctx); err != nil {
		t.Fatalf("stats: %v", err)
	}
	if err := st.PruneEmptyAlbums(ctx); err != nil {
		t.Fatalf("prune albums: %v", err)
	}
	if _, err := st.Album(ctx, "al-2"); err == nil {
		t.Fatal("empty album survived the prune")
	}
	if err := st.PruneOrphanArtists(ctx); err != nil {
		t.Fatalf("prune artists: %v", err)
	}
	if _, err := st.Artist(ctx, "ar-ab"); err == nil {
		t.Fatal("orphan artist survived the prune")
	}
}

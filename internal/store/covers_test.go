package store

import (
	"context"
	"testing"
	"time"
)

func TestAlbumCoverKinds(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	if err := st.UpsertArtist(ctx, Artist{ID: "ar-1", Name: "A", SortName: "A"}); err != nil {
		t.Fatalf("artist: %v", err)
	}
	for _, id := range []string{"al-placeholder", "al-upload", "al-real", "al-pending"} {
		if err := st.UpsertAlbum(ctx, Album{
			ID: id, Name: id, ArtistID: "ar-1", CoverArtID: id, SongCount: 1,
		}); err != nil {
			t.Fatalf("album %s: %v", id, err)
		}
	}
	for _, id := range []string{"al-placeholder", "al-upload", "al-real", "al-pending"} {
		trackID, err := st.UpsertTrack(ctx, Track{
			ID: "so-" + id, LibraryID: int(lib), ArtistID: "ar-1", AlbumID: id,
			Title: "Song", FilePath: id + ".m4a", DownloadState: "done",
		})
		if err != nil {
			t.Fatalf("track %s: %v", id, err)
		}
		if id != "al-pending" {
			if err := st.SetTrackLocked(ctx, trackID, true); err != nil {
				t.Fatalf("lock %s: %v", id, err)
			}
		}
	}
	if got := st.AlbumCoverKind(ctx, "al-placeholder"); got != "" {
		t.Fatalf("new album kind = %q, want empty", got)
	}
	for id, kind := range map[string]string{
		"al-placeholder": CoverPlaceholder,
		"al-upload":      CoverUpload,
		"al-real":        CoverReal,
		"al-pending":     CoverPlaceholder,
	} {
		if err := st.SetAlbumCoverKind(ctx, id, kind); err != nil {
			t.Fatalf("set %s: %v", id, err)
		}
		if got := st.AlbumCoverKind(ctx, id); got != kind {
			t.Fatalf("kind %s = %q, want %q", id, got, kind)
		}
	}

	needing, err := st.AlbumsNeedingCovers(ctx, 10)
	if err != nil {
		t.Fatalf("needing: %v", err)
	}
	if len(needing) != 1 || needing[0].AlbumID != "al-placeholder" {
		t.Fatalf("needing = %+v", needing)
	}
	if n, err := st.CountAlbumsNeedingCovers(ctx); err != nil || n != 1 {
		t.Fatalf("count = %d, %v", n, err)
	}

	// Once every track in the pending album is scraped it enters the queue.
	if err := st.SetTrackLocked(ctx, "so-al-pending", true); err != nil {
		t.Fatal(err)
	}
	needing, err = st.AlbumsNeedingCovers(ctx, 10)
	if err != nil || len(needing) != 2 ||
		needing[0].AlbumID != "al-pending" || needing[1].AlbumID != "al-placeholder" {
		t.Fatalf("needing after scrape = %+v, %v", needing, err)
	}
	if n, err := st.CountAlbumsNeedingCovers(ctx); err != nil || n != 2 {
		t.Fatalf("count after scrape = %d, %v", n, err)
	}

	unknown, err := st.AlbumsWithUnknownCoverKind(ctx, 10)
	if err != nil || len(unknown) != 0 {
		t.Fatalf("unknown = %v, %v", unknown, err)
	}
}

func TestArtistCoverCandidates(t *testing.T) {
	ctx := t.Context()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	for _, a := range []Artist{
		{ID: "ar-a", Name: "A", SortName: "A"},
		{ID: "ar-b", Name: "B", SortName: "B"},
		{ID: "ar-c", Name: "C", SortName: "C"},
		{ID: "ar-pending", Name: "Pending", SortName: "Pending"},
	} {
		if err := st.UpsertArtist(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	for i, artistID := range []string{"ar-a", "ar-a", "ar-b", "ar-c", "ar-pending"} {
		track := Track{ID: "so-" + string(rune('a'+i)), LibraryID: int(lib), ArtistID: artistID,
			Title: "Song", FilePath: "song" + string(rune('a'+i)) + ".m4a", DownloadState: "done"}
		trackID, err := st.UpsertTrack(ctx, track)
		if err != nil {
			t.Fatal(err)
		}
		if artistID != "ar-pending" {
			if err := st.SetTrackLocked(ctx, trackID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.SetArtistCover(ctx, "ar-c"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkArtistCoverAttempt(ctx, "ar-b"); err != nil {
		t.Fatal(err)
	}
	list, err := st.ArtistsNeedingCovers(ctx, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "ar-a" {
		t.Fatalf("candidates = %+v", list)
	}
	// A stale attempt is eligible again after the retry window; unscraped
	// artists stay out of the queue.
	list, err = st.ArtistsNeedingCovers(ctx, "2999-01-01T00:00:00Z")
	if err != nil || len(list) != 2 || list[0].ID != "ar-a" || list[1].ID != "ar-b" {
		t.Fatalf("expired candidates = %+v, %v", list, err)
	}
	// Scraping the pending artist makes it eligible.
	if err := st.SetTrackLocked(ctx, "so-e", true); err != nil {
		t.Fatal(err)
	}
	list, err = st.ArtistsNeedingCovers(ctx, "2999-01-01T00:00:00Z")
	if err != nil || len(list) != 3 || list[2].ID != "ar-pending" {
		t.Fatalf("candidates after scrape = %+v, %v", list, err)
	}
	if err := st.ClearArtistCoverAttempt(ctx, "ar-b"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetArtistCover(ctx, "ar-b"); err != nil {
		t.Fatal(err)
	}
	a, err := st.Artist(ctx, "ar-b")
	if err != nil || a.CoverArtID != "ar-b" {
		t.Fatalf("artist cover = %+v, %v", a, err)
	}
}

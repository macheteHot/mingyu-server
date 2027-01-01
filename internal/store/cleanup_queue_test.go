package store

import (
	"context"
	"testing"
)

func TestCleanupQueuePriorityAndTriggers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-q", "Artist", "Album")
	base := Track{
		LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-q",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "flac",
		ContentType: "audio/flac", FilePath: "a.flac", DownloadState: "done",
	}
	for _, id := range []string{"so-a", "so-b", "so-c"} {
		tr := base
		tr.ID, tr.FilePath = id, id+".flac"
		seedUnlockedTrack(t, s, tr)
	}
	if n, err := s.CleanupQueueCount(ctx); err != nil || n != 3 {
		t.Fatalf("trigger queue count = %d, %v; want 3", n, err)
	}
	// Promote c to playing, a to interactive; b stays background.
	if err := s.EnqueueCleanupTrack(ctx, "so-c", CleanupPriorityPlaying); err != nil {
		t.Fatal(err)
	}
	if err := s.EnqueueCleanupTrack(ctx, "so-a", CleanupPriorityInteractive); err != nil {
		t.Fatal(err)
	}
	items, err := s.NextCleanupQueue(ctx, Now(), 8)
	if err != nil || len(items) != 1 || items[0].Track.ID != "so-c" || items[0].Priority != CleanupPriorityPlaying {
		t.Fatalf("first playing batch = %+v, %v", items, err)
	}
	if err := s.DeleteCleanupQueueItem(ctx, "so-c"); err != nil {
		t.Fatal(err)
	}
	items, err = s.NextCleanupQueue(ctx, Now(), 8)
	if err != nil || len(items) != 1 || items[0].Track.ID != "so-a" || items[0].Priority != CleanupPriorityInteractive {
		t.Fatalf("interactive batch = %+v, %v", items, err)
	}
	item, ahead, ok, err := s.CleanupQueueState(ctx, "so-b")
	if err != nil || !ok || ahead != 1 || item.Priority != CleanupPriorityBackground {
		t.Fatalf("state = %+v ahead=%d ok=%v err=%v", item, ahead, ok, err)
	}
	// Locking removes the queue entry and makes it done.
	if err := s.SetTrackLocked(ctx, "so-b", true); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := s.CleanupQueueState(ctx, "so-b"); err != nil || ok {
		t.Fatalf("locked queue state ok=%v err=%v", ok, err)
	}
	if err := s.SetTrackLocked(ctx, "so-a", false); err != nil {
		t.Fatal(err)
	}
	items, err = s.NextCleanupQueue(ctx, Now(), 8)
	if err != nil || len(items) != 1 || items[0].Track.ID != "so-a" {
		t.Fatalf("after unlock batch = %+v, %v", items, err)
	}
}

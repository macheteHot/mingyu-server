package online

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestTrackProcessingAndPriorities(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	libs, _ := st.Libraries(ctx)
	if err := st.UpsertArtist(ctx, store.Artist{ID: "ar-1", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAlbum(ctx, store.Album{ID: "al-1", Name: "Album", ArtistID: "ar-1", CoverArtID: "al-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertTrack(ctx, store.Track{
		ID: "so-1", LibraryID: int(libs[0].ID), ArtistID: "ar-1", AlbumID: "al-1",
		Title: "Song", SortTitle: "Song", FilePath: "a.flac", Suffix: "flac",
		ContentType: "audio/flac", DownloadState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	svc := &Service{store: st, cleanNotify: make(chan struct{}, 1), cleanActive: map[string]bool{}}
	proc, err := svc.TrackProcessing(ctx, "so-1")
	if err != nil {
		t.Fatal(err)
	}
	if !proc.MetadataPending || proc.State != "metadata_pending" || proc.ShouldWait || proc.Cleanup.State != "paused" || proc.Cleanup.Reason != "model_disabled" {
		t.Fatalf("unscraped processing = %+v", proc)
	}
	svc.PrioritizeTrack(ctx, "so-1", cleanPriorityInteractive)
	_, _, ok, err := st.CleanupQueueState(ctx, "so-1")
	if err != nil || !ok {
		t.Fatalf("queue state ok=%v err=%v", ok, err)
	}
	svc.PromotePlayingTrack(ctx, "so-1")
	item, _, ok, err := st.CleanupQueueState(ctx, "so-1")
	if err != nil || !ok || item.Priority != cleanPriorityPlaying {
		t.Fatalf("playing priority = %+v ok=%v err=%v", item, ok, err)
	}
	if err := st.SetTrackLocked(ctx, "so-1", true); err != nil {
		t.Fatal(err)
	}
	proc, err = svc.TrackProcessing(ctx, "so-1")
	if err != nil || proc.MetadataPending || proc.State != "ready" || proc.ShouldWait || proc.Cleanup.State != "done" {
		t.Fatalf("scraped processing = %+v, %v", proc, err)
	}
}

func TestPluginTrackProcessingStates(t *testing.T) {
	preview := store.PluginTrack{ID: "so-p-1", Source: "example", RemoteID: "abcdefghijk", Prefix: "ex", Title: "Preview", Artist: "Artist", Duration: 120}
	svc := &Service{jobs: map[string]*downloadJob{"ex:abcdefghijk": newDownloadJob()}}
	out := svc.PluginProcessing(preview)
	if out.State != "downloading" || !out.ShouldWait || out.RetryAfterMs != 1500 || out.MetadataPending || out.Cleanup.State != "waiting_download" {
		t.Fatalf("downloading preview = %+v", out)
	}
	idle := &Service{jobs: map[string]*downloadJob{}}
	if out = idle.PluginProcessing(preview); out.State != "preview" || out.ShouldWait || out.MetadataPending {
		t.Fatalf("idle preview = %+v", out)
	}
	failed := preview
	failed.DownloadState = "failed"
	failed.DownloadError = "network down"
	if out = idle.PluginProcessing(failed); out.State != "failed" || out.ShouldWait || out.Error != "network down" {
		t.Fatalf("failed preview = %+v", out)
	}
}

func TestDownloadQueuePriorityLanes(t *testing.T) {
	svc := &Service{
		dlConcurrency: 1,
		dlRunning:     1,
		jobs:          map[string]*downloadJob{},
	}
	normal := svc.startDownload("ex", "normal", false)
	high := svc.startDownload("ex", "high", true)
	if normal == nil || high == nil {
		t.Fatal("expected jobs")
	}
	if len(svc.dlHigh) != 1 || len(svc.dlNormal) != 1 {
		t.Fatalf("queues high=%d normal=%d", len(svc.dlHigh), len(svc.dlNormal))
	}
	// Asking again with priority while an ordinary job is waiting promotes it.
	if got := svc.startDownload("ex", "normal", true); got != normal {
		t.Fatal("existing job not reused")
	}
	if !normal.isPriority() {
		t.Fatal("promoted job lost priority")
	}
	if len(svc.dlHigh) != 2 || len(svc.dlNormal) != 0 {
		t.Fatalf("after promote high=%d normal=%d", len(svc.dlHigh), len(svc.dlNormal))
	}
	if svc.dlHigh[0].id != "normal" || svc.dlHigh[1].id != "high" {
		t.Fatalf("priority order = %q,%q", svc.dlHigh[0].id, svc.dlHigh[1].id)
	}
}

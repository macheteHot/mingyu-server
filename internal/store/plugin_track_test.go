package store

import (
	"context"
	"strings"
	"testing"
)

func TestPluginTrackStableIDUpgrade(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	lib := seedLibrary(t, s)

	pt, err := s.EnsurePluginTrack(ctx, "example", "ex", "remote1", "Temp Title", "Temp Artist", 120)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pt.ID, PluginTrackPrefix) || pt.DownloadState != "preview" {
		t.Fatalf("plugin track = %+v", pt)
	}
	again, err := s.EnsurePluginTrack(ctx, "example", "ex", "remote1", "Updated Title", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != pt.ID || again.Title != "Updated Title" || again.Artist != "Temp Artist" || again.Duration != 120 {
		t.Fatalf("refreshed plugin track = %+v", again)
	}
	if err := s.SetPluginTrackDownloadState(ctx, "example", "remote1", "downloading", ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.PluginTrack(ctx, pt.ID)
	if err != nil || got.DownloadState != "downloading" {
		t.Fatalf("downloading state = %+v err=%v", got, err)
	}

	// Downloading/indexing the same source id reuses the temporary-song id.
	trackID, err := s.UpsertTrack(ctx, Track{
		ID: "so-generated", LibraryID: int(lib), Title: "Temp Title",
		OriginType: "example", OriginID: "remote1", FilePath: "a.flac", DownloadState: "done",
	})
	if err != nil {
		t.Fatal(err)
	}
	if trackID != pt.ID {
		t.Fatalf("downloaded track id = %q, want temporary id %q", trackID, pt.ID)
	}
	if err := s.SetTrackLocked(ctx, trackID, true); err != nil {
		t.Fatal(err)
	}
	after, err := s.EnsurePluginTrack(ctx, "example", "ex", "remote1", "", "", 0)
	if err != nil || after.ID != pt.ID || after.DownloadState != "done" {
		t.Fatalf("resolved downloaded plugin track = %+v err=%v", after, err)
	}
}

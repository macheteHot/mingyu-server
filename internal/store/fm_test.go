package store

import (
	"fmt"
	"testing"
	"time"
)

func TestFMFrequentAndRecentSeeds(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	lib := seedLibrary(t, s)
	seedUser(t, s, "a", "alice")
	seedUser(t, s, "b", "bob")
	if err := s.SyncSourcePrefixes(ctx, []SourcePrefix{{Prefix: "ex", OriginType: "example", Primary: true}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 45; i++ {
		id := fmt.Sprintf("so-%d", i)
		_, err := s.UpsertTrack(ctx, Track{ID: id, Title: id, OriginType: "example", OriginID: fmt.Sprint(i), LibraryID: int(lib), DownloadState: "done"})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.RecordPlay(ctx, "a", id, time.Unix(1700000000+int64(i), 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordPlay(ctx, "a", "ex:0", time.Unix(1600000000, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStar(ctx, "a", "track", "so-44", true); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlay(ctx, "b", "so-0", time.Now()); err != nil {
		t.Fatal(err)
	}
	seeds, err := s.FMSeeds(ctx, "a")
	if err != nil || len(seeds) != 40 {
		t.Fatalf("seeds %v %v", seeds, err)
	}
	if seeds[0].Title != "so-44" || !seeds[0].Starred || seeds[39].Title != "so-0" || seeds[39].PlayCount != 2 || seeds[39].LastPlayed != "2023-11-14" {
		t.Fatalf("sample: %+v", seeds)
	}
}

func TestFMLogLifetime(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	seedUser(t, s, "a", "alice")
	seedUser(t, s, "b", "bob")
	if err := s.PublishFM(ctx, "a", FMMix{}, FMBatch{Log: &FMLog{Response: "secret"}}); err != nil {
		t.Fatal(err)
	}
	m, err := s.FMMix(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	first := m.Batches[0].Changed
	if _, err = s.FMLog(ctx, "b", first); err != ErrNotFound {
		t.Fatal("cross-user log access")
	}
	for range 7 {
		if err = s.PublishFM(ctx, "a", m, FMBatch{}); err != nil {
			t.Fatal(err)
		}
		m, err = s.FMMix(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.FMLog(ctx, "a", first); err != ErrNotFound {
		t.Fatal("expired log retained")
	}
}

func TestFMSeedListeningMetrics(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	lib := seedLibrary(t, s)
	seedUser(t, s, "a", "alice")
	if err := s.UpsertArtist(ctx, Artist{ID: "ar-1", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertAlbum(ctx, Album{ID: "al-1", Name: "Album", ArtistID: "ar-1", CoverArtID: "al-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTrack(ctx, Track{
		ID: "so-1", LibraryID: int(lib), ArtistID: "ar-1", AlbumID: "al-1",
		Title: "Song", SortTitle: "Song", Duration: 100, Suffix: "flac",
		ContentType: "audio/flac", FilePath: "a.flac", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := s.RecordScrobbleV1(ctx, "a", "e1", "so-1", true, now.Add(-time.Hour), 50000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordScrobbleV1(ctx, "a", "e2", "so-1", true, now, 100000); err != nil {
		t.Fatal(err)
	}
	seeds, err := s.FMSeeds(ctx, "a")
	if err != nil || len(seeds) != 1 {
		t.Fatalf("seeds = %+v, %v", seeds, err)
	}
	seed := seeds[0]
	if seed.PlayCount != 2 || seed.CompletedPlays != 2 || seed.AvgListenedSec != 75 ||
		seed.ListenRatio < 0.74 || seed.ListenRatio > 0.76 {
		t.Fatalf("listening seed = %+v", seed)
	}
}

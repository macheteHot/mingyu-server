package online

import (
	"context"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestCacheSongsPrefetchesFMBatchTemporarySongs(t *testing.T) {
	srv, _ := fakePluginServer(t)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	ctx := context.Background()
	user, err := svc.store.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	pt, err := svc.store.EnsurePluginTrack(ctx, "fake", "fk", "song1", "夜曲", "周杰伦", 120)
	if err != nil {
		t.Fatal(err)
	}
	song := store.FMSong{ID: pt.ID, Title: pt.Title, Artist: pt.Artist, Source: "fake"}
	if err := svc.store.PublishFM(ctx, user.ID, store.FMMix{}, store.FMBatch{Songs: []store.FMSong{song}}); err != nil {
		t.Fatal(err)
	}
	dir := svc.cacheDir + "/playback/" + playbackCacheKey("fake", "song1")

	// Cache disabled: reading FM must not prefetch the temporary song.
	if _, err := svc.FM(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if p := findCacheAudio(dir); p != "" {
		t.Fatalf("cache disabled still prefetched playback cache: %s", p)
	}

	// Cache enabled: reading FM prefetches the AI/FM temporary song into the
	// temporary playback cache without downloading it into the library.
	if err := svc.store.SetUserCacheSongs(ctx, user.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.FM(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if p := findCacheAudio(dir); p != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("FM temporary song was not prefetched into playback cache")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := svc.store.Track(ctx, pt.ID); err == nil {
		t.Fatal("cache songs unexpectedly downloaded the temporary song into the library")
	}
}

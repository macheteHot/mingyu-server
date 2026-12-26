package store

import (
	"context"
	"testing"
)

func TestSetStarV1Behavior(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedUser(t, s, "u2", "bob")
	if err := s.SyncSourcePrefixes(ctx, []SourcePrefix{{Prefix: "ex", OriginType: "example", Primary: true}}); err != nil {
		t.Fatal(err)
	}

	seedV1Artist(t, s, "ar-a", "Artist A", "Artist A")
	seedV1Album(t, s, "al-a", "ar-a", "Album A", 2020, "al-a")
	seedV1Track(t, s, lib, Track{
		ID: "so-a", ArtistID: "ar-a", AlbumID: "al-a",
		Title: "A", SortTitle: "a",
	})
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ typ, id string }{
		{"track", "so-a"},
		{"album", "al-a"},
		{"artist", "ar-a"},
	} {
		if err := s.SetStarV1(ctx, "u1", tc.typ, tc.id, true); err != nil {
			t.Fatalf("SetStarV1 star %s %s: %v", tc.typ, tc.id, err)
		}
	}
	if tracks, total, err := s.StarredTracksPage(ctx, "u1", 10, 0); err != nil || total != 1 || len(tracks) != 1 {
		t.Fatalf("starred tracks = %v total=%d err=%v", trackIDs(tracks), total, err)
	}
	if albums, total, err := s.StarredAlbumsPage(ctx, "u1", 10, 0); err != nil || total != 1 || len(albums) != 1 {
		t.Fatalf("starred albums = %v total=%d err=%v", albumIDs(albums), total, err)
	}
	if artists, total, err := s.StarredArtistsPage(ctx, "u1", 10, 0); err != nil || total != 1 || len(artists) != 1 {
		t.Fatalf("starred artists = %v total=%d err=%v", artistIDs(artists), total, err)
	}

	// Star again is idempotent; unstar clears starred_at.
	if err := s.SetStarV1(ctx, "u1", "track", "so-a", true); err != nil {
		t.Fatalf("repeat star: %v", err)
	}
	if err := s.SetStarV1(ctx, "u1", "track", "so-a", false); err != nil {
		t.Fatalf("unstar %v", err)
	}
	if err := s.SetStarV1(ctx, "u1", "track", "so-a", false); err != nil {
		t.Fatalf("repeat unstar: %v", err)
	}
	ann, err := s.Annotations(ctx, "u1", "track", []string{"so-a"})
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-a"].Starred() {
		t.Fatalf("track still starred after unstar: %+v", ann["so-a"])
	}
	if err := s.SetStarV1(ctx, "u1", "album", "al-a", false); err != nil {
		t.Fatal(err)
	}
	if _, total, err := s.StarredAlbumsPage(ctx, "u1", 10, 0); err != nil || total != 0 {
		t.Fatalf("album total after unstar = %d err=%v", total, err)
	}
	if err := s.SetStarV1(ctx, "u1", "artist", "ar-a", false); err != nil {
		t.Fatal(err)
	}
	if _, total, err := s.StarredArtistsPage(ctx, "u1", 10, 0); err != nil || total != 0 {
		t.Fatalf("artist total after unstar = %d err=%v", total, err)
	}

	// Unstarring a canonical track also clears a leftover virtual-origin star.
	seedV1Track(t, s, lib, Track{
		ID: "so-v", ArtistID: "ar-a", AlbumID: "al-a",
		Title: "V", SortTitle: "v",
		OriginType: "example", OriginID: "vid-v",
	})
	if err := s.SetStarV1(ctx, "u1", "track", "ex:vid-v", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStarV1(ctx, "u1", "track", "so-v", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStarV1(ctx, "u1", "track", "so-v", false); err != nil {
		t.Fatal(err)
	}
	ann, err = s.Annotations(ctx, "u1", "track", []string{"so-v", "ex:vid-v"})
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-v"].Starred() || ann["ex:vid-v"].Starred() {
		t.Fatalf("virtual-origin star not cleared: %+v", ann)
	}
}

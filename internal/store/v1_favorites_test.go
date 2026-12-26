package store

import (
	"context"
	"testing"
)

func setV1StarredAt(t *testing.T, s *Store, userID, itemType, itemID, at string) {
	t.Helper()
	if _, err := s.DB().Exec(
		`update annotation set starred_at = ? where user_id = ? and item_type = ? and item_id = ?`,
		at, userID, itemType, itemID); err != nil {
		t.Fatalf("set starred_at %s/%s: %v", itemType, itemID, err)
	}
}

func TestStarredPagesOrderPaginationAndVisibility(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedUser(t, s, "u2", "bob")

	seedV1Artist(t, s, "ar-a", "Artist A", "Artist A")
	seedV1Artist(t, s, "ar-b", "Artist B", "Artist B")
	seedV1Artist(t, s, "ar-m", "Artist Missing", "Artist Missing")

	seedV1Album(t, s, "al-a", "ar-a", "Album A", 2001, "al-a")
	seedV1Album(t, s, "al-b", "ar-b", "Album B", 2002, "al-b")
	seedV1Album(t, s, "al-m", "ar-a", "Album Missing", 2003, "al-m")

	seedV1Track(t, s, lib, Track{ID: "so-a1", ArtistID: "ar-a", AlbumID: "al-a", Title: "A1", SortTitle: "a1"})
	seedV1Track(t, s, lib, Track{ID: "so-a2", ArtistID: "ar-a", AlbumID: "al-a", Title: "A2", SortTitle: "a2"})
	seedV1Track(t, s, lib, Track{ID: "so-b1", ArtistID: "ar-b", AlbumID: "al-b", Title: "B1", SortTitle: "b1"})
	seedV1Track(t, s, lib, Track{ID: "so-m", ArtistID: "ar-m", AlbumID: "al-m", Title: "Gone", SortTitle: "gone"})
	setV1TrackMissing(t, s, "so-m")
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	stars := []struct{ typ, id string }{
		{"track", "so-a1"},
		{"track", "so-a2"},
		{"track", "so-b1"},
		{"track", "so-m"},
		{"album", "al-a"},
		{"album", "al-b"},
		{"album", "al-m"},
		{"artist", "ar-a"},
		{"artist", "ar-b"},
		{"artist", "ar-m"},
	}
	for _, st := range stars {
		if err := s.SetStar(ctx, "u1", st.typ, st.id, true); err != nil {
			t.Fatalf("star %s %s: %v", st.typ, st.id, err)
		}
	}
	setV1StarredAt(t, s, "u1", "track", "so-a1", "2026-01-01T00:00:00Z")
	setV1StarredAt(t, s, "u1", "track", "so-a2", "2026-01-02T00:00:00Z")
	setV1StarredAt(t, s, "u1", "track", "so-b1", "2026-01-03T00:00:00Z")
	setV1StarredAt(t, s, "u1", "track", "so-m", "2026-01-04T00:00:00Z")
	setV1StarredAt(t, s, "u1", "album", "al-a", "2026-01-03T00:00:00Z")
	setV1StarredAt(t, s, "u1", "album", "al-b", "2026-01-04T00:00:00Z")
	setV1StarredAt(t, s, "u1", "album", "al-m", "2026-01-05T00:00:00Z")
	setV1StarredAt(t, s, "u1", "artist", "ar-a", "2026-01-05T00:00:00Z")
	setV1StarredAt(t, s, "u1", "artist", "ar-b", "2026-01-06T00:00:00Z")
	setV1StarredAt(t, s, "u1", "artist", "ar-m", "2026-01-07T00:00:00Z")

	// u2 only stars one track; u1's pages must not leak u2 and vice versa.
	if err := s.SetStar(ctx, "u2", "track", "so-a1", true); err != nil {
		t.Fatal(err)
	}

	tracks, total, err := s.StarredTracksPage(ctx, "u1", 10, 0)
	if err != nil {
		t.Fatalf("StarredTracksPage: %v", err)
	}
	if total != 3 || !equalStrings(trackIDs(tracks), []string{"so-b1", "so-a2", "so-a1"}) {
		t.Fatalf("tracks = %v total=%d, want [so-b1 so-a2 so-a1] total=3", trackIDs(tracks), total)
	}
	if tracks[0].ArtistName != "Artist B" || tracks[0].AlbumName != "Album B" {
		t.Fatalf("joined names = %q/%q", tracks[0].ArtistName, tracks[0].AlbumName)
	}

	page, total, err := s.StarredTracksPage(ctx, "u1", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || !equalStrings(trackIDs(page), []string{"so-a2"}) {
		t.Fatalf("track page = %v total=%d, want [so-a2] total=3", trackIDs(page), total)
	}

	ann, err := s.Annotations(ctx, "u1", "track", trackIDs(tracks))
	if err != nil {
		t.Fatal(err)
	}
	if ann["so-b1"].StarredAt != "2026-01-03T00:00:00Z" || ann["so-a1"].StarredAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("annotations starredAt = %+v", ann)
	}

	albums, total, err := s.StarredAlbumsPage(ctx, "u1", 10, 0)
	if err != nil {
		t.Fatalf("StarredAlbumsPage: %v", err)
	}
	if total != 2 || !equalStrings(albumIDs(albums), []string{"al-b", "al-a"}) {
		t.Fatalf("albums = %v total=%d, want [al-b al-a] total=2", albumIDs(albums), total)
	}
	if albums[0].ArtistName != "Artist B" || albums[0].Year != 2002 {
		t.Fatalf("album = %+v, want ArtistName Artist B year 2002", albums[0])
	}
	albumPage, total, err := s.StarredAlbumsPage(ctx, "u1", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || !equalStrings(albumIDs(albumPage), []string{"al-a"}) {
		t.Fatalf("album page = %v total=%d, want [al-a] total=2", albumIDs(albumPage), total)
	}

	artists, total, err := s.StarredArtistsPage(ctx, "u1", 10, 0)
	if err != nil {
		t.Fatalf("StarredArtistsPage: %v", err)
	}
	if total != 2 || !equalStrings(artistIDs(artists), []string{"ar-b", "ar-a"}) {
		t.Fatalf("artists = %v total=%d, want [ar-b ar-a] total=2", artistIDs(artists), total)
	}
	if artists[0].SongCount != 1 || artists[0].AlbumCount != 1 || artists[0].ID != "ar-b" {
		t.Fatalf("artist stats = %+v", artists[0])
	}
	artistPage, total, err := s.StarredArtistsPage(ctx, "u1", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || !equalStrings(artistIDs(artistPage), []string{"ar-a"}) {
		t.Fatalf("artist page = %v total=%d, want [ar-a] total=2", artistIDs(artistPage), total)
	}

	// u2 only sees their own star.
	u2Tracks, total, err := s.StarredTracksPage(ctx, "u2", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || !equalStrings(trackIDs(u2Tracks), []string{"so-a1"}) {
		t.Fatalf("u2 tracks = %v total=%d", trackIDs(u2Tracks), total)
	}
	if u2Albums, total, err := s.StarredAlbumsPage(ctx, "u2", 10, 0); err != nil || total != 0 || u2Albums == nil || len(u2Albums) != 0 {
		t.Fatalf("u2 albums = %#v total=%d err=%v", u2Albums, total, err)
	}
	if u2Artists, total, err := s.StarredArtistsPage(ctx, "u2", 10, 0); err != nil || total != 0 || u2Artists == nil || len(u2Artists) != 0 {
		t.Fatalf("u2 artists = %#v total=%d err=%v", u2Artists, total, err)
	}

	// Star/unstar are idempotent and update the pages immediately.
	if err := s.SetStar(ctx, "u1", "track", "so-a2", true); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := s.StarredTracksPage(ctx, "u1", 10, 0); total != 3 {
		t.Fatalf("duplicate star changed total to %d", total)
	}
	if err := s.SetStar(ctx, "u1", "track", "so-a2", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStar(ctx, "u1", "track", "so-a2", false); err != nil {
		t.Fatal(err)
	}
	remaining, total, err := s.StarredTracksPage(ctx, "u1", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || !equalStrings(trackIDs(remaining), []string{"so-b1", "so-a1"}) {
		t.Fatalf("remaining = %v total=%d, want [so-b1 so-a1] total=2", trackIDs(remaining), total)
	}
}

func TestStarTargetExists(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)

	seedV1Artist(t, s, "ar-a", "Artist A", "Artist A")
	seedV1Artist(t, s, "ar-m", "Artist Missing", "Artist Missing")
	seedV1Album(t, s, "al-a", "ar-a", "Album A", 2001, "al-a")
	seedV1Album(t, s, "al-m", "ar-m", "Album Missing", 2002, "al-m")
	seedV1Track(t, s, lib, Track{ID: "so-a", ArtistID: "ar-a", AlbumID: "al-a", Title: "A", SortTitle: "a"})
	seedV1Track(t, s, lib, Track{ID: "so-m", ArtistID: "ar-m", AlbumID: "al-m", Title: "M", SortTitle: "m"})
	setV1TrackMissing(t, s, "so-m")
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		typ, id string
		want    bool
	}{
		{"track", "so-a", true},
		{"track", "so-m", false},
		{"track", "so-unknown", false},
		{"album", "al-a", true},
		{"album", "al-m", false},
		{"album", "al-unknown", false},
		{"artist", "ar-a", true},
		{"artist", "ar-m", false},
		{"artist", "ar-unknown", false},
		{"bogus", "so-a", false},
	}
	for _, tc := range cases {
		got, err := s.StarTargetExists(ctx, tc.typ, tc.id)
		if err != nil {
			t.Fatalf("StarTargetExists(%s,%s): %v", tc.typ, tc.id, err)
		}
		if got != tc.want {
			t.Fatalf("StarTargetExists(%s,%s) = %v, want %v", tc.typ, tc.id, got, tc.want)
		}
	}
}

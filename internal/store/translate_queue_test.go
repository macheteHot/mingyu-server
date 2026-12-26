package store

import (
	"context"
	"testing"
)

// Favourites and playlist entries jump the translation queue; everything else
// keeps the newest-first order.
func TestUntranslatedLyricsPrioritisesFavourites(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "u-1", "alice")

	add := func(id, created string) {
		seedTrack(t, st, Track{
			ID: id, LibraryID: int(lib), Title: id, SortTitle: id, Duration: 100,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: id + ".m4a", DownloadState: "done",
		})
		if err := st.SaveLyric(ctx, Lyric{
			TrackID: id, Source: "file", Synced: true,
			Content: "[00:01.00]hello\n", TranslationState: "pending",
		}); err != nil {
			t.Fatalf("lyric %s: %v", id, err)
		}
	}
	add("so-old", "")
	add("so-new", "")
	add("so-star", "")
	add("so-pl", "")
	for id, created := range map[string]string{
		"so-old":  "2026-01-01T00:00:00Z",
		"so-new":  "2026-06-01T00:00:00Z",
		"so-star": "2026-02-01T00:00:00Z",
		"so-pl":   "2026-03-01T00:00:00Z",
	} {
		if _, err := st.DB().Exec(`update track set created_at=? where id=?`, created, id); err != nil {
			t.Fatalf("created_at %s: %v", id, err)
		}
	}

	if err := st.SetStar(ctx, "u-1", "track", "so-star", true); err != nil {
		t.Fatalf("star: %v", err)
	}
	if _, err := st.DB().Exec(
		`insert into playlist (id, owner_id, name, created_at, changed_at) values ('pl-1', 'u-1', 'mix', '', '')`,
	); err != nil {
		t.Fatalf("playlist: %v", err)
	}
	if _, err := st.DB().Exec(
		`insert into playlist_item (playlist_id, track_id) values ('pl-1', 'so-pl')`,
	); err != nil {
		t.Fatalf("playlist item: %v", err)
	}

	tracks, err := st.UntranslatedLyrics(ctx, 10)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	got := make([]string, 0, len(tracks))
	for _, tr := range tracks {
		got = append(got, tr.ID)
	}
	want := []string{"so-star", "so-pl", "so-new", "so-old"}
	if len(got) != len(want) {
		t.Fatalf("queue = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("queue = %v, want %v", got, want)
		}
	}
}

package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestPlaylistSummaryAndSearchMetadata(t *testing.T) {
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "user1", "Alice")
	seedAlbum(t, st, "al-1", "Artist", "Album")
	seedTrack(t, st, Track{ID: "so-a", ArtistID: "ar-Artist", AlbumID: "al-1", LibraryID: int(lib), Title: "A", Duration: 42, OriginType: "example", OriginID: "video", FilePath: "a.mp3", DownloadState: "done"})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	p, err := st.CreatePlaylist(ctx, "user1", "duplicates", []string{"so-a", "deleted", "so-a"})
	if err != nil {
		t.Fatal(err)
	}
	st.DB().SetMaxOpenConns(1)
	list, err := st.OwnedPlaylists(ctx, "user1")
	if err != nil || len(list) != 1 || list[0].OwnerName != "Alice" || list[0].Duration != 84 || list[0].SongCount != 3 {
		t.Fatalf("summary %+v %v", list, err)
	}
	if ids, err := st.PlaylistAlbums(ctx, p.ID); err != nil || !slices.Equal(ids, []string{"al-1"}) {
		t.Fatalf("cover candidates %v %v", ids, err)
	}
	if err := st.SetAICache(ctx, "cache-b", "cached"); err != nil {
		t.Fatal(err)
	}
	rows, err := st.SearchMetadataFor(ctx, []SearchRef{{"example", "video", "a"}, {"other", "video", "cache-b"}, {"example", "video", "a"}})
	if err != nil || len(rows) != 3 || rows[0].ID != "so-a" || rows[0].Artist != "Artist" || rows[1].ID != "" || rows[1].Cached != "cached" || rows[2] != rows[0] {
		t.Fatalf("search metadata: %+v %v", rows, err)
	}
}

func TestLyricRequestPriority(t *testing.T) {
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "u", "Alice")
	ctx := t.Context()
	for _, id := range []string{"ordinary", "favorite", "download", "playing", "manual"} {
		seedTrack(t, st, Track{ID: id, LibraryID: int(lib), Title: id, FilePath: id + ".mp3", DownloadState: "done"})
	}
	if err := st.QueueLyricRequest(ctx, "manual", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetStar(ctx, "u", "track", "favorite", true); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkLyricPending(ctx, "download"); err != nil {
		t.Fatal(err)
	}
	if err := st.TouchLyricRequest(ctx, "playing", 0); err != nil {
		t.Fatal(err)
	}
	tracks, err := st.LocalPendingLyrics(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, tr := range tracks {
		order = append(order, tr.ID)
	}
	if !slices.Equal(order, []string{"playing", "download", "favorite", "ordinary"}) {
		t.Fatal(order)
	}
}

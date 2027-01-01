package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func seedLibrary(t *testing.T, s *Store) int64 {
	t.Helper()
	res, err := s.DB().Exec(
		`insert into library (name, root_path, created_at) values ('t', '/music', ?)`, Now())
	if err != nil {
		t.Fatalf("insert library: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("library id: %v", err)
	}
	return id
}

func seedUser(t *testing.T, s *Store, id, name string) {
	t.Helper()
	if _, err := s.DB().Exec(
		`insert into user (id, username, created_at) values (?, ?, ?)`, id, name, Now()); err != nil {
		t.Fatalf("insert user: %v", err)
	}
}

func seedAlbum(t *testing.T, s *Store, id, artist, name string) {
	t.Helper()
	artistID := "ar-" + artist
	if err := s.UpsertArtist(context.Background(), Artist{ID: artistID, Name: artist, SortName: artist}); err != nil {
		t.Fatalf("insert artist: %v", err)
	}
	if err := s.UpsertAlbum(context.Background(), Album{
		ID: id, Name: name, ArtistID: artistID, ArtistName: artist, CoverArtID: id,
	}); err != nil {
		t.Fatalf("insert album: %v", err)
	}
}

func seedTrack(t *testing.T, s *Store, t2 Track) {
	t.Helper()
	id, err := s.UpsertTrack(context.Background(), t2)
	if err != nil {
		t.Fatalf("insert track %s: %v", t2.ID, err)
	}
	if err := s.SetTrackLocked(context.Background(), id, true); err != nil {
		t.Fatalf("lock track %s: %v", t2.ID, err)
	}
}

// seedUnlockedTrack inserts a track that is still waiting for metadata cleanup.
func seedUnlockedTrack(t *testing.T, s *Store, t2 Track) {
	t.Helper()
	if _, err := s.UpsertTrack(context.Background(), t2); err != nil {
		t.Fatalf("insert track %s: %v", t2.ID, err)
	}
}

// albumIDs reduces an album list to its ids, in order.
func albumIDs(albums []Album) []string {
	out := make([]string, len(albums))
	for i, a := range albums {
		out[i] = a.ID
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAlbumListRecentFrequentStarred(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")

	seedAlbum(t, s, "al-a", "Artist A", "A")
	seedAlbum(t, s, "al-b", "Artist B", "B")
	seedAlbum(t, s, "al-c", "Artist C", "C") // never played, never starred

	base := Track{LibraryID: int(lib), ArtistID: "ar-Artist A", Title: "x", SortTitle: "x",
		Duration: 60, Suffix: "m4a", ContentType: "audio/mp4", DownloadState: "done"}
	t1 := base
	t1.ID, t1.AlbumID, t1.FilePath = "so-a", "al-a", "a.m4a"
	seedTrack(t, s, t1)
	t2 := base
	t2.ID, t2.AlbumID, t2.FilePath = "so-b", "al-b", "b.m4a"
	seedTrack(t, s, t2)
	t3 := base
	t3.ID, t3.AlbumID, t3.FilePath = "so-c", "al-c", "c.m4a"
	seedTrack(t, s, t3)
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatalf("refresh stats: %v", err)
	}

	start := time.Now().Add(-time.Hour)
	if err := s.RecordPlay(ctx, "u1", "so-a", start); err != nil {
		t.Fatalf("record play a: %v", err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-b", start.Add(10*time.Minute)); err != nil {
		t.Fatalf("record play b1: %v", err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-b", start.Add(20*time.Minute)); err != nil {
		t.Fatalf("record play b2: %v", err)
	}

	recent, err := s.AlbumList(ctx, "u1", "recent", 10, 0, 0, 0, "")
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if want := []string{"al-b", "al-a"}; !equalStrings(albumIDs(recent), want) {
		t.Fatalf("recent = %v, want %v", albumIDs(recent), want)
	}

	frequent, err := s.AlbumList(ctx, "u1", "frequent", 10, 0, 0, 0, "")
	if err != nil {
		t.Fatalf("frequent: %v", err)
	}
	if want := []string{"al-b", "al-a"}; !equalStrings(albumIDs(frequent), want) {
		t.Fatalf("frequent = %v, want %v", albumIDs(frequent), want)
	}

	if err := s.SetStar(ctx, "u1", "album", "al-a", true); err != nil {
		t.Fatalf("star album: %v", err)
	}
	starred, err := s.AlbumList(ctx, "u1", "starred", 10, 0, 0, 0, "")
	if err != nil {
		t.Fatalf("starred: %v", err)
	}
	if want := []string{"al-a"}; !equalStrings(albumIDs(starred), want) {
		t.Fatalf("starred = %v, want %v", albumIDs(starred), want)
	}

	// Another user's plays must not leak into this list.
	seedUser(t, s, "u2", "bob")
	other, err := s.AlbumList(ctx, "u2", "recent", 10, 0, 0, 0, "")
	if err != nil {
		t.Fatalf("recent u2: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("u2 recent = %v, want empty", albumIDs(other))
	}
}

// A downloaded track that is renamed or moved gets a new path hash. The origin
// index must merge it back into the existing row, so playlists and annotations
// keep pointing at the same id.
func TestUpsertTrackKeepsIDWhenFileMoves(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedAlbum(t, s, "al-a", "Artist A", "A")

	base := Track{LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", DownloadState: "done",
		OriginType: "example", OriginID: "abc123"}

	old := base
	old.ID, old.FilePath = "so-old", "Artist A/Song [abc123].m4a"
	seedTrack(t, s, old)
	if err := s.RecordPlay(ctx, "u1", "so-old", time.Now()); err != nil {
		t.Fatalf("record play: %v", err)
	}

	// The user reorganised the library: same file, new relative path.
	if err := s.ResetMissing(ctx, int(lib)); err != nil {
		t.Fatalf("reset missing: %v", err)
	}
	moved := base
	moved.ID, moved.FilePath = "so-new", "A/Song [abc123].m4a"
	seedTrack(t, s, moved)

	got, err := s.TrackByOrigin(ctx, "example", "abc123")
	if err != nil {
		t.Fatalf("track by origin: %v", err)
	}
	if got.ID != "so-old" {
		t.Fatalf("id = %q, want so-old (stable across moves)", got.ID)
	}
	if got.FilePath != "A/Song [abc123].m4a" {
		t.Fatalf("file path = %q, want the new path", got.FilePath)
	}
	if got.Missing {
		t.Fatal("track still flagged missing after the move")
	}

	var rows int
	if err := s.DB().QueryRow(`select count(*) from track where origin_id = 'abc123'`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}

	ann, err := s.Annotations(ctx, "u1", "track", []string{"so-old"})
	if err != nil {
		t.Fatalf("annotations: %v", err)
	}
	if ann["so-old"].PlayCount != 1 {
		t.Fatalf("play count = %d, want 1 kept under the old id", ann["so-old"].PlayCount)
	}
}

// Cleanup and the organizer deliberately keep the row id while changing tags
// and the file path. A playlist created before either job must keep pointing at
// the same track.
func TestUpsertTrackReturnsCanonicalIDAndKeepsPlaylist(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedAlbum(t, s, "al-a", "Artist A", "A")

	base := Track{LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", DownloadState: "done",
		OriginType: "example", OriginID: "abc123"}

	old := base
	old.ID, old.FilePath = "so-old", "Artist A/Song [abc123].m4a"
	seedTrack(t, s, old)
	if _, err := s.CreatePlaylist(ctx, "u1", "p", []string{"so-old"}); err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-old", time.Now()); err != nil {
		t.Fatalf("record play: %v", err)
	}

	// Re-index after cleanup/organize: new metadata and path, same origin.
	moved := base
	moved.ID, moved.FilePath = "so-new", "Artist A/Album/01 Cleaned Song.m4a"
	moved.Title, moved.SortTitle, moved.TrackNo = "Cleaned Song", "Cleaned Song", 1
	id, err := s.UpsertTrack(ctx, moved)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if id != "so-old" {
		t.Fatalf("upsert id = %q, want so-old", id)
	}

	got, err := s.Track(ctx, "so-old")
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if got.Title != "Cleaned Song" || got.FilePath != moved.FilePath {
		t.Fatalf("track = %+v, want cleaned metadata on the old id", got)
	}

	playlists, err := s.Playlists(ctx, "u1")
	if err != nil || len(playlists) != 1 {
		t.Fatalf("playlists = %v, %v", playlists, err)
	}
	ids, err := s.PlaylistTrackIDs(ctx, playlists[0].ID)
	if err != nil {
		t.Fatalf("playlist ids: %v", err)
	}
	if len(ids) != 1 || ids[0] != "so-old" {
		t.Fatalf("playlist ids = %v, want [so-old]", ids)
	}

	ann, err := s.Annotations(ctx, "u1", "track", []string{"so-old"})
	if err != nil {
		t.Fatalf("annotations: %v", err)
	}
	if ann["so-old"].PlayCount != 1 {
		t.Fatalf("play count = %d, want 1", ann["so-old"].PlayCount)
	}

	var rows int
	if err := s.DB().QueryRow(`select count(*) from track where origin_id = 'abc123'`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}
}

// A re-index that only knows the file path must still update the existing row
// instead of failing the unique path index and creating a second id.
func TestUpsertTrackPathConflictKeepsID(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedAlbum(t, s, "al-a", "Artist A", "A")

	base := Track{LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", DownloadState: "done",
		FilePath: "Artist A/Album/Song.m4a"}
	old := base
	old.ID = "so-old"
	seedTrack(t, s, old)
	if _, err := s.CreatePlaylist(ctx, "u1", "p", []string{"so-old"}); err != nil {
		t.Fatalf("create playlist: %v", err)
	}

	reindexed := base
	reindexed.ID = "so-new"
	reindexed.Title, reindexed.SortTitle = "Cleaned", "Cleaned"
	id, err := s.UpsertTrack(ctx, reindexed)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if id != "so-old" {
		t.Fatalf("upsert id = %q, want so-old", id)
	}
	got, err := s.Track(ctx, "so-old")
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if got.Title != "Cleaned" {
		t.Fatalf("title = %q, want Cleaned", got.Title)
	}

	playlists, err := s.Playlists(ctx, "u1")
	if err != nil || len(playlists) != 1 {
		t.Fatalf("playlists = %v, %v", playlists, err)
	}
	ids, err := s.PlaylistTrackIDs(ctx, playlists[0].ID)
	if err != nil {
		t.Fatalf("playlist ids: %v", err)
	}
	if len(ids) != 1 || ids[0] != "so-old" {
		t.Fatalf("playlist ids = %v, want [so-old]", ids)
	}
}

// A file moved outside the app loses its [id] suffix. Reconciliation keeps the
// old row id; it must also keep the old origin instead of clearing it.
func TestReplaceMovedTrackKeepsOrigin(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-a", "Artist A", "A")

	old := Track{ID: "so-old", LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", FilePath: "old.m4a",
		OriginType: "example", OriginID: "abc123", DownloadState: "done"}
	seedTrack(t, s, old)

	moved := Track{ID: "so-new", LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", FilePath: "new.m4a", DownloadState: "done"}
	if err := s.ReplaceMovedTrack(ctx, old.ID, moved); err != nil {
		t.Fatalf("replace: %v", err)
	}

	got, err := s.Track(ctx, old.ID)
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if got.FilePath != "new.m4a" {
		t.Fatalf("path = %q, want new.m4a", got.FilePath)
	}
	if got.OriginType != "example" || got.OriginID != "abc123" {
		t.Fatalf("origin = %s/%s, want example/abc123", got.OriginType, got.OriginID)
	}
}

func TestSearchMatchesAliases(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-a", "陳慧嫻", "千千闕歌")
	seedTrack(t, s, Track{
		ID: "so-trad", LibraryID: int(lib), ArtistID: "ar-陳慧嫻", AlbumID: "al-a",
		Title: "千千闕歌", SortTitle: "千千闕歌", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", FilePath: "a.m4a", DownloadState: "done",
	})
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatalf("refresh album stats: %v", err)
	}

	artists, albums, tracks, err := s.Search(ctx, "千千阙歌", 10, 10, 10)
	if err != nil {
		t.Fatalf("search title alias: %v", err)
	}
	if !hasTrack(tracks, "so-trad") || !hasAlbum(albums, "al-a") {
		t.Fatalf("search title alias = artists %v albums %v tracks %v", artists, albums, tracks)
	}

	artists, _, tracks, err = s.Search(ctx, "陈慧娴", 10, 10, 10)
	if err != nil {
		t.Fatalf("search artist alias: %v", err)
	}
	if !hasArtist(artists, "ar-陳慧嫻") || !hasTrack(tracks, "so-trad") {
		t.Fatalf("search artist alias = artists %v tracks %v", artists, tracks)
	}

	// The original Traditional text still matches.
	_, _, tracks, err = s.Search(ctx, "千千闕歌", 10, 10, 10)
	if err != nil {
		t.Fatalf("search traditional: %v", err)
	}
	if !hasTrack(tracks, "so-trad") {
		t.Fatalf("search traditional tracks = %v", tracks)
	}
}

func TestBackfillAliases(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	if _, err := s.DB().Exec(
		`insert into artist (id, name) values ('ar-trad', '陳慧嫻')`); err != nil {
		t.Fatalf("insert artist: %v", err)
	}
	if _, err := s.DB().Exec(
		`insert into album (id, name, artist_id) values ('al-trad', '千千闕歌', 'ar-trad')`); err != nil {
		t.Fatalf("insert album: %v", err)
	}
	if _, err := s.DB().Exec(
		`insert into track (id, library_id, artist_id, album_id, title) values ('so-trad', ?, 'ar-trad', 'al-trad', '千千闕歌')`,
		lib); err != nil {
		t.Fatalf("insert track: %v", err)
	}
	if err := s.BackfillAliases(ctx); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	var artistAlias, albumAlias, trackAlias string
	if err := s.DB().QueryRow(`select alias from artist where id = 'ar-trad'`).Scan(&artistAlias); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`select alias from album where id = 'al-trad'`).Scan(&albumAlias); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`select alias from track where id = 'so-trad'`).Scan(&trackAlias); err != nil {
		t.Fatal(err)
	}
	if artistAlias != "陈慧娴" || albumAlias != "千千阙歌" || trackAlias != "千千阙歌" {
		t.Fatalf("aliases = %q, %q, %q", artistAlias, albumAlias, trackAlias)
	}
}

func hasArtist(list []Artist, id string) bool {
	for _, a := range list {
		if a.ID == id {
			return true
		}
	}
	return false
}

func hasAlbum(list []Album, id string) bool {
	for _, a := range list {
		if a.ID == id {
			return true
		}
	}
	return false
}

func hasTrack(list []Track, id string) bool {
	for _, t := range list {
		if t.ID == id {
			return true
		}
	}
	return false
}

func TestDeleteTrackRemovesRelations(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedUser(t, s, "u1", "alice")
	seedAlbum(t, s, "al-a", "Artist A", "A")

	track := Track{
		ID: "so-del", LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", FilePath: "A/Song.m4a", DownloadState: "done",
	}
	seedTrack(t, s, track)

	if _, err := s.CreatePlaylist(ctx, "u1", "p", []string{"so-del"}); err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if err := s.RecordPlay(ctx, "u1", "so-del", time.Now()); err != nil {
		t.Fatalf("record play: %v", err)
	}
	if err := s.SaveQueue(ctx, "u1", []string{"so-del"}, "so-del", 0); err != nil {
		t.Fatalf("save queue: %v", err)
	}

	if err := s.DeleteTrack(ctx, "so-del"); err != nil {
		t.Fatalf("delete track: %v", err)
	}

	for _, query := range []string{
		`select count(*) from track where id = 'so-del'`,
		`select count(*) from playlist_item where track_id = 'so-del'`,
		`select count(*) from annotation where item_id = 'so-del'`,
		`select count(*) from play_queue where track_id = 'so-del'`,
	} {
		var n int
		if err := s.DB().QueryRow(query).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		if n != 0 {
			t.Fatalf("%s = %d, want 0", query, n)
		}
	}

	q, err := s.Queue(ctx, "u1")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if q.Current != "" || len(q.IDs) != 0 {
		t.Fatalf("queue = %+v, want empty", q)
	}

	if err := s.DeleteTrack(ctx, "so-del"); err != ErrNotFound {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestArtistNameLikeDoesNotUseLongerUploaderName(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	long := "脏手指·《舞女泪》这现场音乐太洗脑了"
	if err := s.UpsertArtist(ctx, Artist{ID: "ar-long", Name: long, SortName: long}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertArtist(ctx, Artist{ID: "ar-clean", Name: "周杰倫", SortName: "周杰倫"}); err != nil {
		t.Fatal(err)
	}

	if got, ok := s.ArtistNameLike(ctx, "脏手指"); ok {
		t.Fatalf("ArtistNameLike(脏手指) = %q, want no match", got)
	}
	if got, ok := s.ArtistNameLike(ctx, "周杰倫"); !ok || got != "周杰倫" {
		t.Fatalf("ArtistNameLike(周杰倫) = %q, %v", got, ok)
	}
	if _, ok := s.ArtistNameLike(ctx, "周杰伦"); ok {
		t.Fatal("ArtistNameLike should not match a different spelling")
	}
}

func TestLockedTrackSkippedByCleanup(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-lock", "Artist", "Album")
	track := Track{
		ID: "so-lock", LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-lock",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", FilePath: "Artist/Album/Song.m4a",
		OriginType: "example", OriginID: "lock-test", DownloadState: "done",
	}
	seedUnlockedTrack(t, s, track)

	if n, err := s.CountUncleaned(ctx, "v1:"); err != nil || n != 1 {
		t.Fatalf("CountUncleaned before lock = %d, %v", n, err)
	}
	if err := s.SetTrackLocked(ctx, "so-lock", true); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if n, err := s.CountUncleaned(ctx, "v1:"); err != nil || n != 0 {
		t.Fatalf("CountUncleaned after lock = %d, %v", n, err)
	}
	if tracks, err := s.UncleanedTracks(ctx, "v1:", 10); err != nil || len(tracks) != 0 {
		t.Fatalf("UncleanedTracks after lock = %v, %v", tracks, err)
	}

	// A scan/upsert must not clear the lock.
	seedUnlockedTrack(t, s, track)
	got, err := s.Track(ctx, "so-lock")
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if !got.Locked {
		t.Fatal("lock was cleared by UpsertTrack")
	}
}

func TestTrackNotePreservedByUpsert(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-note", "Artist", "Album")
	track := Track{
		ID: "so-note", LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-note",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", FilePath: "Artist/Album/Song.m4a",
		OriginType: "example", OriginID: "note-test", DownloadState: "done",
	}
	seedTrack(t, s, track)
	if err := s.SetTrackNote(ctx, "so-note", "manual note"); err != nil {
		t.Fatalf("set note: %v", err)
	}
	seedTrack(t, s, track)
	got, err := s.Track(ctx, "so-note")
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if got.Note != "manual note" {
		t.Fatalf("note = %q, want manual note", got.Note)
	}
	if err := s.SetTrackNoteIfEmpty(ctx, "so-note", "overwrite"); err != nil {
		t.Fatalf("set note if empty: %v", err)
	}
	got, _ = s.Track(ctx, "so-note")
	if got.Note != "manual note" {
		t.Fatalf("note was overwritten: %q", got.Note)
	}
}

func TestAllCandidatesExcludesStagingAndMarkMissing(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-cand", "Artist", "Album")

	base := Track{LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-cand",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "m4a",
		ContentType: "audio/mp4", DownloadState: "done"}
	regular := base
	regular.ID, regular.FilePath = "so-regular", "Artist/Album/Song.m4a"
	staged := base
	staged.ID, staged.FilePath = "so-staged", ".incoming/ot-id/Song.m4a"
	online := base
	online.ID, online.FilePath = "so-online", ""
	seedTrack(t, s, regular)
	seedTrack(t, s, staged)
	seedTrack(t, s, online)

	candidates, err := s.AllCandidates(ctx, int(lib))
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].ID != "so-regular" {
		t.Fatalf("AllCandidates = %+v, want only the regular file", candidates)
	}
	if err := s.MarkMissing(ctx, []string{"so-regular"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Track(ctx, "so-regular"); err != ErrNotFound {
		t.Fatalf("Track after MarkMissing = %v, want ErrNotFound", err)
	}
}

func TestSearchRequiresAllTokens(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedAlbum(t, st, "al-eagles", "Eagles", "The Long Run")
	seedAlbum(t, st, "al-carp", "Carpenters", "Gold")
	seedAlbum(t, st, "al-brit", "Britney Spears", "The Singles Collection")
	seedAlbum(t, st, "al-jay", "周杰伦", "七里香")

	mk := func(id, title, artist, album, albumID string) {
		seedTrack(t, st, Track{
			ID: id, LibraryID: int(lib), ArtistID: artist, AlbumID: albumID,
			Title: title, SortTitle: title, Duration: 100, Suffix: "m4a",
			ContentType: "audio/mp4", FilePath: id + ".m4a", DownloadState: "done",
		})
	}
	mk("so-long", "The Long Run", "ar-Eagles", "The Long Run", "al-eagles")
	mk("so-close", "(They Long To Be) Close To You", "ar-Carpenters", "Gold", "al-carp")
	mk("so-baby", "...Baby One More Time", "ar-Britney Spears", "The Singles Collection", "al-brit")
	mk("so-yequ", "夜曲", "ar-周杰伦", "七里香", "al-jay")

	_, _, tracks, err := st.Search(ctx, "The Long Run", 10, 10, 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(tracks) == 0 || tracks[0].ID != "so-long" {
		t.Fatalf("tracks = %+v, want The Long Run first", tracks)
	}
	for _, track := range tracks {
		if track.ID == "so-close" || track.ID == "so-baby" {
			t.Fatalf("OR-style match leaked in: %s", track.ID)
		}
	}

	// Tokens may match different fields: 夜曲 in the title, 周杰伦 in the artist.
	_, _, tracks, err = st.Search(ctx, "夜曲 周杰伦", 10, 10, 10)
	if err != nil {
		t.Fatalf("search chinese: %v", err)
	}
	if len(tracks) != 1 || tracks[0].ID != "so-yequ" {
		t.Fatalf("tracks = %+v, want 夜曲", tracks)
	}
}

// A pasted internal id returns that song without a text search.
func TestSearchByTrackID(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedTrack(t, st, Track{
		ID: "so-0123456789abcdef", LibraryID: int(lib), Title: "夜曲", SortTitle: "夜曲",
		Duration: 226, Suffix: "m4a", ContentType: "audio/mp4",
		FilePath: "A/B/01.m4a", DownloadState: "done",
	})
	_, _, tracks, err := st.Search(ctx, "so-0123456789abcdef", 0, 0, 20)
	if err != nil || len(tracks) != 1 || tracks[0].ID != "so-0123456789abcdef" {
		t.Fatalf("search by id = %+v, %v", tracks, err)
	}
	if _, _, tracks, err := st.Search(ctx, "so-missing", 0, 0, 20); err != nil || len(tracks) != 0 {
		t.Fatalf("unknown id = %+v, %v", tracks, err)
	}
}

func TestUnscrapedHiddenUntilLockedOrIngested(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-pending", "Artist", "Pending Album")
	seedUnlockedTrack(t, s, Track{
		ID: "so-pending", LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-pending",
		Title: "Pending Song", SortTitle: "Pending Song", Duration: 60, Suffix: "flac",
		ContentType: "audio/flac", FilePath: "Artist/Pending Album/Song.flac", DownloadState: "done",
	})
	if err := s.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}
	if tracks, total, err := s.SongPage(ctx, "", "", "", "", "", 10, 0); err != nil || total != 0 || len(tracks) != 0 {
		t.Fatalf("pending song visible = %v total=%d err=%v", tracks, total, err)
	}
	if _, _, tracks, err := s.Search(ctx, "Pending", 0, 0, 10); err != nil || len(tracks) != 0 {
		t.Fatalf("pending search = %v, %v", tracks, err)
	}
	if n, err := s.TrackCount(ctx); err != nil || n != 0 {
		t.Fatalf("TrackCount = %d, %v", n, err)
	}
	if _, _, ok, err := s.CleanupQueueState(ctx, "so-pending"); err != nil || !ok {
		t.Fatalf("pending track not queued: ok=%v err=%v", ok, err)
	}

	locked, err := s.LockTracks(ctx, []string{"so-pending"})
	if err != nil || locked != 1 {
		t.Fatalf("LockTracks = %d, %v", locked, err)
	}
	if _, _, ok, err := s.CleanupQueueState(ctx, "so-pending"); err != nil || ok {
		t.Fatalf("ingested track still queued: ok=%v err=%v", ok, err)
	}
	album, err := s.Album(ctx, "al-pending")
	if err != nil || album.SongCount != 1 {
		t.Fatalf("album stats after ingest = %+v, %v", album, err)
	}
	if _, _, tracks, err := s.Search(ctx, "Pending", 0, 0, 10); err != nil || len(tracks) != 1 {
		t.Fatalf("ingested search = %v, %v", tracks, err)
	}
}

func TestUncleanedTracksSinceAndBeforeBaseline(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	lib := seedLibrary(t, s)
	seedAlbum(t, s, "al-auto", "Artist", "Album")
	base := Track{
		LibraryID: int(lib), ArtistID: "ar-Artist", AlbumID: "al-auto",
		Title: "Song", SortTitle: "Song", Duration: 60, Suffix: "flac",
		ContentType: "audio/flac", DownloadState: "done", OriginType: "example",
	}
	oldTrack := base
	oldTrack.ID, oldTrack.OriginID, oldTrack.FilePath = "so-old", "old", "old.flac"
	seedUnlockedTrack(t, s, oldTrack)
	newTrack := base
	newTrack.ID, newTrack.OriginID, newTrack.FilePath = "so-new", "new", "new.flac"
	seedUnlockedTrack(t, s, newTrack)
	local := base
	local.ID, local.OriginType, local.OriginID, local.FilePath = "so-local", "", "", "local.flac"
	seedUnlockedTrack(t, s, local)
	if _, err := s.DB().Exec(`update track set created_at = ? where id = ?`, "2026-01-01T00:00:00Z", "so-old"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`update track set created_at = ? where id = ?`, "2026-02-01T00:00:00Z", "so-new"); err != nil {
		t.Fatal(err)
	}

	const baseline = "2026-01-15T00:00:00Z"
	if n, err := s.CountUncleaned(ctx, "v1:"); err != nil || n != 2 {
		t.Fatalf("CountUncleaned = %d, %v; want 2", n, err)
	}
	if n, err := s.CountUncleanedSince(ctx, "v1:", baseline); err != nil || n != 1 {
		t.Fatalf("CountUncleanedSince = %d, %v; want 1", n, err)
	}
	if n, err := s.CountUncleanedBefore(ctx, "v1:", baseline); err != nil || n != 1 {
		t.Fatalf("CountUncleanedBefore = %d, %v; want 1", n, err)
	}
	fresh, err := s.UncleanedTracksSince(ctx, "v1:", baseline, 10)
	if err != nil || len(fresh) != 1 || fresh[0].ID != "so-new" {
		t.Fatalf("UncleanedTracksSince = %+v, %v", fresh, err)
	}
	backlog, err := s.UncleanedTracksBefore(ctx, "v1:", baseline, 10)
	if err != nil || len(backlog) != 1 || backlog[0].ID != "so-old" {
		t.Fatalf("UncleanedTracksBefore = %+v, %v", backlog, err)
	}
}

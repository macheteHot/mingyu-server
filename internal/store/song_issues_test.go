package store

import (
	"testing"
	"time"
)

func TestSongIssueReportAndHistoryReset(t *testing.T) {
	st := newTestStore(t)
	ctx := t.Context()
	u1, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	u2, err := st.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SyncLibraries(ctx, []LibrarySpec{{Name: "music", Path: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	libs, err := st.Libraries(ctx)
	if err != nil || len(libs) == 0 {
		t.Fatalf("libraries = %v err=%v", libs, err)
	}
	if err := st.UpsertArtist(ctx, Artist{ID: "ar-1", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAlbum(ctx, Album{ID: "al-1", Name: "Album", ArtistID: "ar-1", ArtistName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if id, err := st.UpsertTrack(ctx, Track{
		ID: "so-1", LibraryID: int(libs[0].ID), ArtistID: "ar-1", AlbumID: "al-1",
		Title: "Song", SortTitle: "Song", FilePath: "a/song.mp3", Suffix: "mp3",
		Duration: 100, DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetStar(ctx, u1.ID, "track", "so-1", true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetStar(ctx, u2.ID, "track", "so-1", false); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{u1.ID, u2.ID} {
		if err := st.RecordPlay(ctx, uid, "so-1", time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RecordPlaybackEvent(ctx, uid, "e1", "so-1", true, time.Now(), 1000); err != nil {
			t.Fatal(err)
		}
	}

	issueID, err := st.ReportSongIssue(ctx, "so-1", u1.ID, "wrong audio")
	if err != nil {
		t.Fatal(err)
	}
	if id, err := st.ReportSongIssue(ctx, "so-1", u2.ID, "also wrong"); err != nil || id != issueID {
		t.Fatalf("second report id=%q err=%v", id, err)
	}
	issues, err := st.ListSongIssues(ctx, SongIssueOpen, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || issues[0].ReportCount != 2 || issues[0].TrackTitle != "Song" {
		t.Fatalf("issues = %+v", issues)
	}

	events, annotations, err := st.ResetTrackListeningHistory(ctx, "so-1")
	if err != nil {
		t.Fatal(err)
	}
	if events != 2 || annotations != 2 {
		t.Fatalf("reset counts events=%d annotations=%d", events, annotations)
	}
	var playCount int
	var starred string
	if err := st.DB().QueryRow(`select play_count, starred_at from annotation where user_id = ? and item_type='track' and item_id='so-1'`, u1.ID).Scan(&playCount, &starred); err != nil {
		t.Fatal(err)
	}
	if playCount != 0 || starred == "" {
		t.Fatalf("favorite annotation playCount=%d starred=%q", playCount, starred)
	}
	var remainingAnnotations int
	if err := st.DB().QueryRow(`select count(*) from annotation where item_type='track' and item_id='so-1'`).Scan(&remainingAnnotations); err != nil {
		t.Fatal(err)
	}
	if remainingAnnotations != 1 {
		t.Fatalf("unstarred annotation was not removed: %d", remainingAnnotations)
	}
	if err := st.ResolveTrackSongIssues(ctx, "so-1", SongIssueResolved); err != nil {
		t.Fatal(err)
	}
	issues, err = st.ListSongIssues(ctx, SongIssueOpen, 10)
	if err != nil || len(issues) != 0 {
		t.Fatalf("open issues after resolve = %+v err=%v", issues, err)
	}
}

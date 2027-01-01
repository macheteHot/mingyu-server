package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAudioQualityQueueTriggeredByMD5(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "quality.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	res, err := st.DB().Exec(`insert into library(name, root_path, created_at) values('test','/music','')`)
	if err != nil {
		t.Fatal(err)
	}
	libID, _ := res.LastInsertId()
	id, err := st.UpsertTrack(ctx, Track{
		ID: "so-q1", LibraryID: int(libID), Title: "Song", SortTitle: "Song",
		Duration: 120, Suffix: "flac", Codec: "flac", BitRate: 850, FilePath: "a.flac",
		FileMD5: "md5-a", DownloadState: "done",
	})
	if err != nil || id != "so-q1" {
		t.Fatalf("upsert = %q, %v", id, err)
	}
	if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	q, err := st.AudioQuality(ctx, id)
	if err != nil || q.Status != AudioQualityQueued || q.AudioMD5 != "md5-a" || q.Priority != 10 {
		t.Fatalf("queued row = %+v, %v", q, err)
	}
	if _, err := st.DB().Exec(`update audio_quality set status='done', verdict='genuine', label='真无损' where track_id=?`, id); err != nil {
		t.Fatal(err)
	}
	// Same md5 = same audio content: metadata updates must not reset the result.
	gotID, err := st.UpsertTrack(ctx, Track{
		ID: id, LibraryID: int(libID), Title: "Song renamed", SortTitle: "Song renamed",
		Duration: 120, Suffix: "flac", Codec: "flac", BitRate: 850, FilePath: "a.flac",
		FileMD5: "md5-a", DownloadState: "done",
	})
	if err != nil || gotID != id {
		t.Fatalf("same md5 upsert = %q, %v", gotID, err)
	}
	q, err = st.AudioQuality(ctx, id)
	if err != nil || q.Status != AudioQualityDone || q.Verdict != AudioQualityGenuine {
		t.Fatalf("same md5 reset row: %+v, %v", q, err)
	}
	// Different md5 = replaced audio content: queued as a fresh task.
	if _, err := st.UpsertTrack(ctx, Track{
		ID: id, LibraryID: int(libID), Title: "Song renamed", SortTitle: "Song renamed",
		Duration: 121, Suffix: "flac", Codec: "flac", BitRate: 900, FilePath: "a.flac",
		FileMD5: "md5-b", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	q, err = st.AudioQuality(ctx, id)
	if err != nil || q.Status != AudioQualityQueued || q.AudioMD5 != "md5-b" || q.Verdict != "" {
		t.Fatalf("changed md5 row = %+v, %v", q, err)
	}

	// Claim / finish updates the result and status counts.
	task, track, err := st.ClaimNextAudioQuality(ctx, time.Minute)
	if err != nil || task == nil || track == nil || task.TrackID != id || task.Status != AudioQualityRunning {
		t.Fatalf("claim = %+v, %+v, %v", task, track, err)
	}
	ok, err := st.FinishAudioQuality(ctx, id, "md5-b", AudioQuality{
		Verdict: AudioQualityGenuine, Label: "真无损", Confidence: 0.9,
		CutoffHz: 21000, NyquistHz: 22050,
	})
	if err != nil || !ok {
		t.Fatalf("finish = %v, %v", ok, err)
	}
	status, err := st.AudioQualityQueueStatus(ctx)
	if err != nil || status.Done != 1 || status.Verdicts[AudioQualityGenuine] != 1 {
		t.Fatalf("status = %+v, %v", status, err)
	}

	// Existing tracks without a quality row enter the backlog.
	if id, err := st.UpsertTrack(ctx, Track{
		ID: "so-legacy", LibraryID: int(libID), Title: "Legacy", SortTitle: "Legacy",
		Duration: 100, Suffix: "mp3", Codec: "mp3", BitRate: 128, FilePath: "legacy.mp3",
		DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if n, err := st.EnsureAudioQualityBacklog(ctx); err != nil || n != 1 {
		t.Fatalf("backlog = %d, %v", n, err)
	}
	if err := st.DeleteTrack(ctx, "so-legacy"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AudioQuality(ctx, "so-legacy"); err == nil {
		t.Fatal("quality row survived track delete")
	}
}

package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestTranslationTaskApprovalQueue(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SyncLibraries(ctx, []LibrarySpec{{Name: "Online", Path: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	libs, _ := st.Libraries(ctx)
	admin, _ := st.EnsureDevUser(ctx, "admin")
	if !admin.IsAdmin {
		t.Fatal("first user should be admin")
	}
	user, err := st.CreateLocalUser(ctx, "listener", "Listener", false)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := st.UpsertTrack(ctx, Track{
		ID: "tr-1", LibraryID: int(libs[0].ID), Title: "Song", SortTitle: "Song",
		Duration: 100, Suffix: "mp3", ContentType: "audio/mpeg", FilePath: "a.mp3", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "tr-1", Source: "lrclib", Content: "[00:01.00]你好\n", Version: "v1",
		Synced: true, SourceLang: "zh-Hans", Origin: LyricOriginScraped, TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}

	// Normal user requests create a waiting_approval task.
	res, err := st.RequestLyricTranslation(ctx, user.ID, "tr-1", "en", "v1")
	if err != nil || res.State != "waiting_approval" || res.TaskID == "" {
		t.Fatalf("user request = %+v, %v", res, err)
	}
	// Another request merges into the same task.
	res2, err := st.RequestLyricTranslation(ctx, admin.ID, "tr-1", "en", "v1")
	if err != nil || (res2.State != "queued" && res2.State != "waiting_model") || res2.TaskID != res.TaskID {
		t.Fatalf("admin merge/approve = %+v, %v", res2, err)
	}
	// Claim -> processing -> finish writes translation layer and completes task.
	task, err := st.ClaimNextLyricTranslationTask(ctx, 0)
	if err != nil || task == nil || task.ID != res.TaskID || task.Status != LyricTaskProcessing {
		t.Fatalf("claim = %+v, %v", task, err)
	}
	ok, err := st.FinishLyricTranslationTask(ctx, task.ID, "[00:01.00] Hello\n", LyricOriginGenerated, "")
	if err != nil || !ok {
		t.Fatalf("finish = %v, %v", ok, err)
	}
	tr, err := st.LyricTranslation(ctx, "tr-1", "en")
	if err != nil || tr == nil || tr.Content != "[00:01.00] Hello\n" || tr.SourceVersion != "v1" || tr.State != LyricTranslationReady {
		t.Fatalf("translation = %+v, %v", tr, err)
	}
	// Rejecting a queue-waiting task cancels it and suppresses repeats for the same version.
	res3, err := st.RequestLyricTranslation(ctx, user.ID, "tr-1", "en", "v1")
	if err != nil || res3.State != "completed" {
		t.Fatalf("ready request = %+v, %v", res3, err)
	}
	if _, err := st.LyricTranslation(ctx, "tr-1", "ja"); err != nil {
		t.Fatal(err)
	}
	resJa, err := st.RequestLyricTranslation(ctx, user.ID, "tr-1", "ja", "v1")
	if err != nil || resJa.State != "waiting_approval" {
		t.Fatalf("ja request = %+v, %v", resJa, err)
	}
	if err := st.RejectLyricTranslationTask(ctx, resJa.TaskID, admin.ID); err != nil {
		t.Fatalf("reject: %v", err)
	}
	resJa2, err := st.RequestLyricTranslation(ctx, user.ID, "tr-1", "ja", "v1")
	if err != nil || resJa2.State != "rejected" {
		t.Fatalf("rejected repeat = %+v, %v", resJa2, err)
	}
	// Admin force queues a fresh task even after rejection.
	resJa3, err := st.AdminQueueTranslation(ctx, admin.ID, "tr-1", "ja", "")
	if err != nil || (resJa3.State != "queued" && resJa3.State != "waiting_model") {
		t.Fatalf("force ja = %+v, %v", resJa3, err)
	}
}

package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

func TestSongIssueReplaceKeepsMetadataAndFavoritesClearsHistory(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	root := filepath.Join(rig.data, "music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: root}}); err != nil {
		t.Fatal(err)
	}
	libs, err := rig.store.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	rig.srv.libraryPath = root
	rig.srv.scanner = scanner.New(rig.store, rig.data, rig.srv.log, nil)
	rig.srv.online = online.New(config.External{}, rig.data, root, rig.store, nil, nil, nil, rig.srv.log)
	rig.srv.lyrics = lyric.New(rig.store, root, rig.srv.log)
	rig.srv.transcoder = transcode.New(filepath.Join(rig.data, "transcode"), rig.srv.log)
	if err := rig.store.UpsertArtist(ctx, store.Artist{ID: "ar-a", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.UpsertAlbum(ctx, store.Album{
		ID: "al-a", Name: "Album", ArtistID: "ar-a", ArtistName: "Artist", CoverArtID: "al-a",
	}); err != nil {
		t.Fatal(err)
	}
	oldRel := "Artist/Album/01 Low.mp3"
	oldAbs := filepath.Join(root, filepath.FromSlash(oldRel))
	if err := os.MkdirAll(filepath.Dir(oldAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	oldData := []byte("old-audio")
	if err := os.WriteFile(oldAbs, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	oldInfo, _ := os.Stat(oldAbs)
	if id, err := rig.store.UpsertTrack(ctx, store.Track{
		ID: "so-low", LibraryID: int(libs[0].ID), ArtistID: "ar-a", AlbumID: "al-a",
		Title: "Low", SortTitle: "Low", TrackNo: 1, Duration: 180, Size: int64(len(oldData)),
		FileMTime: oldInfo.ModTime().UnixNano(), Suffix: "mp3", ContentType: "audio/mpeg",
		BitRate: 128, Codec: "mp3", SampleRate: 44100, Channels: 2, FilePath: oldRel,
		DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := rig.store.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SetStar(ctx, rig.user.ID, "track", "so-low", true); err != nil {
		t.Fatal(err)
	}
	playlist, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "mix", []string{"so-low"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.store.RecordPlay(ctx, rig.user.ID, "so-low", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.store.RecordPlaybackEvent(ctx, rig.user.ID, "e1", "so-low", true, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
	if err := rig.srv.lyrics.ApplyText(ctx, "so-low", "[00:01.00]old lyric", "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.store.ReportSongIssue(ctx, "so-low", rig.user.ID, "wrong audio"); err != nil {
		t.Fatal(err)
	}

	body, ctype := jpegPart(t, "file", "fixed.wav", testWAVWithTags(8000, 1, 0.5, "Conflicting", "Other", "Other"))
	rec := rig.do(t, http.MethodPost, "/api/admin/library/song-issues/replace?id=so-low", body, ctype)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", rec.Code, rec.Body.String())
	}
	var result songIssueReplaceResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ClearedEvents != 1 || result.ClearedAnnotations != 1 || !result.LyricsReset {
		t.Fatalf("result = %+v", result)
	}
	track, err := rig.store.Track(ctx, "so-low")
	if err != nil {
		t.Fatal(err)
	}
	if track.Title != "Low" || track.ArtistID != "ar-a" || track.AlbumID != "al-a" || track.Suffix != "wav" {
		t.Fatalf("metadata changed or suffix not rebuilt: %+v", track)
	}
	ann, err := rig.store.Annotations(ctx, rig.user.ID, "track", []string{"so-low"})
	if err != nil {
		t.Fatal(err)
	}
	if a := ann["so-low"]; !a.Starred() || a.PlayCount != 0 || a.LastPlayedAt != "" {
		t.Fatalf("annotation = %+v", a)
	}
	ids, err := rig.store.PlaylistTrackIDs(ctx, playlist.ID)
	if err != nil || len(ids) != 1 || ids[0] != "so-low" {
		t.Fatalf("playlist ids = %v err=%v", ids, err)
	}
	var events int
	if err := rig.store.DB().QueryRow(`select count(*) from playback_events where song_id='so-low'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Fatalf("playback events after replace = %d", events)
	}
	storedLyric, err := rig.store.Lyric(ctx, "so-low")
	if err != nil || storedLyric != nil {
		t.Fatalf("lyric after replace = %+v err=%v", storedLyric, err)
	}
	issues, err := rig.store.ListSongIssues(ctx, store.SongIssueOpen, 10)
	if err != nil || len(issues) != 0 {
		t.Fatalf("open issues after replace = %+v err=%v", issues, err)
	}
}

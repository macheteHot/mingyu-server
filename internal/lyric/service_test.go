package lyric

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	root := filepath.Join(dir, "music")
	if err := os.MkdirAll(filepath.Join(root, "Artist", "Album"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ctx := context.Background()
	if err := st.SyncLibraries(ctx, []store.LibrarySpec{{Name: "Online", Path: root}}); err != nil {
		t.Fatalf("sync libraries: %v", err)
	}
	libs, err := st.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	rel := "Artist/Album/01 Title.m4a"
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("audio"), 0o644); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	id, err := st.UpsertTrack(ctx, store.Track{
		ID: "so-test", LibraryID: int(libs[0].ID), Title: "Title", SortTitle: "Title",
		Duration: 100, Suffix: "m4a", ContentType: "audio/mp4",
		FilePath: rel, DownloadState: "done",
	})
	if err != nil {
		t.Fatalf("upsert track: %v", err)
	}
	return New(st, root, slog.Default()), st, root, id
}

func TestApplyTextWritesSidecarAndCache(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)

	if err := svc.ApplyText(ctx, id, "[00:01.00]line\r\n[00:02.50]next", "manual", "42"); err != nil {
		t.Fatalf("apply: %v", err)
	}

	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	data, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	if want := "[00:01.00]line\n[00:02.50]next\n"; string(data) != want {
		t.Fatalf("sidecar = %q, want %q", data, want)
	}

	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored lyric = %v, %v", stored, err)
	}
	if stored.Source != "manual" || stored.RemoteID != "42" || !stored.Synced {
		t.Fatalf("stored = %+v", stored)
	}
	track, err := st.Track(ctx, id)
	if err != nil || track.LyricState != store.LyricDone || track.LyricSource != "manual" {
		t.Fatalf("track state = %+v, %v", track, err)
	}
}

func TestImportSidecarWins(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)

	audio := filepath.Join(root, "Artist", "Album", "01 Title.m4a")
	if err := os.WriteFile(filepath.Join(root, "Artist", "Album", "01 Title.lrc"), []byte("first\n"), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	found, err := svc.ImportSidecar(ctx, id, audio)
	if err != nil || !found {
		t.Fatalf("import = %v, %v", found, err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil || stored.Source != SourceFile || stored.Content != "first\n" {
		t.Fatalf("stored = %+v, %v", stored, err)
	}

	// A second import of the same text must not rewrite the row.
	found, err = svc.ImportSidecar(ctx, id, audio)
	if err != nil || !found {
		t.Fatalf("second import = %v, %v", found, err)
	}

	// Clearing removes both the cache and the file.
	if err := svc.Clear(ctx, id); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if stored, _ := st.Lyric(ctx, id); stored != nil {
		t.Fatalf("lyric survived clear: %+v", stored)
	}
	if _, err := os.Stat(filepath.Join(root, "Artist", "Album", "01 Title.lrc")); !os.IsNotExist(err) {
		t.Fatalf("sidecar still on disk: %v", err)
	}
	track, err := st.Track(ctx, id)
	if err != nil || track.LyricState != store.LyricNone {
		t.Fatalf("state after clear = %+v, %v", track, err)
	}
}

func TestEnqueueAndSettings(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)

	settings, err := svc.Settings(ctx)
	if err != nil || !settings.Auto {
		t.Fatalf("defaults = %+v, %v", settings, err)
	}

	if err := svc.Enqueue(ctx, id); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if track, _ := st.Track(ctx, id); track.LyricState != store.LyricPending {
		t.Fatalf("state = %q, want pending", track.LyricState)
	}

	if err := svc.SaveSettings(ctx, Settings{Auto: false, Translate: false}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	settings, _ = svc.Settings(ctx)
	if settings.Auto {
		t.Fatalf("saved settings = %+v", settings)
	}
	if err := st.SetLyricState(ctx, id, store.LyricNone, ""); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := svc.Enqueue(ctx, id); err != nil {
		t.Fatalf("enqueue with auto off: %v", err)
	}
	if track, _ := st.Track(ctx, id); track.LyricState != store.LyricNone {
		t.Fatalf("auto=false enqueued the track: %q", track.LyricState)
	}
}

func TestImportSidecarSkipsMojibake(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	audio := filepath.Join(root, "Artist", "Album", "01 Title.m4a")
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	// Valid UTF-8, but the content was already destroyed by a lossy conversion.
	if err := os.WriteFile(sidecar, []byte("\ufffd\ufffd\ufffd\ufffd\n"), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	found, err := svc.ImportSidecar(ctx, id, audio)
	if err != nil || found {
		t.Fatalf("ImportSidecar = %v, %v; want a skip", found, err)
	}
	if stored, _ := st.Lyric(ctx, id); stored != nil {
		t.Fatalf("corrupt sidecar was cached: %+v", stored)
	}
}

func TestImportSidecarKeepsOneStrayReplacement(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	audio := filepath.Join(root, "Artist", "Album", "01 Title.m4a")
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	// One lost character in an otherwise fine LRC must not throw the file away.
	raw := "[00:01.00]你与我要是�上 会引发一串爆炸\n[00:02.00]我知我与你 会爱得激烈\n"
	if err := os.WriteFile(sidecar, []byte(raw), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	found, err := svc.ImportSidecar(ctx, id, audio)
	if err != nil || !found {
		t.Fatalf("ImportSidecar = %v, %v; want an import", found, err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("lyric = %+v, %v", stored, err)
	}
	if strings.ContainsRune(stored.Content, '�') {
		t.Fatalf("stray replacement character was stored: %q", stored.Content)
	}
}

func TestRequestPrioritisesRequestedTrack(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)

	// Never tried: a client request queues it and stamps the demand time.
	if err := svc.Request(ctx, id); err != nil {
		t.Fatalf("request: %v", err)
	}
	state, err := st.TrackState(ctx, id)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.LyricState != store.LyricPending || state.LyricRequestedAt == "" {
		t.Fatalf("state = %+v, want pending with requested_at", state)
	}

	// A finished lyric only gets the stamp (translation priority), not a requeue.
	if err := st.SetLyricState(ctx, id, store.LyricDone, "lrclib"); err != nil {
		t.Fatalf("done: %v", err)
	}
	if err := svc.Request(ctx, id); err != nil {
		t.Fatalf("request done: %v", err)
	}
	if state, _ := st.TrackState(ctx, id); state.LyricState != store.LyricDone {
		t.Fatalf("done track was requeued: %+v", state)
	}

	// A recent missing track is not retried on every play.
	if err := st.SetLyricLocal(ctx, id, "miss"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLyricState(ctx, id, store.LyricMissing, "lrclib"); err != nil {
		t.Fatalf("missing: %v", err)
	}
	if err := svc.Request(ctx, id); err != nil {
		t.Fatalf("request missing: %v", err)
	}
	if state, _ := st.TrackState(ctx, id); state.LyricState != store.LyricMissing {
		t.Fatalf("recent missing was requeued: %+v", state)
	}

	// An old request retries the missing track.
	if _, err := st.DB().Exec(`update track set lyric_requested_at = '2020-01-01T00:00:00Z' where id = ?`, id); err != nil {
		t.Fatalf("age: %v", err)
	}
	if err := svc.Request(ctx, id); err != nil {
		t.Fatalf("request old: %v", err)
	}
	if state, _ := st.TrackState(ctx, id); state.LyricState != store.LyricPending {
		t.Fatalf("old missing was not requeued: %+v", state)
	}
	local, err := st.LocalPendingLyrics(ctx, 1)
	if err != nil || len(local) != 1 || local[0].ID != id || local[0].LyricSource != "" {
		t.Fatalf("local retry = %+v, %v", local, err)
	}
}

func TestApplyInstrumentalStoresFixedPureMusicLyric(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	if err := svc.ApplyInstrumental(ctx, id, "admin-1"); err != nil {
		t.Fatalf("apply instrumental: %v", err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored lyric = %v, %v", stored, err)
	}
	if stored.Source != SourceInstrumental || stored.Content != InstrumentalLRC ||
		stored.Origin != store.LyricOriginManual || stored.ManualBy != "admin-1" {
		t.Fatalf("stored instrumental = %+v", stored)
	}
	track, err := st.Track(ctx, id)
	if err != nil || track.LyricState != store.LyricDone || track.LyricSource != SourceInstrumental {
		t.Fatalf("track state = %+v, %v", track, err)
	}
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	if data, err := os.ReadFile(sidecar); err != nil || string(data) != InstrumentalLRC {
		t.Fatalf("instrumental sidecar = %q, %v", data, err)
	}
}

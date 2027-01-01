package lyric

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/macheteHot/mingyu-server/internal/store"
)

type fakeHighPrecisionGenerator struct {
	mu            sync.Mutex
	enabled       bool
	model         string
	content       string
	err           error
	calls         int
	lastAudio     string
	lastTitle     string
	lastArtist    string
	lastReference string
}

func (f *fakeHighPrecisionGenerator) Enabled(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

func (f *fakeHighPrecisionGenerator) Model(context.Context) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.model
}

func (f *fakeHighPrecisionGenerator) Generate(_ context.Context, audioPath, title, artist string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastAudio, f.lastTitle, f.lastArtist, f.lastReference = audioPath, title, artist, ""
	if f.err != nil {
		return "", f.err
	}
	return f.content, nil
}

type fakeHighPrecisionInfoGenerator struct {
	fakeHighPrecisionGenerator
	preprocess     string
	fallbackReason string
}

func (f *fakeHighPrecisionInfoGenerator) GenerateWithInfo(ctx context.Context, audioPath, title, artist string) (string, string, string, error) {
	return f.GenerateWithInfoReference(ctx, audioPath, title, artist, "")
}

func (f *fakeHighPrecisionInfoGenerator) GenerateWithInfoReference(_ context.Context, audioPath, title, artist, reference string) (string, string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastAudio, f.lastTitle, f.lastArtist, f.lastReference = audioPath, title, artist, reference
	if f.err != nil {
		return "", f.preprocess, f.fallbackReason, f.err
	}
	return f.content, f.preprocess, f.fallbackReason, nil
}

func (f *fakeHighPrecisionGenerator) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func newHighPrecisionTestService(t *testing.T) (*Service, *store.Store, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	st, err := store.Open(dbPath)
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
		ID: "so-hp", LibraryID: int(libs[0].ID), Title: "Title", SortTitle: "Title",
		Duration: 100, Suffix: "m4a", ContentType: "audio/mp4",
		FilePath: rel, DownloadState: "done",
	})
	if err != nil {
		t.Fatalf("upsert track: %v", err)
	}
	if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatalf("lock track: %v", err)
	}
	return New(st, root, slog.Default()), st, root, id, dbPath
}

func highPrecisionAdmin(t *testing.T, st *store.Store) *store.User {
	t.Helper()
	u, err := st.EnsureDevUser(context.Background(), "admin")
	if err != nil {
		t.Fatalf("admin user: %v", err)
	}
	if !u.IsAdmin {
		if err := st.SetUserAdmin(context.Background(), u.ID, true); err != nil {
			t.Fatalf("promote admin: %v", err)
		}
		u, err = st.UserByID(context.Background(), u.ID)
		if err != nil || !u.IsAdmin {
			t.Fatalf("reload admin = %+v, %v", u, err)
		}
	}
	return u
}

func queueHighPrecisionTask(t *testing.T, st *store.Store, userID, trackID string) string {
	t.Helper()
	res, err := st.RequestHighPrecisionLyric(context.Background(), userID, trackID, "")
	if err != nil {
		t.Fatalf("request high precision: %v", err)
	}
	if res.TaskID == "" {
		t.Fatalf("request outcome = %+v, want a task", res)
	}
	return res.TaskID
}

func waitForTask(t *testing.T, st *store.Store, taskID string, cond func(*store.LyricGenerationTask) bool) *store.LyricGenerationTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err := st.LyricGenerationTask(context.Background(), taskID)
		if err == nil && cond(task) {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, err := st.LyricGenerationTask(context.Background(), taskID)
	t.Fatalf("task did not reach expected state: %+v, %v", task, err)
	return nil
}

func TestRunHighPrecisionGeneratesLyricAndTranslates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc, st, root, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)

	gen := &fakeHighPrecisionGenerator{enabled: true, model: "audio-model-v1", content: englishLyric}
	translator := &fakeTranslator{out: []string{"第一行", "第二行", "第三行"}}
	svc.translator = translator

	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.RunHighPrecision(ctx, gen)
	}()

	task := waitForTask(t, st, taskID, func(t *store.LyricGenerationTask) bool {
		if t.Status != store.LyricTaskCompleted {
			return false
		}
		l, err := st.Lyric(context.Background(), id)
		return err == nil && l != nil && l.Origin == store.LyricOriginGenerated &&
			l.TranslationOrigin == store.LyricOriginGenerated && l.Translated
	})
	cancel()
	<-done

	if task.Status != store.LyricTaskCompleted || task.Attempts != 1 || task.Model != "audio-model-v1" {
		t.Fatalf("task = %+v", task)
	}
	if task.ResultVersion == "" {
		t.Fatal("completed task has no result version")
	}
	if gen.callCount() != 1 {
		t.Fatalf("generator calls = %d, want 1", gen.callCount())
	}
	gen.mu.Lock()
	if gen.lastTitle != "Title" || filepath.Base(gen.lastAudio) != "01 Title.m4a" || gen.lastArtist != "" {
		t.Fatalf("generator arguments = %q %q %q", gen.lastAudio, gen.lastTitle, gen.lastArtist)
	}
	gen.mu.Unlock()

	stored, err := st.Lyric(context.Background(), id)
	if err != nil || stored == nil {
		t.Fatalf("stored lyric = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginGenerated || stored.Source != SourceGenerated ||
		stored.Model != "audio-model-v1" || stored.TranslationOrigin != store.LyricOriginGenerated {
		t.Fatalf("stored metadata = %+v", stored)
	}
	if !stored.Translated || stored.TranslationState != "translated" ||
		strings.Contains(stored.Content, "第一行") ||
		!strings.Contains(stored.Content, "We're no strangers to love") {
		t.Fatalf("stored content/state = %+v", stored)
	}
	tr, err := st.LyricTranslation(context.Background(), id, LangZhHans)
	if err != nil || tr == nil || !strings.Contains(tr.Content, "第一行") || tr.SourceVersion != stored.Version {
		t.Fatalf("translation layer = %+v, %v", tr, err)
	}
	if translator.calls != 1 {
		t.Fatalf("translator calls = %d, want 1", translator.calls)
	}
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	data, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	if string(data) != stored.Content {
		t.Fatalf("sidecar mismatch:\n%s\ngot stored:\n%s", data, stored.Content)
	}
}

func TestHighPrecisionInfoGeneratorPersistsPreprocess(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)

	task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || track == nil || task.ID != taskID {
		t.Fatalf("claim = %+v, %v, %v", task, track, err)
	}
	gen := &fakeHighPrecisionInfoGenerator{
		fakeHighPrecisionGenerator: fakeHighPrecisionGenerator{enabled: true, model: "audio-model-v1", content: englishLyric},
		preprocess:                 "vocals_separated",
	}
	svc.processHighPrecisionTask(ctx, gen, task, track)

	got, err := st.LyricGenerationTask(ctx, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if got.Status != store.LyricTaskCompleted || got.Preprocess != "vocals_separated" || got.FallbackReason != "" {
		t.Fatalf("completed task = %+v", got)
	}
	if gen.callCount() != 1 {
		t.Fatalf("generator calls = %d, want 1", gen.callCount())
	}
}

func TestHighPrecisionPassesOriginalLyricAsReference(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	original := "[00:01.00]官方歌词\n[00:02.00]第二句\n"
	if err := st.SaveLyric(ctx, store.Lyric{
		TrackID: id, Source: "lrclib", Synced: true, Content: original, TranslationState: "none",
	}); err != nil {
		t.Fatalf("save lyric: %v", err)
	}
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)
	task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || task.ID != taskID || track == nil {
		t.Fatalf("claim = %+v, %v, %v", task, err, track)
	}
	gen := &fakeHighPrecisionInfoGenerator{
		fakeHighPrecisionGenerator: fakeHighPrecisionGenerator{enabled: true, model: "audio-model-v1", content: englishLyric},
	}
	svc.processHighPrecisionTask(ctx, gen, task, track)

	gen.mu.Lock()
	got := gen.lastReference
	gen.mu.Unlock()
	if got != strings.TrimSpace(original) {
		t.Fatalf("reference = %q, want %q", got, strings.TrimSpace(original))
	}
}

func TestHighPrecisionUsesScrapedHistoryInsteadOfGeneratedLyric(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	scraped := "[00:01.00]抓取歌词\n[00:02.00]第二句\n"
	if err := st.SaveLyric(ctx, store.Lyric{
		TrackID: id, Source: "lrclib", Synced: true, Content: scraped, TranslationState: "none",
	}); err != nil {
		t.Fatalf("save scraped: %v", err)
	}
	generated := "[00:01.00]生成歌词\n[00:02.00]第二句\n"
	if err := st.SaveLyric(ctx, store.Lyric{
		TrackID: id, Source: "generated", Origin: store.LyricOriginGenerated, Synced: true,
		Content: generated, TranslationState: "none", Model: "audio-model-v1",
	}); err != nil {
		t.Fatalf("save generated: %v", err)
	}
	res, err := st.AdminQueueHighPrecision(ctx, admin.ID, id)
	if err != nil || res.TaskID == "" {
		t.Fatalf("queue = %+v, %v", res, err)
	}
	task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || track == nil {
		t.Fatalf("claim = %+v, %v, %v", task, err, track)
	}
	gen := &fakeHighPrecisionInfoGenerator{
		fakeHighPrecisionGenerator: fakeHighPrecisionGenerator{enabled: true, model: "audio-model-v1", content: englishLyric},
	}
	svc.processHighPrecisionTask(ctx, gen, task, track)

	gen.mu.Lock()
	got := gen.lastReference
	gen.mu.Unlock()
	if got != strings.TrimSpace(scraped) {
		t.Fatalf("reference = %q, want scraped %q", got, strings.TrimSpace(scraped))
	}
}

func TestHighPrecisionInfoGeneratorPersistsPreprocessOnFailure(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)

	task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || track == nil || task.ID != taskID {
		t.Fatalf("claim = %+v, %v, %v", task, track, err)
	}
	gen := &fakeHighPrecisionInfoGenerator{
		fakeHighPrecisionGenerator: fakeHighPrecisionGenerator{
			enabled: true, model: "audio-model-v1", err: errors.New("model failed"),
		},
		preprocess:     "source_fallback",
		fallbackReason: "separator_not_configured",
	}
	svc.processHighPrecisionTask(ctx, gen, task, track)

	got, err := st.LyricGenerationTask(ctx, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if got.Status != store.LyricTaskQueued || got.ErrorCode != "generation_failed" {
		t.Fatalf("retried task = %+v", got)
	}
	if got.Preprocess != "source_fallback" || got.FallbackReason != "separator_not_configured" {
		t.Fatalf("preprocess metadata = %q / %q", got.Preprocess, got.FallbackReason)
	}
}

func TestRunHighPrecisionDisabledDoesNotClaimTask(t *testing.T) {
	svc, st, _, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)

	ctx, cancel := context.WithCancel(context.Background())
	gen := &fakeHighPrecisionGenerator{enabled: false, model: "audio-model-v1", content: englishLyric}
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.RunHighPrecision(ctx, gen)
	}()
	time.Sleep(120 * time.Millisecond)
	cancel()
	<-done

	task, err := st.LyricGenerationTask(context.Background(), taskID)
	if err != nil || task == nil {
		t.Fatalf("task = %v, %v", task, err)
	}
	if task.Status != store.LyricTaskQueued || task.Attempts != 0 {
		t.Fatalf("disabled worker changed task: %+v", task)
	}
	if gen.callCount() != 0 {
		t.Fatalf("generator called %d times while disabled", gen.callCount())
	}
	if stored, _ := st.Lyric(context.Background(), id); stored != nil {
		t.Fatalf("lyrics written while disabled: %+v", stored)
	}

	// A nil generator behaves the same way.
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		svc.RunHighPrecision(ctx2, nil)
	}()
	time.Sleep(80 * time.Millisecond)
	cancel2()
	<-done2
	task, _ = st.LyricGenerationTask(context.Background(), taskID)
	if task.Status != store.LyricTaskQueued || task.Attempts != 0 {
		t.Fatalf("nil generator changed task: %+v", task)
	}
}

func TestHighPrecisionFailureRetriesThreeTimesThenFails(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id, dbPath := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)

	gen := &fakeHighPrecisionGenerator{
		enabled: true,
		model:   "audio-model-v1",
		err:     errors.New("upstream failed Authorization: Bearer sk-supersecret12345 api_key=topsecret " + strings.Repeat("x", 700)),
	}
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	defer raw.Close()

	for attempt := 1; attempt <= highPrecisionMaxRetries; attempt++ {
		task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
		if err != nil || task == nil || track == nil {
			t.Fatalf("claim attempt %d = %v, %v, %v", attempt, task, track, err)
		}
		if task.ID != taskID || task.Attempts != attempt {
			t.Fatalf("claimed task = %+v, want id %s attempt %d", task, taskID, attempt)
		}
		svc.processHighPrecisionTask(ctx, gen, task, track)
		got, err := st.LyricGenerationTask(ctx, taskID)
		if err != nil {
			t.Fatalf("task after attempt %d: %v", attempt, err)
		}
		if attempt < highPrecisionMaxRetries {
			if got.Status != store.LyricTaskQueued || got.ErrorCode != "generation_failed" {
				t.Fatalf("attempt %d task = %+v, want queued failure", attempt, got)
			}
			if _, err := raw.Exec(`update lyric_generation_task set next_attempt_at = '' where id = ?`, taskID); err != nil {
				t.Fatalf("clear retry backoff: %v", err)
			}
			continue
		}
		if got.Status != store.LyricTaskFailed || got.Attempts != highPrecisionMaxRetries {
			t.Fatalf("final task = %+v, want failed after %d attempts", got, highPrecisionMaxRetries)
		}
		if got.ErrorCode != "generation_failed" {
			t.Fatalf("error code = %q", got.ErrorCode)
		}
		if strings.Contains(got.ErrorDetail, "supersecret") || strings.Contains(got.ErrorDetail, "topsecret") ||
			strings.Contains(got.ErrorDetail, "Bearer sk-") {
			t.Fatalf("error detail leaked secret: %q", got.ErrorDetail)
		}
		if len([]rune(got.ErrorDetail)) > maxFailureDetailRunes {
			t.Fatalf("error detail length = %d, want <= %d", len([]rune(got.ErrorDetail)), maxFailureDetailRunes)
		}
		if stored, _ := st.Lyric(ctx, id); stored != nil {
			t.Fatalf("failed generation wrote lyrics: %+v", stored)
		}
	}
	if gen.callCount() != highPrecisionMaxRetries {
		t.Fatalf("generator calls = %d, want %d", gen.callCount(), highPrecisionMaxRetries)
	}
}

func TestHighPrecisionMissingAudioFailsTerminal(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)
	if err := os.Remove(filepath.Join(root, "Artist", "Album", "01 Title.m4a")); err != nil {
		t.Fatalf("remove audio: %v", err)
	}
	task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || track == nil {
		t.Fatalf("claim = %v, %v, %v", task, track, err)
	}
	gen := &fakeHighPrecisionGenerator{enabled: true, model: "audio-model-v1", content: englishLyric}
	svc.processHighPrecisionTask(ctx, gen, task, track)

	if gen.callCount() != 0 {
		t.Fatalf("generator called %d times for missing audio", gen.callCount())
	}
	got, err := st.LyricGenerationTask(ctx, taskID)
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	if got.Status != store.LyricTaskFailed || got.Attempts != 1 || got.ErrorCode != "audio_unavailable" {
		t.Fatalf("task = %+v", got)
	}
	if strings.Contains(got.ErrorDetail, root) {
		t.Fatalf("audio failure detail leaks path: %q", got.ErrorDetail)
	}
}

func TestApplyManualInvalidatesGeneratedResult(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	taskID := queueHighPrecisionTask(t, st, admin.ID, id)

	manualContent := "[00:01.00]管理员人工歌词\n[00:02.00]权威版本\n"
	if err := svc.ApplyManual(ctx, id, manualContent, admin.ID); err != nil {
		t.Fatalf("apply manual: %v", err)
	}
	applied, err := svc.ApplyGenerated(ctx, taskID, "[00:01.00]generated line\n[00:02.00]generated next\n", "audio-model-v1")
	if err != nil {
		t.Fatalf("apply generated: %v", err)
	}
	if applied {
		t.Fatal("stale generated result was applied over manual lyrics")
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored lyric = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginManual || stored.Content != manualContent || stored.Source != SourceManual {
		t.Fatalf("stored lyric was overwritten: %+v", stored)
	}
	if stored.ManualBy != admin.ID {
		t.Fatalf("manualBy = %q, want %q", stored.ManualBy, admin.ID)
	}
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	data, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	if !strings.Contains(string(data), "管理员人工歌词") || strings.Contains(string(data), "generated line") {
		t.Fatalf("sidecar was overwritten: %q", data)
	}
	task, err := st.LyricGenerationTask(ctx, taskID)
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	if task.Status != store.LyricTaskSuperseded {
		t.Fatalf("task status = %q, want superseded", task.Status)
	}
}

func TestManualLyricCannotBeOverwrittenByAutomaticSources(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id, _ := newHighPrecisionTestService(t)
	manualContent := "[00:01.00]人工歌词\n[00:02.00]保持权威\n"
	if err := svc.ApplyText(ctx, id, manualContent, "upload", ""); err != nil {
		t.Fatalf("apply manual: %v", err)
	}
	track, err := st.Track(ctx, id)
	if err != nil {
		t.Fatalf("track: %v", err)
	}

	if err := svc.Apply(ctx, *track, Result{
		Content: "[00:01.00]scraped lyrics\n[00:02.00]should not apply\n",
		Source:  "lrclib",
	}); !errors.Is(err, store.ErrManualLyric) {
		t.Fatalf("provider Apply err = %v, want ErrManualLyric", err)
	}
	if err := svc.ApplyText(ctx, id, "[00:01.00]provider text\n", "example", "1"); !errors.Is(err, store.ErrManualLyric) {
		t.Fatalf("ApplyText provider err = %v, want ErrManualLyric", err)
	}

	audio := filepath.Join(root, "Artist", "Album", "01 Title.m4a")
	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	external := "[00:01.00]外部侧车歌词\n"
	if err := os.WriteFile(sidecar, []byte(external), 0o644); err != nil {
		t.Fatalf("write external sidecar: %v", err)
	}
	found, err := svc.ImportSidecar(ctx, id, audio)
	if err != nil || !found {
		t.Fatalf("ImportSidecar = %v, %v, want skipped", found, err)
	}
	if err := svc.ImportEmbedded(ctx, id, "[00:01.00]tag lyrics\n"); err != nil {
		t.Fatalf("ImportEmbedded: %v", err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginManual || stored.Content != manualContent || stored.Source != "upload" {
		t.Fatalf("manual lyric changed: %+v", stored)
	}
	sidecarData, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}
	if string(sidecarData) != external {
		t.Fatalf("manual import unexpectedly rewrote sidecar: %q", sidecarData)
	}
}

func TestTranslationSavePreservesManualOrigin(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id, _ := newHighPrecisionTestService(t)
	admin := highPrecisionAdmin(t, st)
	if err := svc.ApplyManual(ctx, id, englishLyric, admin.ID); err != nil {
		t.Fatalf("apply manual: %v", err)
	}
	translator := &fakeTranslator{out: []string{"第一行", "第二行", "第三行"}}
	svc.translator = translator
	if err := svc.TranslateTrack(ctx, id); err != nil {
		t.Fatalf("translate: %v", err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginManual || stored.Source != SourceManual {
		t.Fatalf("translation changed original origin/source: %+v", stored)
	}
	if stored.TranslationOrigin != store.LyricOriginGenerated {
		t.Fatalf("translation origin = %q, want generated", stored.TranslationOrigin)
	}
	tr, err := st.LyricTranslation(ctx, id, LangZhHans)
	if !stored.Translated || stored.ManualBy != admin.ID || err != nil || tr == nil ||
		!strings.Contains(tr.Content, "第一行") || stored.SourceLang != LangEnglish {
		t.Fatalf("translated manual lyric = %+v translation=%+v err=%v", stored, tr, err)
	}

	// A manual bilingual upload owns its translation layer; the automatic
	// model must not overwrite it.
	bilingual := "[00:01.00]We're no strangers to love\n[00:01.00]我们是最熟悉的陌生人\n" +
		"[00:02.00]You know the rules and so do I\n[00:02.00]你知道规则 我也明白\n" +
		"[00:03.00]A full commitment's what I'm thinking of\n[00:03.00]一份承诺 就是我现在所想\n"
	if err := svc.ApplyManual(ctx, id, bilingual, admin.ID); err != nil {
		t.Fatalf("apply bilingual manual: %v", err)
	}
	stored, err = st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored bilingual = %v, %v", stored, err)
	}
	if stored.Origin != store.LyricOriginManual || stored.TranslationOrigin != store.LyricOriginManual {
		t.Fatalf("bilingual manual metadata = %+v", stored)
	}
	before := translator.calls
	if err := svc.TranslateTrack(ctx, id); err != nil {
		t.Fatalf("translate bilingual: %v", err)
	}
	if translator.calls != before {
		t.Fatalf("manual translation was overwritten by model (%d extra calls)", translator.calls-before)
	}
}

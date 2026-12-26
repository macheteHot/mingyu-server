package lyric

import (
	"context"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

type targetTranslator struct {
	target string
	calls  int
}

func (f *targetTranslator) Enabled(context.Context) bool { return true }
func (f *targetTranslator) TranslateLyrics(_ context.Context, lines []string) ([]string, error) {
	return f.TranslateLyricsTo(context.Background(), lines, "简体中文")
}
func (f *targetTranslator) TranslateLyricsTo(_ context.Context, lines []string, target string) ([]string, error) {
	f.calls++
	f.target = target
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = target + ":" + line
	}
	return out, nil
}

func TestTranslateTrackLangStoresPerLanguageLayer(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, englishLyric, "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	tr := &targetTranslator{}
	svc.translator = tr
	if err := svc.TranslateTrackLang(ctx, id, "ja"); err != nil {
		t.Fatal(err)
	}
	if tr.calls != 1 || tr.target != "日本語" {
		t.Fatalf("translator target = %q calls=%d", tr.target, tr.calls)
	}
	stored, _ := st.Lyric(ctx, id)
	layer, err := st.LyricTranslation(ctx, id, "ja")
	if err != nil || layer == nil || layer.State != store.LyricTranslationReady ||
		layer.SourceVersion != stored.Version || !strings.Contains(layer.Content, "日本語:We're no strangers to love") {
		t.Fatalf("ja layer = %+v, err=%v", layer, err)
	}
	if strings.Contains(stored.Content, "日本語:") {
		t.Fatalf("source lyric was merged with translation: %q", stored.Content)
	}
	// Requesting the source language itself must not call the model.
	svc.translator = &targetTranslator{}
	if err := svc.TranslateTrackLang(ctx, id, "en"); err != nil {
		t.Fatal(err)
	}
	if svc.translator.(*targetTranslator).calls != 0 {
		t.Fatal("source language was translated")
	}
}

func TestMigrateLegacyMergedLyric(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	legacy := "[00:01.00]We're no strangers to love\n[00:01.00]我们是很久以前就相识的陌生人\n" +
		"[00:02.00]You know the rules and so do I\n[00:02.00]你知道规则 我也明白\n"
	if err := st.SaveLyric(ctx, store.Lyric{
		TrackID: id, Source: "lrclib", Synced: true, Content: legacy,
		Origin: store.LyricOriginGenerated, TranslationOrigin: store.LyricOriginGenerated,
		Translated: true, TranslationState: "translated",
	}); err != nil {
		t.Fatal(err)
	}
	svc.migrateLegacyLyrics(ctx)
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored.Content != "[00:01.00]We're no strangers to love\n[00:02.00]You know the rules and so do I\n" ||
		stored.SourceLang != LangEnglish {
		t.Fatalf("migrated source = %+v, %v", stored, err)
	}
	tr, err := st.LyricTranslation(ctx, id, LangZhHans)
	if err != nil || tr == nil || tr.SourceVersion != stored.Version ||
		!strings.Contains(tr.Content, "我们是很久以前就相识的陌生人") {
		t.Fatalf("migrated translation = %+v, %v", tr, err)
	}
}

func TestProcessTranslationTaskWritesLayer(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, englishLyric, "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	admin := highPrecisionAdmin(t, st)
	stored, _ := st.Lyric(ctx, id)
	res, err := st.RequestLyricTranslation(ctx, admin.ID, id, "ja", stored.Version)
	if err != nil || res.State != "queued" && res.State != "waiting_model" {
		t.Fatalf("request = %+v, %v", res, err)
	}
	task, err := st.ClaimNextLyricTranslationTask(ctx, 0)
	if err != nil || task == nil || task.ID != res.TaskID || task.Status != store.LyricTaskProcessing {
		t.Fatalf("claim = %+v, %v", task, err)
	}
	svc.translator = &targetTranslator{}
	if err := svc.processTranslationTask(ctx, task); err != nil {
		t.Fatalf("process: %v", err)
	}
	tr, err := st.LyricTranslation(ctx, id, "ja")
	if err != nil || tr == nil || tr.State != store.LyricTranslationReady || tr.SourceVersion != stored.Version ||
		!strings.Contains(tr.Content, "日本語:") {
		t.Fatalf("translation = %+v, %v", tr, err)
	}
	tasks, _ := st.ListLyricTranslationTasks(ctx, "", 10)
	if len(tasks) == 0 || tasks[0].Status != store.LyricTaskCompleted {
		t.Fatalf("task not completed: %+v", tasks)
	}
}

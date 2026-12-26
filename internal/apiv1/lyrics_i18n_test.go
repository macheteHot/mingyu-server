package apiv1

import (
	"context"
	"net/http"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func saveI18nLyric(t *testing.T, env *testEnv, trackID, content, sourceLang, version string) {
	t.Helper()
	if err := env.store.SaveLyric(context.Background(), store.Lyric{
		TrackID: trackID, Source: "lrclib", Synced: true, Content: content,
		Origin: store.LyricOriginScraped, Version: version, SourceLang: sourceLang,
		TranslationState: "none",
	}); err != nil {
		t.Fatalf("save lyric: %v", err)
	}
}

func TestLyricsLanguageNegotiationAndStorage(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	saveI18nLyric(t, env, "so-1", "[00:01.00]你好\n[00:02.00]世界\n", "zh-Hans", "zh-v1")
	if err := env.store.SaveLyricTranslation(ctx, store.LyricTranslation{
		TrackID: "so-1", Lang: "en", Content: "[00:01.00] Hello\n[00:02.00] World\n",
		State: store.LyricTranslationReady, Origin: store.LyricOriginGenerated, SourceVersion: "zh-v1",
	}); err != nil {
		t.Fatalf("save translation: %v", err)
	}

	// Chinese source requested in Chinese: source layer only, no translation.
	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"Accept-Language": {"zh-CN"}}))
	if body.Lang != "zh-Hans" || body.SourceLang != "zh-Hans" || len(body.Layers) != 1 ||
		body.TranslationState != "none" || body.TranslationOrigin != "" {
		t.Fatalf("zh source zh request = %+v", body)
	}

	// Chinese source requested in English: stored English layer is returned.
	body = lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"Accept-Language": {"en-US,en;q=0.9"}}))
	if body.Lang != "en" || len(body.Layers) != 2 || body.TranslationState != "translated" ||
		body.TranslationOrigin != store.LyricOriginGenerated ||
		body.Layers[1].Lang != "en" || body.Layers[1].Kind != lyricsKindTranslation ||
		body.Layers[1].Lines[0].Text != "Hello" {
		t.Fatalf("zh source en request = %+v", body)
	}

	// Explicit query lang overrides Accept-Language; a missing language returns
	// only the source layer and queues a pending translation row.
	body = lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics?lang=ja", nil,
		http.Header{"Accept-Language": {"en"}}))
	if body.Lang != "ja" || len(body.Layers) != 1 || body.TranslationState != "pending" {
		t.Fatalf("missing ja response = %+v", body)
	}
	if body.TranslationRequest == nil || body.TranslationRequest.State != "waiting_model" ||
		body.TranslationRequest.TaskID == "" || !body.TranslationRequest.RequestedByMe {
		t.Fatalf("translation request state = %+v", body.TranslationRequest)
	}
	tasks, err := env.store.ListLyricTranslationTasks(ctx, "", 10)
	if err != nil || len(tasks) == 0 {
		t.Fatalf("translation tasks = %+v, %v", tasks, err)
	}
	found := false
	for _, task := range tasks {
		if task.TrackID == "so-1" && task.Lang == "ja" && task.Status == store.LyricTaskQueued && task.ID == body.TranslationRequest.TaskID {
			found = true
		}
	}
	if !found {
		t.Fatalf("queued ja task missing: %+v", tasks)
	}

	// English source requested in English: source only.
	saveI18nLyric(t, env, "so-2", "[00:01.00]Hello\n[00:02.00]World\n", "en", "en-v1")
	body = lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-2/lyrics", nil,
		http.Header{"Accept-Language": {"en"}}))
	if body.SourceLang != "en" || len(body.Layers) != 1 || body.TranslationState != "none" {
		t.Fatalf("en source en request = %+v", body)
	}
	// English source requesting Chinese queues zh-Hans when missing.
	body = lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-2/lyrics", nil,
		http.Header{"Accept-Language": {"zh-CN"}}))
	if body.Lang != "zh-Hans" || len(body.Layers) != 1 || body.TranslationState != "pending" {
		t.Fatalf("en source zh request = %+v", body)
	}
	if body.TranslationRequest == nil || body.TranslationRequest.State != "waiting_model" ||
		body.TranslationRequest.TaskID == "" {
		t.Fatalf("zh-Hans translation request = %+v", body.TranslationRequest)
	}
}

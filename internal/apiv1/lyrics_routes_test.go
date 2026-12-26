package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func lyricsTestDecode(t *testing.T, rec *httptest.ResponseRecorder) LyricsResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body LyricsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode lyrics body %q: %v", rec.Body.String(), err)
	}
	return body
}

func lyricsTestSave(t *testing.T, env *testEnv, trackID, content string, synced bool, timing string) {
	t.Helper()
	if err := env.store.SaveLyric(t.Context(), store.Lyric{
		TrackID:    trackID,
		Source:     "manual",
		Synced:     synced,
		Content:    content,
		WordTiming: timing,
	}); err != nil {
		t.Fatalf("save lyric: %v", err)
	}
}

func lyricsTestSaveOrigin(t *testing.T, env *testEnv, trackID, origin, version, translationOrigin, content string, synced bool) {
	t.Helper()
	if err := env.store.SaveLyric(t.Context(), store.Lyric{
		TrackID:           trackID,
		Source:            origin,
		Origin:            origin,
		Version:           version,
		TranslationOrigin: translationOrigin,
		Synced:            synced,
		Content:           content,
	}); err != nil {
		t.Fatalf("save lyric: %v", err)
	}
}

func lyricsTestDecodeRequest(t *testing.T, rec *httptest.ResponseRecorder) LyricRequestResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body LyricRequestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode request body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestLyricsRouteRegistry(t *testing.T) {
	var spec *RouteSpec
	for _, r := range AllRoutes() {
		if r.Method == http.MethodGet && r.Pattern == "/api/v1/songs/{id}/lyrics" {
			copy := r
			spec = &copy
			break
		}
	}
	if spec == nil {
		t.Fatal("lyrics route not registered")
	}
	if spec.Auth != AuthUser || spec.Tag != TagLyrics || spec.Handler == nil || spec.Summary == "" {
		t.Fatalf("lyrics route spec = %+v", *spec)
	}
	if len(spec.PathParams) != 1 || spec.PathParams[0].Name != "id" || !spec.PathParams[0].Required {
		t.Fatalf("lyrics path params = %+v", spec.PathParams)
	}
	byStatus := map[int]any{}
	for _, r := range spec.ResponseTypes {
		byStatus[r.Status] = r.Type
	}
	if _, ok := byStatus[http.StatusOK].(LyricsResponse); !ok {
		t.Fatalf("200 response type = %T", byStatus[http.StatusOK])
	}
	if _, ok := byStatus[http.StatusNotModified]; !ok || byStatus[http.StatusNotModified] != nil {
		t.Fatalf("304 response = %#v", byStatus[http.StatusNotModified])
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound} {
		if _, ok := byStatus[status].(ErrorResponse); !ok {
			t.Fatalf("%d response type = %T", status, byStatus[status])
		}
	}
}

func TestLyricsRequestRouteRegistry(t *testing.T) {
	var spec *RouteSpec
	for _, r := range AllRoutes() {
		if r.Method == http.MethodPost && r.Pattern == "/api/v1/songs/{id}/lyrics/request" {
			copy := r
			spec = &copy
			break
		}
	}
	if spec == nil {
		t.Fatal("lyrics request route not registered")
	}
	if spec.Auth != AuthUser || spec.Tag != TagLyrics || spec.Handler == nil || spec.Summary == "" {
		t.Fatalf("lyrics request route spec = %+v", *spec)
	}
	if len(spec.PathParams) != 1 || spec.PathParams[0].Name != "id" || !spec.PathParams[0].Required {
		t.Fatalf("lyrics request path params = %+v", spec.PathParams)
	}
	if _, ok := spec.RequestType.(LyricRequestRequest); !ok {
		t.Fatalf("lyrics request RequestType = %T", spec.RequestType)
	}
	byStatus := map[int]any{}
	for _, r := range spec.ResponseTypes {
		byStatus[r.Status] = r.Type
	}
	if _, ok := byStatus[http.StatusOK].(LyricRequestResponse); !ok {
		t.Fatalf("200 response type = %T", byStatus[http.StatusOK])
	}
	for _, status := range []int{
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity,
		http.StatusInternalServerError,
	} {
		if _, ok := byStatus[status].(ErrorResponse); !ok {
			t.Fatalf("%d response type = %T", status, byStatus[status])
		}
	}
}

func TestLyricsNoLyricsReturnsEmptyLayersAndStampsLookup(t *testing.T) {
	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatal("missing ETag")
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if !strings.Contains(rec.Body.String(), `"layers":[]`) {
		t.Fatalf("empty layers must encode as []: %s", rec.Body.String())
	}
	body := lyricsTestDecode(t, rec)
	if body.SongID != "so-1" || body.Layers == nil || len(body.Layers) != 0 {
		t.Fatalf("body = %+v (layers nil=%v)", body, body.Layers == nil)
	}
	if body.Origin != "" || body.Authoritative || body.Version != "" || body.TranslationOrigin != "" {
		t.Fatalf("no-lyrics metadata = origin=%q authoritative=%v version=%q translationOrigin=%q",
			body.Origin, body.Authoritative, body.Version, body.TranslationOrigin)
	}
	if body.Request.State != "none" || !body.Request.CanRequest || body.Request.RequestedByMe {
		t.Fatalf("no-lyrics request info = %+v", body.Request)
	}

	state, err := env.store.TrackState(t.Context(), "so-1")
	if err != nil {
		t.Fatal(err)
	}
	if state.LyricState != store.LyricPending || state.LyricRequestedAt == "" {
		t.Fatalf("lookup was not stamped: %+v", state)
	}
}

func TestLyricsSyncedWithOffset(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSave(t, env, "so-1", "[offset:+250]\n[00:01.00]Hello\n[00:03.50]World\n", true, "")

	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if body.SongID != "so-1" || len(body.Layers) != 1 {
		t.Fatalf("body = %+v", body)
	}
	layer := body.Layers[0]
	if layer.Kind != lyricsKindMain || layer.Lang != lyricsLangMain ||
		!layer.Synced || layer.OffsetMs != 250 {
		t.Fatalf("layer header = %+v", layer)
	}
	if len(layer.CueLines) != 0 {
		t.Fatalf("unexpected cueLines: %+v", layer.CueLines)
	}
	want := []LyricLine{
		{StartMs: 1000, EndMs: 3500, Text: "Hello"},
		{StartMs: 3500, EndMs: 180000, Text: "World"},
	}
	if len(layer.Lines) != len(want) {
		t.Fatalf("lines = %+v", layer.Lines)
	}
	for i := range want {
		if layer.Lines[i] != want[i] {
			t.Fatalf("line %d = %+v want %+v", i, layer.Lines[i], want[i])
		}
	}
}

func TestLyricsBilingualTranslationLayer(t *testing.T) {
	env := newTestEnv(t)
	content := "[00:01.00]We're no strangers to love\n" +
		"[00:01.00]我们是很久以前就相识的陌生人\n" +
		"[00:05.00]You know the rules and so do I\n" +
		"[00:05.00]你知道规则 我也明白\n"
	lyricsTestSave(t, env, "so-1", content, true, "")

	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if len(body.Layers) != 2 {
		t.Fatalf("layers = %+v", body.Layers)
	}
	main := body.Layers[0]
	if main.Kind != lyricsKindMain || main.Lang != lyricsLangMain || !main.Synced {
		t.Fatalf("main layer = %+v", main)
	}
	if len(main.Lines) != 2 ||
		main.Lines[0] != (LyricLine{StartMs: 1000, EndMs: 5000, Text: "We're no strangers to love"}) ||
		main.Lines[1] != (LyricLine{StartMs: 5000, EndMs: 180000, Text: "You know the rules and so do I"}) {
		t.Fatalf("main lines = %+v", main.Lines)
	}
	translation := body.Layers[1]
	if translation.Kind != lyricsKindTranslation || translation.Lang != lyricsLangTranslation ||
		!translation.Synced || translation.OffsetMs != 0 {
		t.Fatalf("translation layer = %+v", translation)
	}
	if len(translation.CueLines) != 0 {
		t.Fatalf("translation cueLines = %+v", translation.CueLines)
	}
	if len(translation.Lines) != 2 ||
		translation.Lines[0] != (LyricLine{StartMs: 1000, EndMs: 5000, Text: "我们是很久以前就相识的陌生人"}) ||
		translation.Lines[1] != (LyricLine{StartMs: 5000, EndMs: 180000, Text: "你知道规则 我也明白"}) {
		t.Fatalf("translation lines = %+v", translation.Lines)
	}
}

func TestLyricsPlainUnsynced(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSave(t, env, "so-2", "Line one\nLine two\n", false, "")

	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-2/lyrics", nil, nil))
	if len(body.Layers) != 1 {
		t.Fatalf("layers = %+v", body.Layers)
	}
	layer := body.Layers[0]
	if layer.Kind != lyricsKindMain || layer.Lang != lyricsLangMain || layer.Synced || layer.OffsetMs != 0 {
		t.Fatalf("layer = %+v", layer)
	}
	want := []LyricLine{
		{Text: "Line one"},
		{Text: "Line two"},
	}
	if len(layer.Lines) != len(want) {
		t.Fatalf("lines = %+v", layer.Lines)
	}
	for i := range want {
		if layer.Lines[i] != want[i] {
			t.Fatalf("line %d = %+v want %+v", i, layer.Lines[i], want[i])
		}
	}

	// Plain bilingual text also splits into a translation layer with zero
	// timestamps on both layers.
	lyricsTestSave(t, env, "so-3", "Hello\n你好\n", false, "")
	body = lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-3/lyrics", nil, nil))
	if len(body.Layers) != 2 {
		t.Fatalf("plain bilingual layers = %+v", body.Layers)
	}
	if body.Layers[1].Kind != lyricsKindTranslation || body.Layers[1].Synced ||
		len(body.Layers[1].Lines) != 1 ||
		body.Layers[1].Lines[0] != (LyricLine{Text: "你好"}) {
		t.Fatalf("plain translation layer = %+v", body.Layers[1])
	}
}

func TestLyricsSingerAttribution(t *testing.T) {
	env := newTestEnv(t)
	content := "[00:01.00][Singer A]Hello there\n" +
		"[00:03.00][Singer A]Again\n" +
		"[00:05.00][Singer B]World\n" +
		"[00:07.00][Chorus]Sing along\n" +
		"[00:09.00][Harmony]Ooh\n"
	lyricsTestSaveOrigin(t, env, "so-1", "generated", "gen-v1", "generated", content, true)

	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	// Generic placeholders expose an empty name; only the id and role identify them.
	wantSingers := []LyricSinger{
		{ID: "singer-1", Name: "", Role: lyricSingerRoleLead},
		{ID: "singer-2", Name: "", Role: lyricSingerRoleOther},
		{ID: "singer-3", Name: "", Role: lyricSingerRoleChorus},
		{ID: "singer-4", Name: "", Role: lyricSingerRoleHarmony},
	}
	if len(body.Singers) != len(wantSingers) {
		t.Fatalf("singers = %+v", body.Singers)
	}
	for i := range wantSingers {
		if body.Singers[i] != wantSingers[i] {
			t.Fatalf("singer %d = %+v want %+v", i, body.Singers[i], wantSingers[i])
		}
	}
	lines := body.Layers[0].Lines
	if len(lines) != 5 {
		t.Fatalf("lines = %+v", lines)
	}
	wantIDs := []string{"singer-1", "singer-1", "singer-2", "singer-3", "singer-4"}
	wantTexts := []string{"Hello there", "Again", "World", "Sing along", "Ooh"}
	for i := range lines {
		if lines[i].SingerID != wantIDs[i] || lines[i].Text != wantTexts[i] {
			t.Fatalf("line %d = %+v want singer=%s text=%q", i, lines[i], wantIDs[i], wantTexts[i])
		}
	}

	// Labels are stripped from stored word cues too, keeping byte offsets aligned
	// to the visible line text.
	env2 := newTestEnv(t)
	labeled := "[00:01.00][Singer A]你好世界\n[00:03.00][Singer B]再见\n"
	timing := `[{"start":1000,"words":[{"start":1000,"end":1500,"text":"[Singer A]你好"},{"start":1500,"end":2000,"text":"世界"}]},` +
		`{"start":3000,"words":[{"start":3000,"end":3500,"text":"[Singer B]再"},{"start":3500,"end":4000,"text":"见"}]}]`
	lyricsTestSaveOrigin(t, env2, "so-1", "generated", "gen-cue", "generated", labeled, true)
	if err := env2.store.SaveLyric(t.Context(), store.Lyric{TrackID: "so-1", Source: "generated", Synced: true,
		Content: labeled, Origin: store.LyricOriginGenerated, WordTiming: timing}); err != nil {
		t.Fatal(err)
	}
	cueBody := lyricsTestDecode(t, env2.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if len(cueBody.Layers[0].CueLines) != 2 {
		t.Fatalf("cueLines = %+v", cueBody.Layers[0].CueLines)
	}
	firstCue := cueBody.Layers[0].CueLines[0]
	if firstCue.Text != "你好世界" || len(firstCue.Cues) != 2 ||
		firstCue.Cues[0].Text != "你好" || firstCue.Cues[0].ByteStart != 0 || firstCue.Cues[0].ByteEnd != 5 ||
		firstCue.Cues[1].Text != "世界" || firstCue.Cues[1].ByteStart != 6 {
		t.Fatalf("first cue line = %+v", firstCue)
	}

	// Bilingual translation lines inherit the matching main line's singer and
	// real performer names are preserved.
	bilingual := "[00:01.00][张三]Hello\n[00:01.00][张三]你好\n" +
		"[00:05.00][李四]Goodbye\n[00:05.00][李四]再见\n"
	lyricsTestSaveOrigin(t, env2, "so-2", "generated", "gen-bi", "generated", bilingual, true)
	biBody := lyricsTestDecode(t, env2.request(t, http.MethodGet, "/api/v1/songs/so-2/lyrics", nil, nil))
	if len(biBody.Layers) != 2 || len(biBody.Layers[0].Lines) != 2 || len(biBody.Layers[1].Lines) != 2 {
		t.Fatalf("bilingual layers = %+v", biBody.Layers)
	}
	if biBody.Layers[0].Lines[0].SingerID != "singer-1" || biBody.Layers[0].Lines[1].SingerID != "singer-2" ||
		biBody.Layers[1].Lines[0].SingerID != "singer-1" || biBody.Layers[1].Lines[1].SingerID != "singer-2" ||
		biBody.Layers[0].Lines[0].Text != "Hello" || biBody.Layers[1].Lines[0].Text != "你好" {
		t.Fatalf("bilingual lines = %+v / %+v", biBody.Layers[0].Lines, biBody.Layers[1].Lines)
	}
	if len(biBody.Singers) != 2 || biBody.Singers[0].Name != "张三" ||
		biBody.Singers[0].Role != lyricSingerRoleLead ||
		biBody.Singers[1].Name != "李四" || biBody.Singers[1].Role != lyricSingerRoleOther {
		t.Fatalf("bilingual singers = %+v", biBody.Singers)
	}

	// Solo generated lyrics without labels fall back to the track artist.
	lyricsTestSaveOrigin(t, env2, "so-3", "generated", "gen-solo", "generated", "[00:01.00]Hello\n", true)
	solo := lyricsTestDecode(t, env2.request(t, http.MethodGet, "/api/v1/songs/so-3/lyrics", nil, nil))
	if len(solo.Singers) != 1 || solo.Singers[0].ID != "singer-1" ||
		solo.Singers[0].Name != "Artist Two" || solo.Singers[0].Role != lyricSingerRoleLead ||
		solo.Layers[0].Lines[0].SingerID != "singer-1" {
		t.Fatalf("solo singers = %+v lines=%+v", solo.Singers, solo.Layers[0].Lines)
	}
}

func TestLyricsWordTimingCueLines(t *testing.T) {
	env := newTestEnv(t)
	content := "[00:00.000]你好世界\n[00:02.000]再见\n"
	timing := `[{"start":0,"words":[{"start":0,"end":500,"text":"你好"},{"start":500,"end":1000,"text":"世界"}]},` +
		`{"start":2000,"words":[{"start":2000,"end":2500,"text":"X"}]}]`
	lyricsTestSave(t, env, "so-1", content, true, timing)

	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if len(body.Layers) != 1 {
		t.Fatalf("layers = %+v", body.Layers)
	}
	layer := body.Layers[0]
	if len(layer.Lines) != 2 ||
		layer.Lines[0] != (LyricLine{StartMs: 0, EndMs: 2000, Text: "你好世界"}) ||
		layer.Lines[1] != (LyricLine{StartMs: 2000, EndMs: 180000, Text: "再见"}) {
		t.Fatalf("lines = %+v", layer.Lines)
	}
	if len(layer.CueLines) != 1 {
		t.Fatalf("cueLines (misaligned second line should be omitted) = %+v", layer.CueLines)
	}
	cueLine := layer.CueLines[0]
	if cueLine.Index != 0 || cueLine.StartMs != 0 || cueLine.EndMs != 1000 || cueLine.Text != "你好世界" {
		t.Fatalf("cueLine = %+v", cueLine)
	}
	wantCues := []LyricCue{
		{StartMs: 0, EndMs: 500, Text: "你好", ByteStart: 0, ByteEnd: 5},
		{StartMs: 500, EndMs: 1000, Text: "世界", ByteStart: 6, ByteEnd: 11},
	}
	if len(cueLine.Cues) != len(wantCues) {
		t.Fatalf("cues = %+v", cueLine.Cues)
	}
	for i := range wantCues {
		if cueLine.Cues[i] != wantCues[i] {
			t.Fatalf("cue %d = %+v want %+v", i, cueLine.Cues[i], wantCues[i])
		}
	}
}

func TestLyricsETagAndNotModified(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSave(t, env, "so-1", "[00:01.00]Hello\n", true, "")

	first := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d body=%s", first.Code, first.Body.String())
	}
	etag := first.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q", etag)
	}

	notModified := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag}})
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d body=%s", notModified.Code, notModified.Body.String())
	}
	if notModified.Body.Len() != 0 {
		t.Fatalf("304 body = %q", notModified.Body.String())
	}
	if notModified.Header().Get("ETag") != etag {
		t.Fatalf("304 ETag = %q want %q", notModified.Header().Get("ETag"), etag)
	}

	// Weak and comma-separated validators also match.
	weak := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {`W/` + etag + `, "other"`}})
	if weak.Code != http.StatusNotModified {
		t.Fatalf("weak If-None-Match status = %d", weak.Code)
	}

	lyricsTestSave(t, env, "so-1", "[00:01.00]Changed\n", true, "")
	updated := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag}})
	if updated.Code != http.StatusOK {
		t.Fatalf("updated status = %d body=%s", updated.Code, updated.Body.String())
	}
	newETag := updated.Header().Get("ETag")
	if newETag == "" || newETag == etag {
		t.Fatalf("ETag did not change: old=%q new=%q", etag, newETag)
	}
	body := lyricsTestDecode(t, updated)
	if len(body.Layers) != 1 || len(body.Layers[0].Lines) != 1 ||
		body.Layers[0].Lines[0].Text != "Changed" {
		t.Fatalf("updated body = %+v", body)
	}
}

func TestLyricOffsetVotingAndEffectiveOffsets(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSave(t, env, "so-1", "[00:01.00]Hello\n[00:03.50]World\n", true, "")

	putOffset := func(token string, value int64) *httptest.ResponseRecorder {
		t.Helper()
		return env.request(t, http.MethodPut, "/api/v1/songs/so-1/lyrics/offset",
			map[string]any{"offsetMs": value}, http.Header{"Authorization": {"Bearer " + token}})
	}
	lyricsOffset := func(token string) int64 {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
			http.Header{"Authorization": {"Bearer " + token}})
		body := lyricsTestDecode(t, rec)
		if len(body.Layers) != 1 {
			t.Fatalf("layers = %+v", body.Layers)
		}
		return body.Layers[0].OffsetMs
	}

	// Alice's first vote becomes the shared offset immediately.
	rec := putOffset(env.token, 500)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"offsetMs":500`) {
		t.Fatalf("alice vote status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := lyricsOffset(env.token); got != 500 {
		t.Fatalf("alice offset = %d, want 500", got)
	}

	// Bob has no vote yet, so he follows the shared consensus.
	bob, err := env.store.EnsureDevUser(t.Context(), "bob")
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	bobToken, _, err := env.auth.CreateToken(t.Context(), bob.ID, "bob-test")
	if err != nil {
		t.Fatalf("bob token: %v", err)
	}
	if got := lyricsOffset(bobToken); got != 500 {
		t.Fatalf("bob follows global = %d, want 500", got)
	}
	aliceETag := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil).Header().Get("ETag")

	// Bob votes 400: A keeps 500, B gets 400, consensus becomes 450.
	if rec := putOffset(bobToken, 400); rec.Code != http.StatusOK {
		t.Fatalf("bob vote status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := lyricsOffset(env.token); got != 500 {
		t.Fatalf("alice effective = %d, want 500", got)
	}
	if got := lyricsOffset(bobToken); got != 400 {
		t.Fatalf("bob effective = %d, want 400", got)
	}
	bobRec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"Authorization": {"Bearer " + bobToken}})
	if bobRec.Code != http.StatusOK {
		t.Fatalf("bob lyrics status=%d", bobRec.Code)
	}
	if etag := bobRec.Header().Get("ETag"); etag == aliceETag {
		t.Fatalf("ETag must include per-user effective offset: %q", etag)
	}
	notModified := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"Authorization": {"Bearer " + bobToken}, "If-None-Match": {aliceETag}})
	if notModified.Code != http.StatusOK {
		// Same content but a different personal offset must not validate with Alice's ETag.
		t.Fatalf("conditional status = %d body=%s", notModified.Code, notModified.Body.String())
	}
	stored, err := env.store.Lyric(t.Context(), "so-1")
	if err != nil || stored == nil {
		t.Fatalf("stored lyric = %+v, %v", stored, err)
	}
	if got := lyric.OffsetMs(stored.Content); got != 450 {
		t.Fatalf("shared consensus = %d, want 450", got)
	}
	// A third user without a vote gets the median consensus.
	carol, err := env.store.EnsureDevUser(t.Context(), "carol")
	if err != nil {
		t.Fatalf("create carol: %v", err)
	}
	carolToken, _, err := env.auth.CreateToken(t.Context(), carol.ID, "carol-test")
	if err != nil {
		t.Fatalf("carol token: %v", err)
	}
	if got := lyricsOffset(carolToken); got != 450 {
		t.Fatalf("carol follows consensus = %d, want 450", got)
	}

	// Alice can vote repeatedly; her old vote is replaced rather than added.
	if rec := putOffset(env.token, -100); rec.Code != http.StatusOK {
		t.Fatalf("alice update status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := lyricsOffset(env.token); got != -100 {
		t.Fatalf("alice updated effective = %d, want -100", got)
	}
	if got := lyricsOffset(carolToken); got != 150 {
		t.Fatalf("consensus after alice update = %d, want 150", got)
	}

	// Validation and error paths.
	if rec := env.request(t, http.MethodPut, "/api/v1/songs/so-1/lyrics/offset",
		map[string]any{}, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing offset status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := putOffset(env.token, 60001); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("out-of-range offset status = %d body=%s", rec.Code, rec.Body.String())
	}
	lyricsTestSave(t, env, "so-2", "plain text\n", false, "")
	if rec := env.request(t, http.MethodPut, "/api/v1/songs/so-2/lyrics/offset",
		map[string]any{"offsetMs": 100}, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsynced offset status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := env.request(t, http.MethodPut, "/api/v1/songs/so-3/lyrics/offset",
		map[string]any{"offsetMs": 100}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing lyric offset status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestLyricsOriginMetadataAndCanRequest(t *testing.T) {
	env := newTestEnv(t)

	lyricsTestSaveOrigin(t, env, "so-1", "scraped", "scraped-v1", "scraped", "[00:01.00]Hello\n", true)
	scraped := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if scraped.Origin != "scraped" || scraped.Authoritative || scraped.Version != "scraped-v1" ||
		scraped.TranslationOrigin != "" || scraped.TranslationState != "pending" {
		t.Fatalf("scraped metadata = %+v", scraped)
	}
	if scraped.Request.State != "none" || !scraped.Request.CanRequest || scraped.Request.RequestedByMe {
		t.Fatalf("scraped request info = %+v", scraped.Request)
	}

	lyricsTestSaveOrigin(t, env, "so-2", "generated", "gen-v1", "generated", "[00:01.00]Generated\n", true)
	generated := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-2/lyrics", nil, nil))
	if generated.Origin != "generated" || generated.Authoritative || generated.Version != "gen-v1" ||
		generated.TranslationOrigin != "" || generated.TranslationState != "pending" {
		t.Fatalf("generated metadata = %+v", generated)
	}
	if !generated.Request.CanRequest || generated.Request.State != "none" {
		t.Fatalf("generated request info = %+v", generated.Request)
	}

	lyricsTestSaveOrigin(t, env, "so-3", "manual", "manual-v1", "manual", "[00:01.00]Manual\n", true)
	manual := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-3/lyrics", nil, nil))
	if manual.Origin != "manual" || !manual.Authoritative || manual.Version != "manual-v1" ||
		manual.TranslationOrigin != "" || manual.TranslationState != "pending" {
		t.Fatalf("manual metadata = %+v", manual)
	}
	if manual.Request.CanRequest {
		t.Fatalf("manual lyrics must not be reportable: %+v", manual.Request)
	}
}

func TestLyricsRequestEndpointFlows(t *testing.T) {
	env := newTestEnv(t)
	post := func(trackID string, body any) *httptest.ResponseRecorder {
		t.Helper()
		return env.request(t, http.MethodPost, "/api/v1/songs/"+trackID+"/lyrics/request", body, nil)
	}

	// A report against the current generated version enters manual review.
	lyricsTestSaveOrigin(t, env, "so-1", "generated", "gen-1", "generated", "[00:01.00]Generated\n", true)
	reviewRec := post("so-1", map[string]any{"observedVersion": "gen-1"})
	review := lyricsTestDecodeRequest(t, reviewRec)
	if !review.Accepted || review.Message != "已请求" || review.Outcome != "manual_review" ||
		review.State != "manual_review" || !review.CanRequest {
		t.Fatalf("matching generated request = %+v", review)
	}
	afterReview := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if afterReview.Request.State != "manual_review" || !afterReview.Request.RequestedByMe ||
		!afterReview.Request.CanRequest || afterReview.Request.IssueID != review.IssueID {
		t.Fatalf("GET after manual review = %+v (POST %+v)", afterReview.Request, review)
	}

	// A stale observed version after generation asks the client to refresh
	// instead of opening another issue.
	lyricsTestSaveOrigin(t, env, "so-2", "generated", "gen-2", "generated", "[00:01.00]Generated\n", true)
	stale := lyricsTestDecodeRequest(t, post("so-2", map[string]any{"observedVersion": "old-gen"}))
	if !stale.Accepted || stale.Outcome != "refresh_required" || stale.State != "refresh_required" ||
		!stale.CanRequest || stale.Message != "已请求" {
		t.Fatalf("stale generated request = %+v", stale)
	}

	// Authoritative manual lyrics reject reports with 409 and never create a task.
	lyricsTestSaveOrigin(t, env, "so-3", "manual", "manual-1", "manual", "[00:01.00]Manual\n", true)
	rejected := post("so-3", map[string]any{"observedVersion": "manual-1"})
	if rejected.Code != http.StatusConflict {
		t.Fatalf("manual report status = %d body=%s", rejected.Code, rejected.Body.String())
	}
	if errBody := env.decodeError(t, rejected); errBody.Code != CodeConflict {
		t.Fatalf("manual report error = %+v", errBody)
	}
	snap, requested, err := env.store.LyricRequestSnapshot(t.Context(), "so-3", env.user.ID)
	if err != nil {
		t.Fatalf("snapshot after manual rejection: %v", err)
	}
	if requested || snap.State == "queued" || snap.State == "processing" || snap.TaskID != "" {
		t.Fatalf("manual report created a task: snap=%+v requested=%v", snap, requested)
	}

	// observedVersion is mandatory, even when it is the empty string for a song
	// with no lyrics.
	missing := post("so-1", map[string]any{})
	if missing.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing observedVersion status = %d body=%s", missing.Code, missing.Body.String())
	}
	if errBody := env.decodeError(t, missing); errBody.Code != CodeValidationFailed {
		t.Fatalf("missing observedVersion error = %+v", errBody)
	}
	badJSON := env.request(t, http.MethodPost, "/api/v1/songs/so-1/lyrics/request", []byte("{"), nil)
	if badJSON.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON status = %d body=%s", badJSON.Code, badJSON.Body.String())
	}
	if errBody := env.decodeError(t, badJSON); errBody.Code != CodeBadRequest {
		t.Fatalf("invalid JSON error = %+v", errBody)
	}
}

func TestLyricsRequestProgressEndpoint(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	if err := env.store.SetSettings(ctx, map[string]string{
		"lyric.gen.enabled": "1",
		"lyric.gen.baseurl": "https://model.example/v1",
		"lyric.gen.model":   "audio-model",
		"lyric.gen.apikey":  "sk-test",
	}); err != nil {
		t.Fatal(err)
	}
	lyricsTestSaveOrigin(t, env, "so-1", "scraped", "v1", "scraped", "[00:01.00]Hello\n", true)

	res := lyricsTestDecodeRequest(t, env.request(t, http.MethodPost,
		"/api/v1/songs/so-1/lyrics/request", map[string]any{"observedVersion": "v1"}, nil))
	if res.State != "queued" || res.TaskID == "" {
		t.Fatalf("request = %+v", res)
	}

	// Song detail carries the same request status without a lyrics fetch.
	songRec := env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, songRec, http.StatusOK)
	song := libDecode[Song](t, songRec)
	if song.LyricRequest == nil || song.LyricRequest.State != res.State ||
		!song.LyricRequest.RequestedByMe || !song.LyricRequest.CanRequest ||
		song.LyricRequest.TaskID != res.TaskID {
		t.Fatalf("song detail lyricRequest = %+v", song.LyricRequest)
	}
	listRec := env.request(t, http.MethodGet, "/api/v1/songs?limit=10", nil, nil)
	libRequireStatus(t, listRec, http.StatusOK)
	if strings.Contains(listRec.Body.String(), `"lyricRequest"`) {
		t.Fatalf("song list should omit lyricRequest: %s", listRec.Body.String())
	}

	progressRec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics/request", nil, nil)
	libRequireStatus(t, progressRec, http.StatusOK)
	if got := progressRec.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var progress LyricRequestProgressResponse
	if err := json.Unmarshal(progressRec.Body.Bytes(), &progress); err != nil {
		t.Fatalf("decode progress: %v body=%s", err, progressRec.Body.String())
	}
	if progress.State != "queued" || !progress.RequestedByMe || !progress.CanRequest ||
		progress.TaskID != res.TaskID || progress.PollAfterMs != lyricRequestPollAfterMs {
		t.Fatalf("queued progress = %+v", progress)
	}
	if progress.Progress == nil || progress.Progress.CreatedAt == "" {
		t.Fatalf("queued task progress = %+v", progress.Progress)
	}

	// Claiming the task advances progress to processing and exposes its stage.
	task, _, err := env.store.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil {
		t.Fatalf("claim task = %+v, %v", task, err)
	}
	if err := env.store.UpdateLyricTaskStage(ctx, task.ID, "model", "audio-model"); err != nil {
		t.Fatal(err)
	}
	progressRec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics/request", nil, nil)
	libRequireStatus(t, progressRec, http.StatusOK)
	progress = LyricRequestProgressResponse{}
	if err := json.Unmarshal(progressRec.Body.Bytes(), &progress); err != nil {
		t.Fatal(err)
	}
	if progress.State != "processing" || progress.Progress == nil ||
		progress.Progress.Stage != "model" || progress.Progress.StageDetail != "audio-model" ||
		progress.Progress.StageUpdatedAt == "" || progress.Progress.StartedAt == "" ||
		progress.Progress.Attempts != 1 || progress.PollAfterMs != lyricRequestPollAfterMs {
		t.Fatalf("processing progress = %+v task progress=%+v", progress, progress.Progress)
	}
	if strings.Contains(progressRec.Body.String(), "requesters") ||
		strings.Contains(progressRec.Body.String(), "promptTokens") {
		t.Fatalf("progress leaks admin-only fields: %s", progressRec.Body.String())
	}

	// Other users see the shared progress without requestedByMe.
	bob, err := env.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	bobToken, _, err := env.auth.CreateToken(ctx, bob.ID, "bob-progress")
	if err != nil {
		t.Fatal(err)
	}
	bobRec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics/request", nil,
		http.Header{"Authorization": {"Bearer " + bobToken}})
	libRequireStatus(t, bobRec, http.StatusOK)
	progress = LyricRequestProgressResponse{}
	if err := json.Unmarshal(bobRec.Body.Bytes(), &progress); err != nil {
		t.Fatal(err)
	}
	if progress.State != "processing" || progress.RequestedByMe {
		t.Fatalf("bob progress = %+v", progress)
	}

	missing := env.request(t, http.MethodGet, "/api/v1/songs/so-missing/lyrics/request", nil, nil)
	libRequireStatus(t, missing, http.StatusNotFound)
	unauth := env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-1/lyrics/request", nil, nil)
	libRequireStatus(t, unauth, http.StatusUnauthorized)
}

func TestLyricsActiveRequestStateVisibleOnGET(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSaveOrigin(t, env, "so-1", "scraped", "s-v1", "scraped", "[00:01.00]Hello\n", true)

	rec := env.request(t, http.MethodPost, "/api/v1/songs/so-1/lyrics/request",
		map[string]any{"observedVersion": "s-v1"}, nil)
	res := lyricsTestDecodeRequest(t, rec)
	if !res.Accepted || res.Message != "已请求" || res.State == "" || res.State == "none" {
		t.Fatalf("scraped request = %+v", res)
	}
	body := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil))
	if body.Request.State != res.State || !body.Request.RequestedByMe || !body.Request.CanRequest ||
		body.Request.TaskID != res.TaskID || body.Request.IssueID != res.IssueID {
		t.Fatalf("GET request info = %+v, POST = %+v", body.Request, res)
	}

	// Another user sees the shared state without requestedByMe.
	bob, err := env.store.EnsureDevUser(t.Context(), "bob")
	if err != nil {
		t.Fatal(err)
	}
	bobToken, _, err := env.auth.CreateToken(t.Context(), bob.ID, "bob-lyrics")
	if err != nil {
		t.Fatal(err)
	}
	bobBody := lyricsTestDecode(t, env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"Authorization": {"Bearer " + bobToken}}))
	if bobBody.Request.State != res.State || bobBody.Request.RequestedByMe {
		t.Fatalf("bob request info = %+v (state %q)", bobBody.Request, res.State)
	}
}

func TestLyricsETagIncludesRequestStateAndVersion(t *testing.T) {
	env := newTestEnv(t)
	lyricsTestSaveOrigin(t, env, "so-1", "scraped", "v1", "scraped", "[00:01.00]Hello\n", true)

	first := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d body=%s", first.Code, first.Body.String())
	}
	etag1 := first.Header().Get("ETag")
	notModified := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag1}})
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("304 status = %d body=%s", notModified.Code, notModified.Body.String())
	}

	// Request state and requestedByMe change the validator even with identical content.
	_ = lyricsTestDecodeRequest(t, env.request(t, http.MethodPost, "/api/v1/songs/so-1/lyrics/request",
		map[string]any{"observedVersion": "v1"}, nil))
	afterRequest := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag1}})
	if afterRequest.Code != http.StatusOK {
		t.Fatalf("after request status = %d body=%s", afterRequest.Code, afterRequest.Body.String())
	}
	etag2 := afterRequest.Header().Get("ETag")
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("ETag did not change after request state: old=%q new=%q", etag1, etag2)
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag2}}); rec.Code != http.StatusNotModified {
		t.Fatalf("new ETag conditional status = %d", rec.Code)
	}

	// A lyric version change also changes the validator.
	lyricsTestSaveOrigin(t, env, "so-1", "scraped", "v2", "scraped", "[00:01.00]Hello\n", true)
	afterVersion := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag2}})
	if afterVersion.Code != http.StatusOK {
		t.Fatalf("after version status = %d body=%s", afterVersion.Code, afterVersion.Body.String())
	}
	etag3 := afterVersion.Header().Get("ETag")
	if etag3 == "" || etag3 == etag2 {
		t.Fatalf("ETag did not change after version: old=%q new=%q", etag2, etag3)
	}

	// Origin/authoritative/canRequest changes also change the validator.
	lyricsTestSaveOrigin(t, env, "so-1", "manual", "v3", "manual", "[00:01.00]Hello\n", true)
	afterManual := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag3}})
	if afterManual.Code != http.StatusOK {
		t.Fatalf("after manual status = %d body=%s", afterManual.Code, afterManual.Body.String())
	}
	etag4 := afterManual.Header().Get("ETag")
	if etag4 == "" || etag4 == etag3 {
		t.Fatalf("ETag did not change after origin: old=%q new=%q", etag3, etag4)
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil,
		http.Header{"If-None-Match": {etag4}}); rec.Code != http.StatusNotModified {
		t.Fatalf("manual ETag conditional status = %d", rec.Code)
	}
}

func TestLyricsUnknownSongAndUnauthenticated(t *testing.T) {
	env := newTestEnv(t)

	missing := env.request(t, http.MethodGet, "/api/v1/songs/so-missing/lyrics", nil, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d body=%s", missing.Code, missing.Body.String())
	}
	if ct := missing.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("missing Content-Type = %q", ct)
	}
	if errBody := env.decodeError(t, missing); errBody.Code != CodeNotFound {
		t.Fatalf("missing error = %+v", errBody)
	}

	unauth := env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-1/lyrics", nil, nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d body=%s", unauth.Code, unauth.Body.String())
	}
	if errBody := env.decodeError(t, unauth); errBody.Code != CodeInvalidToken {
		t.Fatalf("unauth error = %+v", errBody)
	}
}

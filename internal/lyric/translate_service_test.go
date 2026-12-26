package lyric

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

type fakeTranslator struct {
	calls int
	got   []string
	out   []string
	err   error
}

func (f *fakeTranslator) Enabled(context.Context) bool { return true }

func (f *fakeTranslator) TranslateLyrics(_ context.Context, lines []string) ([]string, error) {
	f.calls++
	f.got = append([]string(nil), lines...)
	if f.err != nil {
		return nil, f.err
	}
	return f.out, nil
}

const englishLyric = "[00:01.00]We're no strangers to love\n" +
	"[00:02.00]You know the rules and so do I\n" +
	"[00:03.00]A full commitment's what I'm thinking of\n"

func TestTranslateOneMarksChinese(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	content := "[00:01.00]窗外的麻雀 在电线杆上多嘴\n[00:02.00]你说这一句 很有夏天的感觉\n"
	if err := svc.ApplyText(ctx, id, content, "lrclib", "1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	fake := &fakeTranslator{}
	svc.translator = fake

	track, err := st.Track(ctx, id)
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	done, err := svc.translateOne(ctx, *track)
	if err != nil || done {
		t.Fatalf("translateOne = %v, %v", done, err)
	}
	if fake.calls != 0 {
		t.Fatalf("Chinese lyrics went to the model %d times", fake.calls)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil || !stored.Translated {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	if stored.Content != content {
		t.Fatalf("Chinese lyrics were modified:\n%q", stored.Content)
	}
}

func TestTranslateOneWritesBilingual(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, englishLyric, "lrclib", "42"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	fake := &fakeTranslator{out: []string{
		"我们是很久以前就相识的陌生人",
		"你知道规则 我也明白",
		"一份承诺 就是我现在想的一切",
	}}
	svc.translator = fake

	track, err := st.Track(ctx, id)
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	done, err := svc.translateOne(ctx, *track)
	if err != nil || !done {
		t.Fatalf("translateOne = %v, %v", done, err)
	}
	if fake.calls != 1 || len(fake.got) != 3 || fake.got[0] != "We're no strangers to love" {
		t.Fatalf("translator got %q (calls %d)", fake.got, fake.calls)
	}

	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil {
		t.Fatalf("stored = %v, %v", stored, err)
	}
	if !stored.Translated || stored.Source != "lrclib" || stored.RemoteID != "42" {
		t.Fatalf("stored = %+v", stored)
	}
	if strings.Contains(stored.Content, "我们是很久以前就相识的陌生人") {
		t.Fatalf("source lyric should not contain merged translation:\n%s", stored.Content)
	}
	if !strings.Contains(stored.Content, "[00:01.00]We're no strangers to love") {
		t.Fatalf("original line missing:\n%s", stored.Content)
	}
	tr, err := st.LyricTranslation(ctx, id, LangZhHans)
	if err != nil || tr == nil || !strings.Contains(tr.Content, "我们是很久以前就相识的陌生人") {
		t.Fatalf("translation layer missing: %+v, %v", tr, err)
	}
	if tr.SourceVersion != stored.Version || tr.State != store.LyricTranslationReady {
		t.Fatalf("translation metadata = %+v", tr)
	}

	sidecar := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	data, err := os.ReadFile(sidecar)
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	if strings.Contains(string(data), "我们是很久以前就相识的陌生人") {
		t.Fatalf("sidecar should contain the source lyric only:\n%s", data)
	}

	// The decision is recorded: a second run never calls the model again.
	if done, err := svc.translateOne(ctx, *track); err != nil || done {
		t.Fatalf("second run = %v, %v", done, err)
	}
	if fake.calls != 1 {
		t.Fatalf("model called %d times, want 1", fake.calls)
	}
}

func TestTranslateOneSkipsBilingualUpload(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	content := "[00:01.00]We're no strangers to love\n[00:01.00]我们是很久以前就相识的陌生人\n" +
		"[00:02.00]You know the rules and so do I\n[00:02.00]你知道规则 我也明白\n" +
		"[00:03.00]A full commitment's what I'm thinking of\n[00:03.00]一份承诺 就是我现在想的一切\n"
	if err := svc.ApplyText(ctx, id, content, "upload", ""); err != nil {
		t.Fatalf("apply: %v", err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil || !stored.Translated {
		t.Fatalf("a bilingual upload should be marked translated: %+v, %v", stored, err)
	}
	fake := &fakeTranslator{}
	svc.translator = fake
	track, _ := st.Track(ctx, id)
	if done, err := svc.translateOne(ctx, *track); err != nil || done {
		t.Fatalf("translateOne = %v, %v", done, err)
	}
	if fake.calls != 0 {
		t.Fatalf("bilingual upload was translated again (%d calls)", fake.calls)
	}
}

func TestTranslateOneErrorKeepsQueue(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, englishLyric, "lrclib", "1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	svc.translator = &fakeTranslator{err: errors.New("model down")}
	track, _ := st.Track(ctx, id)
	if _, err := svc.translateOne(ctx, *track); err == nil {
		t.Fatal("expected the model error to be returned")
	}
	stored, _ := st.Lyric(ctx, id)
	if stored == nil || stored.Translated {
		t.Fatalf("failed translation must stay untranslated: %+v", stored)
	}
	pending, err := st.UntranslatedLyrics(ctx, 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %d, %v", len(pending), err)
	}
}

func TestTranslateTrackRunsImmediately(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, englishLyric, "upload", ""); err != nil {
		t.Fatalf("apply: %v", err)
	}
	fake := &fakeTranslator{out: []string{"第一行", "第二行", "第三行"}}
	svc.translator = fake

	if err := svc.TranslateTrack(ctx, id); err != nil {
		t.Fatalf("translate: %v", err)
	}
	stored, err := st.Lyric(ctx, id)
	if err != nil || stored == nil || !stored.Translated {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	tr, err := st.LyricTranslation(ctx, id, LangZhHans)
	if err != nil || tr == nil || !strings.Contains(tr.Content, "第一行") {
		t.Fatalf("translation layer missing: %+v, %v", tr, err)
	}

	// A second call must not translate again.
	if err := svc.TranslateTrack(ctx, id); err != nil {
		t.Fatalf("second translate: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("model calls = %d, want 1", fake.calls)
	}

	// The in-flight guard makes the background sweep and an upload safe.
	if err := svc.ApplyText(ctx, id, englishLyric, "upload", ""); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	if !svc.claimTrack(id) {
		t.Fatal("track busy")
	}
	if err := svc.TranslateTrack(ctx, id); err != nil {
		t.Fatalf("guarded translate: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("in-flight track was translated again (%d calls)", fake.calls)
	}
	svc.releaseTrack(id)
}

func TestTranslateTrackDisabled(t *testing.T) {
	ctx := context.Background()
	svc, _, _, id := newTestService(t)
	svc.translator = nil
	if err := svc.TranslateTrack(ctx, id); err != nil {
		t.Fatalf("disabled translator should be a no-op: %v", err)
	}
}

type splittingTranslator struct{ calls int }

func (f *splittingTranslator) Enabled(context.Context) bool { return true }

func (f *splittingTranslator) TranslateLyrics(_ context.Context, lines []string) ([]string, error) {
	f.calls++
	if len(lines) > 20 {
		return make([]string, len(lines)+1), nil // one extra line: unalignable
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = "译:" + line
	}
	return out, nil
}

func TestTranslateLinesSplitsUnbalancedAnswer(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	fake := &splittingTranslator{}
	svc.translator = fake

	lines := make([]string, 25)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i)
	}
	got, err := svc.translateLines(ctx, lines)
	if err != nil {
		t.Fatalf("translateLines: %v", err)
	}
	if len(got) != len(lines) {
		t.Fatalf("got %d translations, want %d", len(got), len(lines))
	}
	if got[0] != "译:line 0" || got[24] != "译:line 24" {
		t.Fatalf("translations are misaligned: %q", got)
	}
	if fake.calls != 3 {
		t.Fatalf("calls = %d, want 3 (one failed chunk, two halves)", fake.calls)
	}
}

func TestTranslateLinesDoesNotSplitTransportErrors(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	fake := &fakeTranslator{err: errors.New("network down")}
	svc.translator = fake
	if _, err := svc.translateLines(ctx, []string{"one", "two"}); err == nil {
		t.Fatal("transport error was swallowed")
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want 1", fake.calls)
	}
}

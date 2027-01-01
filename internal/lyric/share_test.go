package lyric

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// addTrack creates a second local file for duplicate-matching tests.
func addTrack(t *testing.T, st *store.Store, root, id, title string, duration int, rel string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte("audio"), 0o644); err != nil {
		t.Fatalf("write audio: %v", err)
	}
	libs, err := st.Libraries(context.Background())
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	if _, err := st.UpsertTrack(context.Background(), store.Track{
		ID: id, LibraryID: int(libs[0].ID), Title: title, SortTitle: title,
		Duration: float64(duration), Suffix: "m4a", ContentType: "audio/mp4",
		FilePath: rel, DownloadState: "done",
	}); err != nil {
		t.Fatalf("upsert track: %v", err)
	}
	if err := st.SetTrackLocked(context.Background(), id, true); err != nil {
		t.Fatalf("lock track: %v", err)
	}
	return id
}

func TestShareCopiesLyricsToDuplicates(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	content := "[00:01.00]line one\n[00:02.00]line two\n"
	if err := svc.ApplyText(ctx, id, content, "lrclib", "9"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	dup := addTrack(t, st, root, "so-dup", "Title", 102, "Artist/Album/01 Title (2).m4a")
	other := addTrack(t, st, root, "so-other", "Title", 130, "Artist/Album/01 Title (3).m4a")

	if shared := svc.Share(ctx, id); shared != 1 {
		t.Fatalf("shared = %d, want 1", shared)
	}
	stored, err := st.Lyric(ctx, dup)
	if err != nil || stored == nil || stored.Content != content || stored.Source != "lrclib" {
		t.Fatalf("duplicate lyric = %+v, %v", stored, err)
	}
	if track, _ := st.Track(ctx, dup); track.LyricState != store.LyricDone {
		t.Fatalf("duplicate state = %q", track.LyricState)
	}
	if sidecar, err := os.ReadFile(filepath.Join(root, "Artist", "Album", "01 Title (2).lrc")); err != nil || string(sidecar) != content {
		t.Fatalf("duplicate sidecar = %q, %v", sidecar, err)
	}
	if l, _ := st.Lyric(ctx, other); l != nil {
		t.Fatal("a track outside the duration tolerance was linked")
	}
	if shared := svc.Share(ctx, id); shared != 0 {
		t.Fatalf("second share = %d, want 0", shared)
	}
}

func TestProcessOneReusesDuplicate(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	content := "[00:01.00]line one\n"
	if err := svc.ApplyText(ctx, id, content, "lrclib", "1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	dup := addTrack(t, st, root, "so-dup", "Title", 101, "Artist/Album/01 Title (4).m4a")
	if err := st.SetLyricState(ctx, dup, store.LyricPending, ""); err != nil {
		t.Fatalf("state: %v", err)
	}

	provider := &scriptedProvider{}
	svc.providersOverride = []Provider{provider}
	track, err := st.Track(ctx, dup)
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if stop, _ := svc.processOne(ctx, *track); stop {
		t.Fatal("a duplicate should not stop the sweep")
	}
	if provider.calls != 0 {
		t.Fatalf("provider was called %d times for a duplicate", provider.calls)
	}
	stored, err := st.Lyric(ctx, dup)
	if err != nil || stored == nil || stored.Content != content {
		t.Fatalf("duplicate lyric = %+v, %v", stored, err)
	}
	if svc.Status().Shared != 1 {
		t.Fatalf("shared counter = %d", svc.Status().Shared)
	}
}

func TestTranslateReusesDuplicateTranslation(t *testing.T) {
	ctx := context.Background()
	svc, st, root, id := newTestService(t)
	if err := svc.ApplyText(ctx, id, englishLyric, "lrclib", "1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	first := &fakeTranslator{out: []string{"第一行", "第二行", "第三行"}}
	svc.translator = first
	track, _ := st.Track(ctx, id)
	if done, err := svc.translateOne(ctx, *track); err != nil || !done {
		t.Fatalf("translate source = %v, %v", done, err)
	}

	dup := addTrack(t, st, root, "so-dup", "Title", 100, "Artist/Album/01 Title (5).m4a")
	if err := svc.saveLyric(ctx, dup, englishLyric, "lrclib", "1", false); err != nil {
		t.Fatalf("seed duplicate: %v", err)
	}
	dupTrack, _ := st.Track(ctx, dup)
	second := &fakeTranslator{}
	svc.translator = second
	if done, err := svc.translateOne(ctx, *dupTrack); err != nil || !done {
		t.Fatalf("translate duplicate = %v, %v", done, err)
	}
	if second.calls != 0 {
		t.Fatalf("duplicate translation called the model %d times", second.calls)
	}
	stored, err := st.Lyric(ctx, dup)
	if err != nil || stored == nil || !stored.Translated {
		t.Fatalf("duplicate lyric = %+v, %v", stored, err)
	}
	tr, err := st.LyricTranslation(ctx, dup, LangZhHans)
	if err != nil || tr == nil || !strings.Contains(tr.Content, "第一行") {
		t.Fatalf("duplicate did not receive the translation: %+v, %v", tr, err)
	}
}

type scriptedProvider struct {
	calls   int
	results []Result
	err     error
}

func (p *scriptedProvider) Name() string { return "scripted" }

func (p *scriptedProvider) Search(context.Context, Query, int) ([]Result, error) {
	p.calls++
	return p.results, p.err
}

func TestMatchHonoursRateLimitCooldown(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track, err := st.Track(ctx, id)
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	provider := &scriptedProvider{err: &RateLimitError{Provider: "scripted", RetryAfter: time.Minute}}
	svc.providersOverride = []Provider{provider}

	if _, err := svc.Match(ctx, *track); err == nil {
		t.Fatal("expected the rate limit to be reported")
	} else if _, cooling := asCooling(err); !cooling {
		t.Fatalf("error = %v, want a cooldown", err)
	}
	if provider.calls != 1 {
		t.Fatalf("first call count = %d", provider.calls)
	}

	// While cooling, the provider must not be called again.
	if _, err := svc.Match(ctx, *track); err == nil {
		t.Fatal("expected the cooldown to be reported")
	} else if _, cooling := asCooling(err); !cooling {
		t.Fatalf("error = %v, want a cooldown", err)
	}
	if provider.calls != 1 {
		t.Fatalf("provider was called during cooldown (%d)", provider.calls)
	}
	if until, ok := svc.coolingUntil("scripted"); !ok || time.Until(until) <= 0 {
		t.Fatalf("cooldown not recorded")
	}

	// A cooling provider stops the sweep without marking the track as missing.
	if err := st.SetLyricState(ctx, id, store.LyricPending, ""); err != nil {
		t.Fatalf("state: %v", err)
	}
	if stop, _ := svc.processOne(ctx, *track); !stop {
		t.Fatal("processOne should stop on a cooldown")
	}
	if got, _ := st.Track(ctx, id); got.LyricState != store.LyricPending {
		t.Fatalf("state = %q, want pending", got.LyricState)
	}
	if svc.Status().Cooldowns["scripted"] == "" {
		t.Fatal("cooldown is not exposed in Status")
	}
}

func TestCooldownExpires(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track, _ := st.Track(ctx, id)
	provider := &scriptedProvider{results: []Result{{
		Source: "scripted", Title: "Title", Artist: "周杰伦", Duration: 100,
		Content: "[00:01.00]ok\n", Synced: true,
	}}}
	svc.providersOverride = []Provider{provider}
	svc.cooldowns["scripted"] = time.Now().Add(-time.Second)
	if _, err := svc.Match(ctx, *track); err != nil {
		t.Fatalf("match after expiry: %v", err)
	}
	if provider.calls != 1 {
		t.Fatalf("provider calls = %d", provider.calls)
	}
}

type funcProvider struct {
	f func(Query) ([]Result, error)
}

func (p funcProvider) Name() string { return "func" }

func (p funcProvider) Search(_ context.Context, q Query, _ int) ([]Result, error) {
	return p.f(q)
}

func TestProcessOneTracksCurrentTrack(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track, err := st.Track(ctx, id)
	if err != nil {
		t.Fatalf("track: %v", err)
	}

	var duringTitle, duringPhase string
	svc.providersOverride = []Provider{funcProvider{f: func(Query) ([]Result, error) {
		status := svc.Status()
		duringTitle, duringPhase = status.CurrentTitle, status.CurrentPhase
		return nil, nil
	}}}
	svc.processOne(ctx, *track)

	if duringTitle != "Title" || duringPhase != "match" {
		t.Fatalf("during lookup current = %q/%q", duringTitle, duringPhase)
	}
	if got := svc.Status().CurrentTitle; got != "" {
		t.Fatalf("current title not cleared: %q", got)
	}
}

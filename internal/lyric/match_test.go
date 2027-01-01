package lyric

import (
	"context"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

type fakeProvider struct {
	results []Result
	err     error
}

func (f fakeProvider) Name() string { return "fake" }

func (f fakeProvider) Search(context.Context, Query, int) ([]Result, error) {
	return f.results, f.err
}

// A same-titled cover with a close duration must not win: the artist differs.
func TestMatchRejectsWrongArtist(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)

	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "fake", Title: "七里香 (MV版)", Artist: "王俊凯", Duration: 299, Content: "wrong\n"},
		{Source: "fake", Title: "七里香", Artist: "周杰伦", Duration: 297, Content: "[00:01.00]right\n", Synced: true},
	}}}
	got, err := svc.Match(ctx, track)
	if err != nil || got == nil {
		t.Fatalf("match = %+v, %v", got, err)
	}
	if got.Artist != "周杰伦" || got.Duration != 297 {
		t.Fatalf("matched the wrong candidate: %+v", got)
	}

	// Only the cover is available: no match at all.
	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "fake", Title: "七里香", Artist: "王俊凯", Duration: 299, Content: "wrong\n"},
	}}}
	if got, err := svc.Match(ctx, track); err != nil || got != nil {
		t.Fatalf("cover was accepted: %+v, %v", got, err)
	}
}

func TestMatchRequiresDuration(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)

	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "fake", Title: "七里香", Artist: "周杰伦", Duration: 260, Content: "wrong length\n"},
	}}}
	if got, err := svc.Match(ctx, track); err != nil || got != nil {
		t.Fatalf("wrong duration was accepted: %+v, %v", got, err)
	}
}

func TestMatchUsesSourceLyrics(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)
	track.OriginType = "other"
	track.OriginID = "ot-2411c7mD"
	svc.sourceLyrics = func(context.Context, string, string, string) (string, error) {
		return "[00:01.00]from other\n", nil
	}
	got, err := svc.Match(ctx, track)
	if err != nil || got == nil {
		t.Fatalf("match = %+v, %v", got, err)
	}
	if got.Source != "other" || got.Content != "[00:01.00]from other\n" || !got.Synced {
		t.Fatalf("source lyrics = %+v", got)
	}
}

func TestMatchRecordsOutcome(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)

	svc.providersOverride = []Provider{fakeProvider{results: nil}}
	svc.processOne(ctx, track)
	if got, _ := st.Track(ctx, id); got.LyricState != store.LyricMissing {
		t.Fatalf("state = %q, want missing", got.LyricState)
	}

	svc.providersOverride = []Provider{fakeProvider{err: context.DeadlineExceeded}}
	if err := st.SetLyricState(ctx, id, store.LyricPending, ""); err != nil {
		t.Fatalf("reset: %v", err)
	}
	svc.processOne(ctx, track)
	if got, _ := st.Track(ctx, id); got.LyricState != store.LyricFailed {
		t.Fatalf("state = %q, want failed", got.LyricState)
	}

	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "fake", Title: "七里香", Artist: "周杰伦", Duration: 297, Content: "[00:01.00]ok\n", Synced: true},
	}}}
	if err := st.SetLyricState(ctx, id, store.LyricPending, ""); err != nil {
		t.Fatalf("reset: %v", err)
	}
	svc.processOne(ctx, track)
	if got, _ := st.Track(ctx, id); got.LyricState != store.LyricDone {
		t.Fatalf("state = %q, want done", got.LyricState)
	}
	if stored, _ := st.Lyric(ctx, id); stored == nil || stored.Content != "[00:01.00]ok\n" {
		t.Fatalf("stored = %+v", stored)
	}
}

// setTrackMetadata rewrites the fixture track with the given artist and length.
func setTrackMetadata(t *testing.T, st *store.Store, id, title string, duration int) store.Track {
	t.Helper()
	ctx := context.Background()
	if err := st.UpsertArtist(ctx, store.Artist{ID: "ar-jay", Name: "周杰伦", SortName: "周杰伦"}); err != nil {
		t.Fatalf("upsert artist: %v", err)
	}
	_ = st.SetTrackLocked(ctx, id, false)
	if _, err := st.UpsertTrack(ctx, store.Track{
		ID: id, LibraryID: 1, ArtistID: "ar-jay", Title: title, SortTitle: title,
		Duration: float64(duration), Suffix: "m4a", ContentType: "audio/mp4",
		FilePath: "Artist/Album/01 Title.m4a", DownloadState: "done",
	}); err != nil {
		t.Fatalf("upsert track: %v", err)
	}
	if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatalf("lock track: %v", err)
	}
	track, err := st.Track(ctx, id)
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	return *track
}

type countingProvider struct {
	name    string
	results []Result
	calls   int
}

func (p *countingProvider) Name() string { return p.name }

func (p *countingProvider) Search(context.Context, Query, int) ([]Result, error) {
	p.calls++
	return p.results, nil
}

// The local dump is always asked first; the online API is only called when it
// has no usable match.
func TestMatchPrefersLocalProvider(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)

	local := &countingProvider{name: "lrclib-local", results: []Result{{
		Source: "lrclib", RemoteID: "1", Title: "七里香", Artist: "周杰伦",
		Duration: 297, Content: "[00:01.00]local\n", Synced: true, Local: true,
	}}}
	api := &countingProvider{name: "lrclib", results: []Result{{
		Source: "lrclib", RemoteID: "2", Title: "七里香", Artist: "周杰伦",
		Duration: 297, Content: "[00:01.00]api\n", Synced: true,
	}}}
	svc.providersOverride = []Provider{local, api}

	got, err := svc.Match(ctx, track)
	if err != nil || got == nil || got.Content != "[00:01.00]local\n" {
		t.Fatalf("local match = %+v, %v", got, err)
	}
	if local.calls != 1 || api.calls != 0 {
		t.Fatalf("calls local=%d api=%d, want 1/0", local.calls, api.calls)
	}

	local.results = nil
	got, err = svc.Match(ctx, track)
	if err != nil || got == nil || got.Content != "[00:01.00]api\n" {
		t.Fatalf("api fallback = %+v, %v", got, err)
	}
	if local.calls != 2 || api.calls != 1 {
		t.Fatalf("fallback calls local=%d api=%d, want 2/1", local.calls, api.calls)
	}
}

// A track that came from a plugin source asks that plugin's own lyrics
// provider before generic provider order.
func TestMatchPrefersOriginProvider(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "七里香", 297)
	track.OriginType = "netease"

	local := &countingProvider{name: "lrclib-local", results: []Result{{
		Source: "lrclib-local", RemoteID: "1", Title: "七里香", Artist: "周杰伦",
		Duration: 297, Content: "[00:01.00]local\n", Synced: true, Local: true,
	}}}
	origin := &countingProvider{name: "netease", results: []Result{{
		Source: "netease", RemoteID: "2", Title: "七里香", Artist: "周杰伦",
		Duration: 297, Content: "[00:01.00]origin\n", Synced: true,
	}}}
	svc.providersOverride = []Provider{local, origin}

	got, err := svc.Match(ctx, track)
	if err != nil || got == nil || got.Content != "[00:01.00]origin\n" {
		t.Fatalf("origin match = %+v, %v", got, err)
	}
	if origin.calls != 1 || local.calls != 0 {
		t.Fatalf("calls origin=%d local=%d, want 1/0", origin.calls, local.calls)
	}
}

// The dump stores many releases under a romanised artist name. An identical
// title plus a matching duration is enough there; other providers still need
// the artist to agree.
func TestMatchDumpAcceptsAliasArtist(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "Tsugunai", 233)

	for _, tc := range []struct {
		provider string
		title    string
		ok       bool
	}{
		{"lrclib-local", "Tsugunai", true},
		{"lrclib-local", "Tsugunai (Live)", true},
		{"lrclib-local", "Tsugunai no Uta", false},
		{"lrclib", "Tsugunai", false},
	} {
		svc.providersOverride = []Provider{&countingProvider{name: tc.provider, results: []Result{{
			Source: "lrclib", Title: tc.title, Artist: "Teresa Teng",
			Duration: 233, Content: "[00:01.00]x\n", Synced: true,
		}}}}
		got, err := svc.Match(ctx, track)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.provider, tc.title, err)
		}
		if (got != nil) != tc.ok {
			t.Fatalf("%s/%s: match=%v want ok=%v", tc.provider, tc.title, got != nil, tc.ok)
		}
	}
}

// The dump often holds a slightly different master, and a qualified title is
// still the same song. Both must be accepted from the dump only.
func TestMatchDumpToleratesMasterAndQualifier(t *testing.T) {
	ctx := context.Background()
	svc, st, _, id := newTestService(t)
	track := setTrackMetadata(t, st, id, "诗意 (Album Version)", 186)

	for _, tc := range []struct {
		provider string
		title    string
		duration int
		ok       bool
	}{
		{"lrclib-local", "诗意", 183, true},  // 3s, inside the 5s floor
		{"lrclib-local", "诗意", 193, false}, // 7s, past the 5s floor
		{"lrclib", "诗意", 183, false},       // the API keeps the strict check
	} {
		svc.providersOverride = []Provider{&countingProvider{name: tc.provider, results: []Result{{
			Source: "lrclib", Title: tc.title, Artist: "Teresa Teng",
			Duration: tc.duration, Content: "[00:01.00]x\n", Synced: true,
		}}}}
		got, err := svc.Match(ctx, track)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.provider, tc.title, err)
		}
		if (got != nil) != tc.ok {
			t.Fatalf("%s/%s/%ds: match=%v want ok=%v", tc.provider, tc.title, tc.duration, got != nil, tc.ok)
		}
	}
}

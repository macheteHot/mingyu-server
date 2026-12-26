package online

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestSearchCacheBoundAndIsolation(t *testing.T) {
	s := Service{searchCache: make(map[string]searchEntry)}
	for i := range maxSearchEntries {
		s.searchCache[strconv.Itoa(i)] = searchEntry{at: time.Now()}
	}
	s.searchCache["0"] = searchEntry{at: time.Now().Add(-2 * searchTTL)}
	tracks := []Track{{ID: "original"}}
	s.cacheSearch("filtered", tracks, nil)
	tracks[0].ID = "changed"
	if _, ok := s.searchCache["0"]; ok || s.searchCache["filtered"].tracks[0].ID != "original" {
		t.Fatal("expired or mutated cache entry")
	}
	s.cacheSearch("next", tracks, nil)
	s.cacheSearch("transient", tracks, []Track{ThrottleHint()})
	if _, ok := s.searchCache["transient"]; ok || len(s.searchCache) != maxSearchEntries {
		t.Fatal("cache limit or transient filtering failed")
	}
}

func TestSearchReady(t *testing.T) {
	cases := map[string]bool{
		"":      false,
		" \t\n": false,
		"周":     true,
		"b":     true,
		"b:":    true,
		"y ":    true,
		"y 周":   true,
		"all:周": true,
	}
	for in, want := range cases {
		if got := searchReady(in); got != want {
			t.Errorf("searchReady(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSearchLocalFirstWithoutSyntax(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, name := range []string{"example", "other"} {
		if err := st.SetSetting(ctx, "source."+name+".enabled", "0"); err != nil {
			t.Fatalf("disable %s: %v", name, err)
		}
	}
	svc := New(configForTest(), t.TempDir(), t.TempDir(), st, nil, nil, nil, testLogger())
	local := []Track{{Source: "local", ID: "local-1", Title: "周杰伦"}}
	// Query text is literal: strings that used to look like source prefixes are
	// ordinary searches and still return local matches first.
	for _, q := range []string{"周", "b", "ex:", "b:周", "b 周", "all 周", "y 夜曲"} {
		got, err := svc.Search(ctx, q, local)
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		if len(got) != 1 || got[0].ID != "local-1" {
			t.Errorf("Search(%q) = %+v, want the local track unchanged", q, got)
		}
	}
}

func TestSearchableTrack(t *testing.T) {
	cases := []struct {
		name string
		t    Track
		want bool
	}{
		{"local long", Track{Source: "local", Duration: 600}, true},
		{"hint", Track{Source: HintSource, Duration: 0}, true},
		{"online no duration", Track{Source: "example", Duration: 0}, false},
		{"online long", Track{Source: "example", Duration: 3600}, true},
		{"online short", Track{Source: "other", Duration: 120}, true},
	}
	for _, c := range cases {
		if got := searchableTrack(c.t); got != c.want {
			t.Errorf("%s: searchableTrack = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestApplyRankKeepsOmittedTracks(t *testing.T) {
	tracks := []Track{
		{Source: "example", Prefix: "ex", ID: "a", Title: "A", Uploader: "Old A"},
		{Source: "example", Prefix: "ex", ID: "b", Title: "B", Uploader: "Old B"},
		{Source: "example", Prefix: "ex", ID: "c", Title: "C", Uploader: "Old C"},
	}
	entries := []ai.RankEntry{
		{Key: "ex:b", Title: "B2", Artist: "New B"},
		{Key: "ex:a", Title: "A2", Artist: "New A"},
		{Key: "ex:missing", Title: "ignored"},
	}

	got := applyRank(tracks, entries)
	if len(got) != 3 {
		t.Fatalf("applyRank returned %d tracks, want 3", len(got))
	}
	if got[0].ID != "b" || got[0].Title != "B2" || got[0].Uploader != "New B" {
		t.Errorf("first track = %+v, want renamed b", got[0])
	}
	if got[1].ID != "a" || got[1].Title != "A2" {
		t.Errorf("second track = %+v, want renamed a", got[1])
	}
	if got[2].ID != "c" {
		t.Errorf("third track = %+v, want omitted track c appended", got[2])
	}
}

func TestApplyRankFallsBackWhenModelReturnsNothing(t *testing.T) {
	tracks := []Track{{Source: "example", Prefix: "ex", ID: "a", Title: "A"}}
	got := applyRank(tracks, nil)
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("applyRank(nil) = %+v, want original tracks", got)
	}
}

func TestCacheableHints(t *testing.T) {
	if !cacheableHints(nil) {
		t.Fatal("empty hints should be cacheable")
	}
	if !cacheableHints([]Track{{Hint: "source disabled"}}) {
		t.Fatal("static hints should be cacheable")
	}
	if cacheableHints([]Track{{Hint: "rate limited", Transient: true}}) {
		t.Fatal("transient hints must not be cacheable")
	}

	def := sourcecfg.Definition{Name: "other", Label: "Other", Prefix: "ot"}
	if !transientHintTrack(def, "rate limited").Transient {
		t.Fatal("transientHintTrack did not mark the hint transient")
	}
	if hintTrack(def, "source disabled").Transient {
		t.Fatal("hintTrack should stay cacheable")
	}
}

func TestQueryReady(t *testing.T) {
	cases := map[string]bool{
		"":                                 false,
		"   ":                              false,
		"a":                                true,
		"周":                                true,
		"y:":                               true,
		"all:abc":                          true,
		"https://example.test/watch?v=xyz": true,
	}
	for q, want := range cases {
		if got := QueryReady(q); got != want {
			t.Errorf("QueryReady(%q) = %v, want %v", q, got, want)
		}
	}
}

// The search pipeline is a plugin list: decline -> next plugin, Done -> stop.
func TestSearchPluginPipeline(t *testing.T) {
	svc := &Service{}
	var calls []string
	svc.UseSearchHandler(func(ctx context.Context, p SearchParams) (SearchResult, bool, error) {
		calls = append(calls, "decline")
		return SearchResult{}, false, nil
	})
	svc.UseSearchHandler(func(ctx context.Context, p SearchParams) (SearchResult, bool, error) {
		calls = append(calls, "first")
		return SearchResult{Tracks: []Track{{Source: "local", ID: "a"}}}, true, nil
	})
	svc.UseSearchHandler(func(ctx context.Context, p SearchParams) (SearchResult, bool, error) {
		calls = append(calls, "second")
		return SearchResult{Tracks: []Track{{Source: "local", ID: "b"}}, Done: true}, true, nil
	})
	svc.UseSearchHandler(func(ctx context.Context, p SearchParams) (SearchResult, bool, error) {
		calls = append(calls, "never")
		return SearchResult{Tracks: nil, Done: true}, true, nil
	})

	got, err := svc.Search(context.Background(), "q", nil)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("tracks = %+v", got)
	}
	want := []string{"decline", "first", "second"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v", calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	}
}

// With no plugin interested the pipeline falls back to the local rows.
func TestSearchPluginPipelineNoHandler(t *testing.T) {
	svc := &Service{}
	local := []Track{{Source: "local", ID: "l"}}
	got, err := svc.Search(context.Background(), "q", local)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(got) != 1 || got[0].ID != "l" {
		t.Fatalf("tracks = %+v", got)
	}
}

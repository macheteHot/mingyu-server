package lyric

import (
	"context"
	"testing"
)

func TestSearchCandidatesFiltersSortsAndLimits(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	svc.sourceLyrics = func(context.Context, string, string, string) (string, error) {
		return "[00:01.00]source\n", nil
	}
	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "fake", RemoteID: "unsynced", Title: "Title", Artist: "Artist", Duration: 200, Content: "plain line\n"},
		{Source: "fake", RemoteID: "far", Title: "Title", Artist: "Artist", Duration: 120, Synced: true, Content: "[00:01.00]far\n"},
		{Source: "fake", RemoteID: "late", Title: "Title", Artist: "Artist", Duration: 202, Synced: true, Content: "[00:01.00]late\n"},
		{Source: "fake", RemoteID: "early", Title: "Title", Artist: "Artist", Duration: 199, Synced: true, Content: "[00:01.00]early\n"},
	}}}

	got, err := svc.SearchCandidates(ctx, Query{Title: "Title", Artist: "Artist", Duration: 200}, "example", "remote-1", 2)
	if err != nil {
		t.Fatalf("search candidates: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("candidates = %+v, want 2", got)
	}
	if got[0].Source != "example" || got[0].RemoteID != "remote-1" || !got[0].Synced {
		t.Fatalf("first candidate = %+v, want synced source lyrics", got[0])
	}
	if got[1].RemoteID != "early" || !got[1].Synced {
		t.Fatalf("second candidate = %+v, want synced duration-closest provider", got[1])
	}

	all, err := svc.SearchCandidates(ctx, Query{Title: "Title", Artist: "Artist", Duration: 200}, "example", "remote-1", CandidateLimit)
	if err != nil {
		t.Fatalf("search candidates: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("candidates = %+v, want 4", all)
	}
	wantIDs := []string{"remote-1", "early", "late", "unsynced"}
	for i, want := range wantIDs {
		if all[i].RemoteID != want {
			t.Fatalf("order[%d] = %q, want %q (all=%+v)", i, all[i].RemoteID, want, all)
		}
	}
	for _, item := range all {
		if item.RemoteID == "far" {
			t.Fatalf("duration mismatch was returned: %+v", item)
		}
		if !item.Exact {
			t.Fatalf("duration-compatible candidate not marked exact: %+v", item)
		}
	}
}

func TestSearchCandidatesCapsProviderResults(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	results := make([]Result, 0, 8)
	for i := 0; i < 8; i++ {
		results = append(results, Result{
			Source: "fake", RemoteID: string(rune('a' + i)), Title: "Title", Artist: "Artist",
			Duration: 100 + i%2, Synced: true, Content: "[00:01.00]line\n",
		})
	}
	svc.providersOverride = []Provider{fakeProvider{results: results}}
	got, err := svc.SearchCandidates(ctx, Query{Title: "Title", Artist: "Artist", Duration: 100}, "", "", 0)
	if err != nil {
		t.Fatalf("search candidates: %v", err)
	}
	if len(got) != CandidateLimit {
		t.Fatalf("candidate count = %d, want %d", len(got), CandidateLimit)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Duration < got[i-1].Duration {
			t.Fatalf("candidates not sorted by duration: %+v", got)
		}
	}
}

func TestSearchCandidatesPrefersOriginProvider(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	local := &namedProvider{name: "lrclib-local", results: []Result{{
		Source: "lrclib-local", RemoteID: "local", Title: "Song", Artist: "Artist",
		Duration: 200, Synced: true, Content: "[00:01.00]local\n",
	}}}
	origin := &namedProvider{name: "netease", results: []Result{{
		Source: "netease", RemoteID: "origin", Title: "Song", Artist: "Artist",
		Duration: 201, Synced: true, Content: "[00:01.00]origin\n",
	}}}
	svc.providersOverride = []Provider{local, origin}
	got, err := svc.SearchCandidates(ctx, Query{Title: "Song", Artist: "Artist", Duration: 200}, "netease", "", CandidateLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("candidates = %+v", got)
	}
	if got[0].Source != "netease" || got[1].Source != "lrclib-local" {
		t.Fatalf("order = %+v, want origin provider first", got)
	}
}

type namedProvider struct {
	name    string
	results []Result
}

func (p *namedProvider) Name() string { return p.name }
func (p *namedProvider) Search(context.Context, Query, int) ([]Result, error) {
	return p.results, nil
}

func TestSearchCandidatesWithoutDurationKeepsResults(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _ := newTestService(t)
	svc.providersOverride = []Provider{fakeProvider{results: []Result{
		{Source: "fake", RemoteID: "plain", Title: "Title", Duration: 50, Content: "plain\n"},
		{Source: "fake", RemoteID: "synced", Title: "Title", Duration: 300, Synced: true, Content: "[00:01.00]line\n"},
	}}}
	got, err := svc.SearchCandidates(ctx, Query{Title: "Title"}, "", "", CandidateLimit)
	if err != nil {
		t.Fatalf("search candidates: %v", err)
	}
	if len(got) != 2 || got[0].RemoteID != "synced" || got[1].RemoteID != "plain" {
		t.Fatalf("candidates = %+v, want synced first", got)
	}
}

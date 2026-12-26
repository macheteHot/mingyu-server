package online

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

type fakeSource struct {
	def sourcecfg.Definition
}

func (f fakeSource) Def() sourcecfg.Definition      { return f.def }
func (f fakeSource) Validate(string) bool           { return true }
func (f fakeSource) ParseURL(string) (string, bool) { return "", false }
func (f fakeSource) PageURL(string) string          { return "" }

type fakeSearcher struct {
	fakeSource
	tracks []Track
	err    error
	calls  *int
}

func (f fakeSearcher) Search(context.Context, string, int) ([]Track, error) {
	if f.calls != nil {
		(*f.calls)++
	}
	return f.tracks, f.err
}

type fakeDownloader struct {
	fakeSource
	err  error
	seen string
}

func (f *fakeDownloader) Download(_ context.Context, _ string, dir string) error {
	entries, _ := os.ReadDir(dir)
	if len(entries) > 0 {
		f.seen = entries[0].Name()
	}
	if f.err != nil {
		_ = os.WriteFile(filepath.Join(dir, "partial.txt"), []byte("x"), 0o600)
		return f.err
	}
	return os.WriteFile(filepath.Join(dir, "done.txt"), []byte("x"), 0o600)
}

type fakeHeaderer struct {
	fakeSource
	headers map[string]string
}

func (f fakeHeaderer) RequestHeaders() map[string]string { return f.headers }

func TestChainSearchFallsBack(t *testing.T) {
	def := sourcecfg.Definition{Name: "other", Label: "Other", Prefix: "ot"}
	firstCalls, secondCalls := 0, 0
	first := fakeSearcher{fakeSource{def}, nil, errors.New("412"), &firstCalls}
	second := fakeSearcher{fakeSource{def}, []Track{{ID: "ok"}}, nil, &secondCalls}

	chain := newChain(first, first, second)
	got, err := chain.Search(context.Background(), "q", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "ok" {
		t.Fatalf("Search = %+v, want fallback result", got)
	}
	if firstCalls != 1 || secondCalls != 1 {
		t.Fatalf("calls = %d, %d; want 1, 1", firstCalls, secondCalls)
	}
}

func TestChainSearchUnsupported(t *testing.T) {
	def := sourcecfg.Definition{Name: "other", Label: "Other", Prefix: "ot"}
	chain := newChain(fakeSource{def})
	if _, err := chain.Search(context.Background(), "q", 5); err == nil {
		t.Fatal("Search without a Searcher should fail")
	}
}

func TestChainDownloadResetsBetweenBackends(t *testing.T) {
	def := sourcecfg.Definition{Name: "other", Label: "Other", Prefix: "ot"}
	first := &fakeDownloader{fakeSource: fakeSource{def}, err: errors.New("fail")}
	second := &fakeDownloader{fakeSource: fakeSource{def}}

	chain := newChain(first, first, second)
	dir := t.TempDir()
	if err := chain.Download(context.Background(), "id", dir); err != nil {
		t.Fatal(err)
	}
	if second.seen != "" {
		t.Fatalf("second backend saw leftover %q in the staging dir", second.seen)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "done.txt" {
		t.Fatalf("dir = %v, want only done.txt", entries)
	}
}

func TestChainHeadersMerge(t *testing.T) {
	def := sourcecfg.Definition{Name: "other", Label: "Other", Prefix: "ot"}
	chain := newChain(fakeSource{def},
		fakeHeaderer{fakeSource{def}, map[string]string{"Referer": "https://www.other.com"}},
		fakeHeaderer{fakeSource{def}, map[string]string{"X-Test": "1"}},
	)
	h := chain.RequestHeaders()
	if h["Referer"] != "https://www.other.com" || h["X-Test"] != "1" {
		t.Fatalf("headers = %v", h)
	}
}

// A backend that only searches must not swallow the download: the chain moves
// on to the next backend that implements Downloader.
func TestChainDownloadSkipsBackendsWithoutDownloader(t *testing.T) {
	def := sourcecfg.Definition{Name: "other", Label: "Other", Prefix: "ot"}
	searcher := fakeSource{def}
	downloader := &fakeDownloader{fakeSource: fakeSource{def}}

	chain := newChain(searcher, searcher, downloader)
	dir := t.TempDir()
	if err := chain.Download(context.Background(), "id", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "done.txt")); err != nil {
		t.Fatalf("downloader backend did not run: %v", err)
	}
}

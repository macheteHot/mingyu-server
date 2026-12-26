package online

import (
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
)

func TestApplyCleanHints(t *testing.T) {
	model := ai.BatchResult{ID: "so-1", Title: "Model Title", Artist: "Model Artist", Album: "Model Album", Year: 1999}
	got := applyCleanHints(model, CleanHints{Title: "  Provided Title  ", Artist: "Provided Artist", Year: 2024})
	if got.ID != "so-1" || got.Title != "Provided Title" || got.Artist != "Provided Artist" ||
		got.Album != "Model Album" || got.Year != 2024 {
		t.Fatalf("applyCleanHints = %+v", got)
	}
	// Empty hints leave model output untouched.
	if again := applyCleanHints(model, CleanHints{}); again != model {
		t.Fatalf("empty hints changed result: %+v", again)
	}
	got = applyCleanHints(model, CleanHints{Album: "Provided Album"})
	if got.Title != "Model Title" || got.Album != "Provided Album" || got.Year != 1999 {
		t.Fatalf("partial hints = %+v", got)
	}
}

func TestSelectCleanPreviewResult(t *testing.T) {
	p := pendingCleanPreview{
		trackID: "so-1",
		model:   ai.BatchResult{ID: "so-1", Title: "Model Title", Artist: "Model Artist", Album: "Model Album", Year: 1999},
		candidates: []CleanMetadataCandidate{
			{Source: "catalog", SourceLabel: "Catalog", Title: "Candidate Title", Artist: "Candidate Artist", Album: "Candidate Album", Year: 2024, CoverURL: "https://example.com/a.jpg"},
		},
	}

	// -1 applies the model result only and skips metadata lookup.
	r, choice, err := selectCleanPreviewResult(p, -1)
	if err != nil || r.Title != "Model Title" || r.Album != "Model Album" {
		t.Fatalf("model result = %+v, err %v", r, err)
	}
	if choice == nil || choice.sourceID != "" || choice.result.CoverURL != "" {
		t.Fatalf("model-only choice = %+v", choice)
	}

	r, choice, err = selectCleanPreviewResult(p, 0)
	if err != nil {
		t.Fatalf("candidate result error: %v", err)
	}
	if r.Title != "Candidate Title" || r.Artist != "Candidate Artist" || r.Album != "Candidate Album" || r.Year != 2024 {
		t.Fatalf("candidate merge = %+v", r)
	}
	if choice.sourceID != "catalog" || choice.result.CoverURL != "https://example.com/a.jpg" {
		t.Fatalf("candidate choice = %+v", choice)
	}

	if _, _, err := selectCleanPreviewResult(p, 1); err == nil {
		t.Fatal("out-of-range selection should fail")
	}
}

func TestPreviewTokenSingleUseAndExpiry(t *testing.T) {
	s := &Service{}
	token, err := s.storePreview(pendingCleanPreview{trackID: "so-1", expires: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatalf("storePreview: %v", err)
	}
	p, err := s.takePreview(token)
	if err != nil || p.trackID != "so-1" {
		t.Fatalf("takePreview = %+v, %v", p, err)
	}
	if _, err := s.takePreview(token); err == nil {
		t.Fatal("preview token should be single-use")
	}

	expired, err := s.storePreview(pendingCleanPreview{trackID: "so-2", expires: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatalf("storePreview expired: %v", err)
	}
	if _, err := s.takePreview(expired); err == nil {
		t.Fatal("expired preview token should fail")
	}
	if _, err := s.takePreview(""); err == nil {
		t.Fatal("empty preview token should fail")
	}
}

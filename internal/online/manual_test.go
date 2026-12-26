package online

import (
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/plugin"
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
			{
				Source: "catalog", SourceLabel: "Catalog", ID: "cat-1",
				Title: "Candidate Title", Artist: "Candidate Artist", Album: "Candidate Album",
				AlbumArtist: "Album Artist", Year: 2024, TrackNumber: 3, DiscNumber: 2,
				Duration: 245, Genre: "Pop", Label: "Label", ISRC: "US-ABC-24-00001",
				UPC: "123456789012", Language: "en", PageURL: "https://example.com/song",
				CoverURL: "https://example.com/a.jpg", Lyrics: "la la",
			},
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
	if choice.result.ID != "cat-1" || choice.result.TrackNumber != 3 || choice.result.DiscNumber != 2 ||
		choice.result.Duration != 245 || choice.result.Genre != "Pop" || choice.result.Label != "Label" ||
		choice.result.ISRC != "US-ABC-24-00001" || choice.result.UPC != "123456789012" ||
		choice.result.Language != "en" || choice.result.PageURL != "https://example.com/song" ||
		choice.result.AlbumArtist != "Album Artist" || choice.result.Lyrics != "la la" {
		t.Fatalf("extended candidate fields lost: %+v", choice.result)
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

func TestCleanExtraTags(t *testing.T) {
	md := plugin.MetadataResult{
		AlbumArtist: "Album Artist", Genre: "Pop", Label: "Label", TrackNumber: 3, DiscNumber: 2,
		ISRC: "ISRC1", UPC: "UPC1", Language: "en",
		// Reference-only fields must never become file tags.
		Duration: 245, ID: "remote-id", PageURL: "https://example.com",
	}
	got := strings.Join(cleanExtraTags(md), "|")
	want := "album_artist=Album Artist|genre=Pop|label=Label|track=3|disc=2|isrc=ISRC1|upc=UPC1|language=en"
	if got != want {
		t.Fatalf("cleanExtraTags = %q, want %q", got, want)
	}
	if extra := cleanExtraTags(plugin.MetadataResult{}); len(extra) != 0 {
		t.Fatalf("empty metadata produced tags: %v", extra)
	}
}

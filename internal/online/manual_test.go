package online

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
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

func TestCatalogEditsPreserveHardLinks(t *testing.T) {
	ctx := context.Background()
	svc, st, dir := newAvatarTestService(t)
	seedArtistWithTrack(t, st, "ar-1", "Original", "")
	track, err := st.Track(ctx, "so-ar-1")
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "source.mp3")
	path := filepath.Join(svc.libraryDir, track.FilePath)
	data := []byte("unchanged audio")
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "anullsrc", "-t", "0.1", "-metadata", "title=Old", src).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		data, err = os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(src, data, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(src, path); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	md := plugin.MetadataResult{
		AlbumArtist: "Album Artist", Genre: "Pop", Label: "Label", TrackNumber: 3, DiscNumber: 2,
		ISRC: "ISRC1", UPC: "UPC1", Language: "en",
		// Reference-only fields must never become file tags.
		Duration: 245, ID: "remote-id", PageURL: "https://example.com",
	}
	if _, err := svc.applyClean(ctx, *track, ai.BatchResult{Title: "Clean", Artist: "First;Second", Album: "Record", Year: 2024}, false, &cleanMetadataChoice{result: md}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Track(ctx, track.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Clean" || got.AlbumArtistName != "Album Artist" || got.Genre != "Pop" || got.TrackNo != 3 || got.DiscNo != 2 || !got.Locked || len(got.Artists) != 2 || got.Duration != track.Duration {
		t.Fatalf("cleaned: %+v", got)
	}
	if err := svc.UpdateMetadata(ctx, track.ID, "Manual", got.ArtistName, got.AlbumName, 2025); err == nil {
		t.Fatal("edited locked track")
	}
	if err := svc.UpdateMetadata(ctx, track.ID, "Manual", got.ArtistName, got.AlbumName, 2025, MetadataOptions{IncludeLocked: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTrackLocked(ctx, track.ID, false); err != nil {
		t.Fatal(err)
	}
	var extra string
	if err := st.DB().QueryRow(`select label||isrc||upc||language from track_metadata where track_id=?`, track.ID).Scan(&extra); err != nil || extra != "LabelISRC1UPC1en" {
		t.Fatalf("extras %s: %v", extra, err)
	}
	if _, err := exec.LookPath("ffprobe"); err == nil && len(data) > 100 {
		sc := scanner.New(st, dir, testLogger(), nil)
		fresh, err := sc.IndexFile(ctx, store.Library{ID: track.LibraryID, RootPath: svc.libraryDir}, path, track.FilePath, ".mp3", "audio/mpeg")
		if err != nil || fresh.Title != "Manual" || fresh.Year != 2025 || fresh.ID != track.ID || fresh.AlbumID != got.AlbumID || len(fresh.Artists) != 2 || fresh.Size != before.Size() {
			t.Fatalf("rescan: %+v %v", fresh, err)
		}
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("hard link changed: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, data) {
		t.Fatal("audio changed")
	}
}

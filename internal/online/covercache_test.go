package online

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

type coverFakeSource struct {
	fakeSource
	hits *atomic.Int64
	data []byte
	ext  string
}

func (f *coverFakeSource) FetchThumbnail(_ context.Context, _ string, destBase string) error {
	f.hits.Add(1)
	ext := f.ext
	if ext == "" {
		ext = ".jpg"
	}
	return os.WriteFile(destBase+ext, f.data, 0o600)
}

func newCoverTestService(t *testing.T, dataDir string, src *coverFakeSource) *Service {
	t.Helper()
	svc := New(config.External{Enabled: true}, dataDir, t.TempDir(), nil, nil, nil, nil, testLogger())
	def := sourcecfg.Definition{Name: "fake", Label: "Fake", Prefix: "fk", Plugin: true}
	src.fakeSource = fakeSource{def}
	chain := newChain(src, src)
	svc.sources[def.Name] = chain
	svc.byPrefix[def.Prefix] = chain
	return svc
}

func TestOnlineCoverRefAndFetch(t *testing.T) {
	dataDir := t.TempDir()
	var hits atomic.Int64
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("fake-jpeg")...)
	src := &coverFakeSource{hits: &hits, data: jpeg}
	svc := newCoverTestService(t, dataDir, src)

	id := svc.CoverRef("fk", "song1")
	bySourceName := svc.CoverRef("fake", "song1")
	if id == "" || id != bySourceName || !regexp.MustCompile(`^oc-[0-9a-f]{48}$`).MatchString(id) {
		t.Fatalf("cover id = %q / %q", id, bySourceName)
	}
	if len(id) > 64 {
		t.Fatalf("cover id length = %d, exceeds endpoint limit", len(id))
	}
	if other := svc.CoverRef("fk", "song2"); other == id {
		t.Fatalf("different tracks got the same cover id %q", id)
	}

	dest := filepath.Join(t.TempDir(), id+".jpg")
	if err := svc.EnsureOnlineCover(context.Background(), id, dest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dest); err != nil || !bytes.Equal(data, jpeg) {
		t.Fatalf("cached cover = %q, %v", data, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("thumbnail fetches = %d, want 1", hits.Load())
	}
	// Second call serves the cached JPEG without touching the plugin again.
	if err := svc.EnsureOnlineCover(context.Background(), id, dest); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("cached call fetched thumbnail again: %d", hits.Load())
	}

	// Mapping survives a core restart (new Service with the same cache dir).
	src2 := &coverFakeSource{hits: &hits, data: jpeg}
	svc2 := newCoverTestService(t, dataDir, src2)
	dest2 := filepath.Join(t.TempDir(), id+".jpg")
	if err := svc2.EnsureOnlineCover(context.Background(), id, dest2); err != nil {
		t.Fatalf("cover mapping was not persisted: %v", err)
	}
	if _, err := os.Stat(dest2); err != nil {
		t.Fatal(err)
	}

	if err := svc.EnsureOnlineCover(context.Background(), "oc-unknown", dest); err == nil {
		t.Fatal("unknown cover id should fail")
	}
}

func TestOnlineCoverConvertsPNGToJPEG(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	var pngData bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	src := &coverFakeSource{hits: &hits, data: pngData.Bytes(), ext: ".png"}
	svc := newCoverTestService(t, t.TempDir(), src)
	id := svc.CoverRef("fk", "song-png")
	dest := filepath.Join(t.TempDir(), id+".jpg")
	if err := svc.EnsureOnlineCover(context.Background(), id, dest); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
		t.Fatalf("converted cover is not JPEG: % x", data[:min(8, len(data))])
	}
	if hits.Load() != 1 {
		t.Fatalf("thumbnail fetches = %d, want 1", hits.Load())
	}
	// The temporary source image is cleaned up.
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), filepath.Base(dest[:len(dest)-len(".jpg")])+".src.png")); !os.IsNotExist(err) {
		t.Fatalf("temporary cover file left behind: %v", err)
	}
}

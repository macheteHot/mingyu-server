package transcode

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSpecFor(t *testing.T) {
	for _, format := range []string{"mp3", "aac", "opus", "flac", "wav"} {
		sp, err := specFor(format, 0, "track.flac")
		if err != nil {
			t.Fatalf("specFor(%q): %v", format, err)
		}
		if sp.ext == "" || sp.contentType == "" {
			t.Fatalf("specFor(%q) = %+v", format, sp)
		}
	}
	if _, err := specFor("bogus", 0, "track.flac"); err == nil {
		t.Fatal("specFor accepted an unsupported format")
	}
	if sp, _ := specFor("mp3", 1000, "track.flac"); sp.defaultBR != 512 {
		t.Fatalf("mp3 bitrate = %d, want capped at 512", sp.defaultBR)
	}
}

func TestSpecForFLACFromDSD(t *testing.T) {
	sp, err := specFor("flac", 0, "track.dsf")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(sp.args, " ")
	if !strings.Contains(args, "-ar 88200") || !strings.Contains(args, "-sample_fmt s32") {
		t.Fatalf("dsf flac args = %q, want 88.2 kHz/24-bit output", args)
	}

	sp, err = specFor("flac", 0, "track.flac")
	if err != nil {
		t.Fatal(err)
	}
	if args := strings.Join(sp.args, " "); strings.Contains(args, "-ar") {
		t.Fatalf("flac -> flac args = %q, want no resampling", args)
	}
}

func TestServeAtRangeAndSharedJob(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\nfor a in \"$@\"; do out=\"$a\"; done\nif [ \"$out\" != \"pipe:1\" ]; then printf 'wrong-target' > \"$out\"; exit 0; fi\necho run >> \"$TRANSCODE_COUNT_FILE\"\nprintf 'first'\nsleep 0.3\nprintf 'second'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(dir, "runs")
	t.Setenv("TRANSCODE_COUNT_FILE", counter)
	prev := ffmpegBin
	ffmpegBin = bin
	defer func() { ffmpegBin = prev }()

	src := filepath.Join(dir, "fake.flac")
	if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	svc := New(cacheDir, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// First full GET and a concurrent bytes=0-1 probe attach to one job and
	// both wait for the completed cache, so the probe cannot get a length
	// mismatch or start a second ffmpeg.
	type result struct {
		rec *httptest.ResponseRecorder
		err error
	}
	run := func(method, rangeHeader string) chan result {
		ch := make(chan result, 1)
		go func() {
			req := httptest.NewRequest(method, "/api/v1/stream", nil)
			if rangeHeader != "" {
				req.Header.Set("Range", rangeHeader)
			}
			rec := httptest.NewRecorder()
			err := svc.ServeAt(rec, req, "so-1", src, 1, "mp3", 192, 0, ServeOptions{SampleRate: 44100})
			ch <- result{rec, err}
		}()
		return ch
	}
	fullCh := run(http.MethodGet, "")
	time.Sleep(30 * time.Millisecond)
	probeCh := run(http.MethodGet, "bytes=0-1")
	full := <-fullCh
	probe := <-probeCh
	if full.err != nil || probe.err != nil {
		t.Fatalf("ServeAt errors: full=%v probe=%v", full.err, probe.err)
	}
	fullRec, probeRec := full.rec, probe.rec
	if fullRec.Code != http.StatusOK || fullRec.Body.String() != "firstsecond" {
		t.Fatalf("full = %d %q", fullRec.Code, fullRec.Body.String())
	}
	if fullRec.Header().Get("Accept-Ranges") != "bytes" || fullRec.Header().Get("Content-Length") != "11" ||
		fullRec.Header().Get("ETag") == "" || fullRec.Header().Get("Last-Modified") == "" {
		t.Fatalf("full headers = %v", fullRec.Header())
	}
	if fullRec.Header().Get("X-Mingyu-Format") != "mp3" || fullRec.Header().Get("X-Mingyu-BitRate") != "192" ||
		fullRec.Header().Get("X-Mingyu-SampleRate") != "44100" || fullRec.Header().Get("X-Mingyu-Size") != "11" ||
		fullRec.Header().Get("X-Mingyu-Transcoded") != "true" {
		t.Fatalf("full metadata = %v", fullRec.Header())
	}
	if probeRec.Code != http.StatusPartialContent || probeRec.Body.String() != "fi" ||
		probeRec.Header().Get("Content-Range") != "bytes 0-1/11" || probeRec.Header().Get("Content-Length") != "2" {
		t.Fatalf("probe = %d %q %v", probeRec.Code, probeRec.Body.String(), probeRec.Header())
	}
	runs, err := os.ReadFile(counter)
	if err != nil || strings.Count(string(runs), "run") != 1 {
		t.Fatalf("ffmpeg runs = %q, %v", runs, err)
	}

	// Cached HEAD, suffix range and unsatisfiable range all use the same file
	// and never start another ffmpeg.
	head := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodHead, "/api/v1/stream", nil)
	if err := svc.ServeAt(head, req, "so-1", src, 1, "mp3", 192, 0); err != nil {
		t.Fatal(err)
	}
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "11" ||
		head.Header().Get("Accept-Ranges") != "bytes" || head.Header().Get("ETag") == "" {
		t.Fatalf("HEAD = %d %v", head.Code, head.Header())
	}
	suffix := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil)
	req.Header.Set("Range", "bytes=-6")
	if err := svc.ServeAt(suffix, req, "so-1", src, 1, "mp3", 192, 0); err != nil {
		t.Fatal(err)
	}
	if suffix.Code != http.StatusPartialContent || suffix.Body.String() != "second" ||
		suffix.Header().Get("Content-Range") != "bytes 5-10/11" {
		t.Fatalf("suffix = %d %q %v", suffix.Code, suffix.Body.String(), suffix.Header())
	}
	bad := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil)
	req.Header.Set("Range", "bytes=50-60")
	if err := svc.ServeAt(bad, req, "so-1", src, 1, "mp3", 192, 0); err != nil {
		t.Fatal(err)
	}
	if bad.Code != http.StatusRequestedRangeNotSatisfiable ||
		bad.Header().Get("Content-Range") != "bytes */11" {
		t.Fatalf("unsatisfiable = %d %v", bad.Code, bad.Header())
	}
	runs, err = os.ReadFile(counter)
	if err != nil || strings.Count(string(runs), "run") != 1 {
		t.Fatalf("cached ffmpeg runs = %q, %v", runs, err)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache entries = %v, %v", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(cacheDir, entries[0].Name()))
	if err != nil || string(data) != "firstsecond" {
		t.Fatalf("cached transcode = %q, %v", data, err)
	}
}

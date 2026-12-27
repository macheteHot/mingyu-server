package online

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

func newRangePluginServer(t *testing.T, body []byte, hits *atomic.Int64) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(plugin.Manifest{
			APIVersion:   1,
			ID:           "fake",
			Label:        "Fake",
			Prefix:       "fk",
			Capabilities: []string{plugin.CapSourceStream},
		})
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/v1/source/stream", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, `{"error":{"code":"auth_required","message":"bad token"}}`, http.StatusUnauthorized)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "audio/webm")
		w.Header().Set("Accept-Ranges", "bytes")
		start, end := 0, len(body)-1
		status := http.StatusOK
		if raw := strings.TrimSpace(r.Header.Get("Range")); strings.HasPrefix(raw, "bytes=") {
			parts := strings.SplitN(strings.TrimPrefix(raw, "bytes="), "-", 2)
			s, err := strconv.Atoi(parts[0])
			if err != nil || s < 0 || s >= len(body) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(body)))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			start = s
			if len(parts) == 2 && parts[1] != "" {
				if e, err := strconv.Atoi(parts[1]); err == nil && e < end {
					end = e
				}
			}
			status = http.StatusPartialContent
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(body)))
		}
		part := body[start : end+1]
		w.Header().Set("Content-Length", strconv.Itoa(len(part)))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = w.Write(part)
		}
	})
	return httptest.NewServer(mux)
}

func writeFakeBin(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServePluginRemoteMP4FaststartAndGrowingRangeCache(t *testing.T) {
	dir := t.TempDir()
	body := make([]byte, 4032)
	for i := range body {
		body[i] = byte(i % 251)
	}
	binary.BigEndian.PutUint32(body[0:], 16)
	copy(body[4:8], "ftyp")
	binary.BigEndian.PutUint32(body[16:], 16)
	copy(body[20:24], "moov")
	binary.BigEndian.PutUint32(body[32:], uint32(len(body)-32))
	copy(body[36:40], "mdat")

	var mu sync.Mutex
	var rangeRequests []string
	fullStreams := 0
	release := make(chan struct{})
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(plugin.Manifest{
			APIVersion: 1, ID: "fake", Label: "Fake", Prefix: "fk",
			Capabilities: []string{plugin.CapSourceStream},
		})
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/v1/source/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		if raw := strings.TrimSpace(r.Header.Get("Range")); raw != "" {
			mu.Lock()
			rangeRequests = append(rangeRequests, raw)
			mu.Unlock()
			parts := strings.SplitN(strings.TrimPrefix(raw, "bytes="), "-", 2)
			start, _ := strconv.Atoi(parts[0])
			end := len(body) - 1
			if len(parts) == 2 && parts[1] != "" {
				if e, err := strconv.Atoi(parts[1]); err == nil && e < end {
					end = e
				}
			}
			if start < 0 || start >= len(body) {
				http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			part := body[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(part)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(part)
			return
		}
		mu.Lock()
		fullStreams++
		mu.Unlock()
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body[:64])
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-release
		_, _ = w.Write(body[64:])
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	defer doRelease()

	probe := writeFakeBin(t, dir, "ffprobe", "#!/bin/sh\nprintf 'codec_name=aac\\nbit_rate=128000\\nformat_name=mov,mp4,m4a,3gp,3g2,mj2\\n'\n")
	prevProbe := ffprobeBin
	ffprobeBin = probe
	defer func() { ffprobeBin = prevProbe }()
	svc := newPluginTestService(t, srv)
	svc.SetTranscoder(transcode.New(filepath.Join(dir, "transcode"), testLogger(), 2))
	serveRange := func(rawRange string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req.Header.Set("Range", rawRange)
		rec := httptest.NewRecorder()
		if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
			t.Fatalf("Serve(%s): %v", rawRange, err)
		}
		return rec
	}

	// AVPlayer probe: 206 from the growing raw cache while the single full
	// upstream stream is still blocked after its first chunk.
	rec := serveRange("bytes=0-1")
	if rec.Code != http.StatusPartialContent || len(rec.Body.Bytes()) != 2 ||
		string(rec.Body.Bytes()) != string(body[:2]) ||
		rec.Header().Get("Content-Range") != "bytes 0-1/4032" ||
		rec.Header().Get("Content-Length") != "2" ||
		rec.Header().Get("Accept-Ranges") != "bytes" ||
		rec.Header().Get("Content-Type") != "audio/mp4" {
		t.Fatalf("first range = %d len=%d headers=%v", rec.Code, rec.Body.Len(), rec.Header())
	}
	// A second finite Range reuses the same raw cache job and cached faststart
	// result; it must not re-scan MP4 atoms or start another upstream stream.
	rec = serveRange("bytes=0-31")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != string(body[:32]) ||
		rec.Header().Get("Content-Range") != "bytes 0-31/4032" ||
		rec.Header().Get("Content-Length") != "32" {
		t.Fatalf("second range = %d len=%d headers=%v", rec.Code, rec.Body.Len(), rec.Header())
	}
	mu.Lock()
	gotRanges := append([]string(nil), rangeRequests...)
	gotFull := fullStreams
	mu.Unlock()
	wantProbeRanges := []string{"bytes=0-0", "bytes=0-15", "bytes=16-31"}
	if len(gotRanges) != len(wantProbeRanges) {
		t.Fatalf("range requests = %v, want only initial probes %v", gotRanges, wantProbeRanges)
	}
	for i, want := range wantProbeRanges {
		if gotRanges[i] != want {
			t.Fatalf("range requests = %v, want only initial probes %v", gotRanges, wantProbeRanges)
		}
	}
	if gotFull != 1 {
		t.Fatalf("full upstream streams = %d, want 1", gotFull)
	}

	doRelease()
	cacheDir := filepath.Join(svc.cacheDir, "playback", playbackCacheKey("fake", "song1"))
	deadline := time.Now().Add(2 * time.Second)
	for findCacheAudio(cacheDir) == "" {
		if time.Now().After(deadline) {
			t.Fatal("raw playback cache was not completed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec = serveRange("bytes=40-41")
	if rec.Code != http.StatusPartialContent || len(rec.Body.Bytes()) != 2 ||
		string(rec.Body.Bytes()) != string(body[40:42]) ||
		rec.Header().Get("Content-Range") != "bytes 40-41/4032" {
		t.Fatalf("cached range = %d len=%d headers=%v", rec.Code, rec.Body.Len(), rec.Header())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(rangeRequests) != len(wantProbeRanges) || fullStreams != 1 {
		t.Fatalf("plugin called again for cached range: ranges=%v full=%d", rangeRequests, fullStreams)
	}
}

func TestParseSingleByteRange(t *testing.T) {
	cases := []struct {
		raw        string
		total      int64
		start, end int64
		ok, unsat  bool
	}{
		{"bytes=0-1", 10, 0, 1, true, false},
		{"bytes=2-", 10, 2, 9, true, false},
		{"bytes=-3", 10, 7, 9, true, false},
		{"bytes=5-99", 10, 5, 9, true, false},
		{"bytes=10-12", 10, 0, 0, true, true},
		{"bytes=3-1", 10, 0, 0, false, false},
		{"bytes=0-1,3-4", 10, 0, 0, false, false},
	}
	for _, tc := range cases {
		start, end, ok, unsat := parseSingleByteRange(tc.raw, tc.total)
		if start != tc.start || end != tc.end || ok != tc.ok || unsat != tc.unsat {
			t.Fatalf("parseSingleByteRange(%q,%d) = %d,%d,%v,%v; want %d,%d,%v,%v",
				tc.raw, tc.total, start, end, ok, unsat, tc.start, tc.end, tc.ok, tc.unsat)
		}
	}
}

func TestServePluginRemoteTranscodeUsesSharedTranscoder(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runsFile := filepath.Join(dir, "runs")
	argsFile := filepath.Join(dir, "args")
	t.Setenv("FFMPEG_RUNS", runsFile)
	t.Setenv("FFMPEG_ARGS", argsFile)
	probe := writeFakeBin(t, binDir, "ffprobe", "#!/bin/sh\nprintf 'codec_name=aac\\nbit_rate=128000\\nformat_name=mov,mp4,m4a,3gp,3g2,mj2\\n'\n")
	writeFakeBin(t, binDir, "ffmpeg", "#!/bin/sh\necho RUN >> \"$FFMPEG_RUNS\"\nprintf '%s\\n' \"$*\" >> \"$FFMPEG_ARGS\"\nprintf 'OUT'\n")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prevProbe := ffprobeBin
	ffprobeBin = probe
	defer func() { ffprobeBin = prevProbe }()

	var hits atomic.Int64
	srv := newRangePluginServer(t, []byte("0123456789"), &hits)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	svc.SetTranscoder(transcode.New(filepath.Join(dir, "transcode"), testLogger(), 2))

	req := httptest.NewRequest(http.MethodGet, "/stream?format=mp3&maxBitRate=64", nil)
	rec := httptest.NewRecorder()
	if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "OUT" {
		t.Fatalf("response = %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "audio/mpeg" || h.Get("X-Mingyu-Transcoded") != "true" ||
		h.Get("X-Mingyu-Format") != "mp3" || h.Get("X-Mingyu-BitRate") != "64" {
		t.Fatalf("headers = %v", h)
	}
	// The server fed the plugin stream URL and auth header directly to the
	// shared transcoder instead of downloading the raw file into the playback
	// cache first. One range probe checked that the plugin is streamable.
	if hits.Load() != 1 {
		t.Fatalf("stream calls = %d, want 1 range probe", hits.Load())
	}
	if p := findCacheAudio(filepath.Join(svc.cacheDir, "playback", playbackCacheKey("fake", "song1"))); p != "" {
		t.Fatalf("remote transcode unexpectedly wrote raw playback cache: %s", p)
	}
	logData, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/v1/source/stream?id=song1", "Authorization: Bearer secret", "libmp3lame", "pipe:1"} {
		if !strings.Contains(string(logData), want) {
			t.Fatalf("ffmpeg args missing %q: %s", want, logData)
		}
	}
	if data, _ := os.ReadFile(runsFile); strings.Count(string(data), "RUN") != 1 {
		t.Fatalf("ffmpeg runs = %q, want 1", data)
	}

	// The second request reuses the shared transcode cache.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/stream?format=mp3&maxBitRate=64", nil)
	if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "OUT" {
		t.Fatalf("cached response = %d %q", rec.Code, rec.Body.String())
	}
	if data, _ := os.ReadFile(runsFile); strings.Count(string(data), "RUN") != 1 {
		t.Fatalf("ffmpeg runs after cache hit = %q, want 1", data)
	}
	if hits.Load() != 1 {
		t.Fatalf("stream calls after cached play = %d, want 1", hits.Load())
	}
}

func TestServePluginRemoteDirectProxyAndCache(t *testing.T) {
	dir := t.TempDir()
	probe := writeFakeBin(t, dir, "ffprobe", "#!/bin/sh\nprintf 'codec_name=opus\\nbit_rate=96000\\nformat_name=matroska,webm\\n'\n")
	prevProbe := ffprobeBin
	ffprobeBin = probe
	defer func() { ffprobeBin = prevProbe }()

	var hits atomic.Int64
	srv := newRangePluginServer(t, []byte("0123456789"), &hits)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	svc.SetTranscoder(transcode.New(filepath.Join(dir, "transcode"), testLogger(), 2))

	// Cold plain GET streams directly and fills the playback cache.
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rec := httptest.NewRecorder()
	if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "0123456789" {
		t.Fatalf("direct response = %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "audio/webm") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if hits.Load() != 2 {
		t.Fatalf("stream calls = %d, want 2 (range probe + raw stream)", hits.Load())
	}

	// Once the cache exists, ranged playback is served from the cached raw file
	// without hitting the plugin again.
	req = httptest.NewRequest(http.MethodGet, "/stream", nil)
	req.Header.Set("Range", "bytes=2-5")
	rec = httptest.NewRecorder()
	if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" ||
		rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("cached range = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if hits.Load() != 2 {
		t.Fatalf("stream calls after cached range = %d, want 2", hits.Load())
	}

	// A cold ranged request is proxied with the plugin's Range support.
	req = httptest.NewRequest(http.MethodGet, "/stream", nil)
	req.Header.Set("Range", "bytes=0-2")
	rec = httptest.NewRecorder()
	if err := svc.Serve(rec, req, "fk", "song2"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "012" ||
		rec.Header().Get("Content-Range") != "bytes 0-2/10" {
		t.Fatalf("cold range = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if hits.Load() != 4 {
		t.Fatalf("stream calls after cold range = %d, want 4", hits.Load())
	}
}

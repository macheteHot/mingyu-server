package online

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

type cacheFakeSource struct {
	fakeSource
	hits  *atomic.Int64
	body  []byte
	delay time.Duration
}

func (f *cacheFakeSource) Download(ctx context.Context, _ string, dir string) error {
	f.hits.Add(1)
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return os.WriteFile(filepath.Join(dir, "audio.webm"), f.body, 0o600)
}

func newCacheTestService(t *testing.T, src *cacheFakeSource) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	svc := New(config.External{Enabled: true}, dir, t.TempDir(), nil, nil, nil, nil, testLogger())
	def := sourcecfg.Definition{Name: "fake", Label: "Fake", Prefix: "fk", Plugin: true}
	src.fakeSource = fakeSource{def}
	chain := newChain(src, src)
	svc.sources[def.Name] = chain
	svc.byPrefix[def.Prefix] = chain
	return svc, filepath.Join(dir, "cache", "playback", playbackCacheKey(def.Name, "song1"))
}

func TestPlaybackCacheSharesDownloadAndServesRange(t *testing.T) {
	var hits atomic.Int64
	src := &cacheFakeSource{hits: &hits, body: []byte("0123456789"), delay: 80 * time.Millisecond}
	svc, _ := newCacheTestService(t, src)

	// Two simultaneous first requests share one source.stream download.
	type result struct {
		rec *httptest.ResponseRecorder
		err error
	}
	ch := make(chan result, 2)
	for range 2 {
		go func() {
			req := httptest.NewRequest(http.MethodGet, "/stream", nil)
			rec := httptest.NewRecorder()
			ch <- result{rec, svc.Serve(rec, req, "fk", "song1")}
		}()
	}
	for range 2 {
		res := <-ch
		if res.err != nil || res.rec.Code != http.StatusOK || res.rec.Body.String() != "0123456789" {
			t.Fatalf("play = %d %q err=%v", res.rec.Code, res.rec.Body.String(), res.err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("download calls = %d, want 1", hits.Load())
	}

	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	req.Header.Set("Range", "bytes=2-5")
	rec := httptest.NewRecorder()
	if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" ||
		rec.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("range = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if hits.Load() != 1 {
		t.Fatalf("cached play called source.stream again: %d", hits.Load())
	}
}

func TestPurgePlaybackCache(t *testing.T) {
	svc, dir := newCacheTestService(t, &cacheFakeSource{hits: &atomic.Int64{}, body: []byte("audio")})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "audio.webm"), []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !svc.PurgePlaybackCache("fake", "song1") {
		t.Fatal("expected existing playback cache to be purged")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("playback cache still exists: %v", err)
	}
	if svc.PurgePlaybackCache("fake", "song1") {
		t.Fatal("second purge reported removal")
	}
}

func mp4Atom(typ string, payload []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(8+len(payload)))
	b.WriteString(typ)
	b.Write(payload)
	return b.Bytes()
}

func TestIsFaststart(t *testing.T) {
	dir := t.TempDir()
	fast := filepath.Join(dir, "fast.m4a")
	if err := os.WriteFile(fast, append(mp4Atom("ftyp", []byte("M4A ")), append(mp4Atom("moov", []byte("x")), mp4Atom("mdat", []byte("y"))...)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if !isFaststart(fast) {
		t.Fatal("moov before mdat was not faststart")
	}
	slow := filepath.Join(dir, "slow.m4a")
	if err := os.WriteFile(slow, append(mp4Atom("ftyp", []byte("M4A ")), append(mp4Atom("mdat", []byte("y")), mp4Atom("moov", []byte("x"))...)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if isFaststart(slow) {
		t.Fatal("moov after mdat was reported faststart")
	}
}

func writeExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestEnsurePlayableRemuxTranscodeAndReuse(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(binDir, "ffprobe")
	ffmpeg := filepath.Join(binDir, "ffmpeg")
	logPath := filepath.Join(dir, "ffmpeg.log")
	t.Setenv("FFMPEG_LOG", logPath)
	writeExecutable(t, probe, "#!/bin/sh\nprintf 'codec_name=aac\\nbit_rate=128000\\nformat_name=mov,mp4,m4a,3gp,3g2,mj2\\n'\n")
	writeExecutable(t, ffmpeg, "#!/bin/sh\necho \"$@\" >> \"$FFMPEG_LOG\"\nfor a in \"$@\"; do out=\"$a\"; done\nprintf 'PREPARED' > \"$out\"\n")
	oldProbe, oldFFmpeg := ffprobeBin, ffmpegBin
	ffprobeBin, ffmpegBin = probe, ffmpeg
	defer func() { ffprobeBin, ffmpegBin = oldProbe, oldFFmpeg }()

	svc := New(config.External{Enabled: true}, dir, t.TempDir(), nil, nil, nil, nil, testLogger())
	fakeDef := sourcecfg.Definition{Name: "fake", Label: "Fake", Prefix: "fk", Plugin: true}
	fake := &cacheFakeSource{hits: &atomic.Int64{}}
	fake.fakeSource = fakeSource{fakeDef}
	fakeChain := newChain(fake, fake)
	svc.sources[fakeDef.Name] = fakeChain
	svc.byPrefix[fakeDef.Prefix] = fakeChain
	cacheDir := filepath.Join(svc.cacheDir, "playback", playbackCacheKey("fake", "song1"))
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(cacheDir, "audio.m4a")
	nonFaststart := append(mp4Atom("ftyp", []byte("M4A ")), append(mp4Atom("mdat", []byte("payload")), mp4Atom("moov", []byte("index"))...)...)
	if err := os.WriteFile(raw, nonFaststart, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// AAC in a non-faststart MP4 needs only a lossless faststart remux.
	f, err := svc.ensurePlayable(ctx, "fk", "song1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(f.path) != "play.faststart.m4a" || f.contentType != "audio/mp4" {
		t.Fatalf("faststart result = %+v", f)
	}
	if data, err := os.ReadFile(f.path); err != nil || string(data) != "PREPARED" {
		t.Fatalf("prepared = %q, %v", data, err)
	}
	if _, err := os.Stat(raw); err != nil {
		t.Fatalf("raw original was removed: %v", err)
	}
	again, err := svc.ensurePlayable(ctx, "fk", "song1", "", "")
	if err != nil || again.path != f.path {
		t.Fatalf("second ensurePlayable = %+v, %v", again, err)
	}
	logData, _ := os.ReadFile(logPath)
	if n := strings.Count(string(logData), "\n"); n != 1 {
		t.Fatalf("ffmpeg runs after cache hit = %d, log=%q", n, logData)
	}
	if !strings.Contains(string(logData), "-movflags +faststart") || !strings.Contains(string(logData), "-c copy") {
		t.Fatalf("remux args = %q", logData)
	}

	// A smaller requested bitrate forces a mp3 derivative in the same cache.
	mp3, err := svc.ensurePlayable(ctx, "fk", "song1", "mp3", "64")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(mp3.path) != "play.mp3.64.mp3" || mp3.contentType != "audio/mpeg" {
		t.Fatalf("mp3 result = %+v", mp3)
	}
	logData, _ = os.ReadFile(logPath)
	if !strings.Contains(string(logData), "libmp3lame") {
		t.Fatalf("mp3 ffmpeg args = %q", logData)
	}

	// Unsupported codec in .m4a (ALAC) is transcoded by default, not served raw.
	writeExecutable(t, probe, "#!/bin/sh\nprintf 'codec_name=alac\\nbit_rate=1000000\\nformat_name=mov,mp4,m4a,3gp,3g2,mj2\\n'\n")
	alacDir := filepath.Join(svc.cacheDir, "playback", playbackCacheKey("fake", "song2"))
	if err := os.MkdirAll(alacDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alacDir, "audio.m4a"), nonFaststart, 0o600); err != nil {
		t.Fatal(err)
	}
	alac, err := svc.ensurePlayable(ctx, "fk", "song2", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(alac.path) != "play.flac.0.flac" || alac.contentType != "audio/flac" {
		t.Fatalf("alac result = %+v", alac)
	}
}

func TestCleanupPlaybackCacheTTLAndActiveTemps(t *testing.T) {
	svc := New(config.External{Enabled: true}, t.TempDir(), t.TempDir(), nil, nil, nil, nil, testLogger())
	base := filepath.Join(svc.cacheDir, "playback")
	oldDir := filepath.Join(base, "old")
	freshDir := filepath.Join(base, "fresh")
	activeTmp := filepath.Join(base, "active.tmp")
	for _, d := range []string{oldDir, freshDir, activeTmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "audio.webm"), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-playbackCacheTTL - time.Hour)
	_ = os.Chtimes(oldDir, old, old)
	_ = os.Chtimes(filepath.Join(oldDir, "audio.webm"), old, old)

	svc.cleanupPlaybackCache()
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expired cache dir still exists: %v", err)
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatalf("fresh cache dir was removed: %v", err)
	}
	if _, err := os.Stat(activeTmp); err != nil {
		t.Fatalf("active temp dir was removed: %v", err)
	}
}

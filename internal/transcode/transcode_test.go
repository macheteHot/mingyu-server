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

func TestRemoveTrackCacheOnlyDeletesThatTrack(t *testing.T) {
	dir := t.TempDir()
	svc := New(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, name := range []string{
		"so-1.123.mp3.192.mp3",
		"so-1.456.mp3.192.off1.5.mp3",
		"so-1.789.mp3.192.mp3.tmp",
		"so-10.123.mp3.192.mp3",
		"other.123.mp3.192.mp3",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := svc.RemoveTrackCache("so-1")
	if err != nil || removed != 3 {
		t.Fatalf("RemoveTrackCache = %d, %v; want 3", removed, err)
	}
	for _, name := range []string{"so-1.123.mp3.192.mp3", "so-1.456.mp3.192.off1.5.mp3", "so-1.789.mp3.192.mp3.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", name, err)
		}
	}
	for _, name := range []string{"so-10.123.mp3.192.mp3", "other.123.mp3.192.mp3"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s removed: %v", name, err)
		}
	}
	// A missing cache directory is not an error.
	empty := New(filepath.Join(t.TempDir(), "missing"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if n, err := empty.RemoveTrackCache("so-1"); n != 0 || err != nil {
		t.Fatalf("missing dir = %d, %v", n, err)
	}
}

func TestServeAtStreamsBeforeJobFinishes(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	release := filepath.Join(dir, "release")
	script := "#!/bin/sh\nprintf 'first'\nwhile [ ! -f \"$TRANSCODE_RELEASE_FILE\" ]; do sleep 0.02; done\nprintf 'second'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRANSCODE_RELEASE_FILE", release)
	defer func() { _ = os.WriteFile(release, []byte("go"), 0o644) }()
	prev := ffmpegBin
	ffmpegBin = bin
	defer func() { ffmpegBin = prev }()

	src := filepath.Join(dir, "fake.flac")
	if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := svc.ServeAt(w, r, "so-1", src, 1, "mp3", 192, 0); err != nil {
			t.Errorf("ServeAt: %v", err)
		}
	}))
	defer srv.Close()

	// Response headers/first bytes must arrive while ffmpeg is still blocked
	// on the release file, i.e. before the whole track is transcoded.
	type result struct {
		resp *http.Response
		err  error
	}
	got := make(chan result, 1)
	go func() {
		resp, err := srv.Client().Get(srv.URL)
		got <- result{resp, err}
	}()
	var resp *http.Response
	select {
	case res := <-got:
		if res.err != nil {
			t.Fatal(res.err)
		}
		resp = res.resp
	case <-time.After(2 * time.Second):
		t.Fatal("response did not start before the transcode job finished")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	head := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatalf("read first bytes: %v", err)
	}
	if string(head) != "first" {
		t.Fatalf("first bytes = %q", head)
	}
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "second" {
		t.Fatalf("rest = %q", rest)
	}
}

func TestAVPlayerRequestsWaitForCompletedCache(t *testing.T) {
	cases := []struct {
		name        string
		rangeHeader string
		headers     map[string]string
		wantStatus  int
		wantRange   string
		wantLength  string
		wantBody    string
	}{
		{
			name:        "range probe",
			rangeHeader: "bytes=0-1",
			headers:     map[string]string{"User-Agent": "AppleCoreMedia/1.0.0.24C101 (iPhone; U; CPU OS 27_3_1 like Mac OS X; zh_cn)"},
			wantStatus:  http.StatusPartialContent,
			wantRange:   "bytes 0-1/11",
			wantLength:  "2",
			wantBody:    "fi",
		},
		{
			name:        "avplayer session probe",
			rangeHeader: "bytes=0-1",
			headers:     map[string]string{"X-Playback-Session-Id": "FF5142B0-D525-4702-A4F6-817C2239B2FB"},
			wantStatus:  http.StatusPartialContent,
			wantRange:   "bytes 0-1/11",
			wantLength:  "2",
			wantBody:    "fi",
		},
		{
			name:       "icy retry",
			headers:    map[string]string{"Icy-Metadata": "1", "User-Agent": "AppleCoreMedia/1.0.0.24C101"},
			wantStatus: http.StatusOK,
			wantLength: "11",
			wantBody:   "firstsecond",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "ffmpeg")
			release := filepath.Join(dir, "release")
			script := "#!/bin/sh\nprintf 'first'\nwhile [ ! -f \"$TRANSCODE_RELEASE_FILE\" ]; do sleep 0.02; done\nprintf 'second'\n"
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TRANSCODE_RELEASE_FILE", release)
			prev := ffmpegBin
			ffmpegBin = bin
			defer func() { ffmpegBin = prev }()

			src := filepath.Join(dir, "fake.flac")
			if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
				t.Fatal(err)
			}
			svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := svc.ServeAt(w, r, "so-1", src, 1, "mp3", 192, 0); err != nil {
					t.Errorf("ServeAt: %v", err)
				}
			}))
			defer srv.Close()
			defer func() { _ = os.WriteFile(release, []byte("go"), 0o644) }()

			type result struct {
				resp *http.Response
				err  error
			}
			got := make(chan result, 1)
			go func() {
				req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
				if tc.rangeHeader != "" {
					req.Header.Set("Range", tc.rangeHeader)
				}
				for k, v := range tc.headers {
					req.Header.Set(k, v)
				}
				resp, err := srv.Client().Do(req)
				got <- result{resp, err}
			}()
			select {
			case res := <-got:
				if res.err != nil {
					t.Fatal(res.err)
				}
				_ = res.resp.Body.Close()
				t.Fatalf("request returned before cache completed: status=%d headers=%v", res.resp.StatusCode, res.resp.Header)
			case <-time.After(150 * time.Millisecond):
			}
			if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
				t.Fatal(err)
			}
			var resp *http.Response
			select {
			case res := <-got:
				if res.err != nil {
					t.Fatal(res.err)
				}
				resp = res.resp
			case <-time.After(2 * time.Second):
				t.Fatal("request did not complete after cache finished")
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.wantStatus || string(body) != tc.wantBody {
				t.Fatalf("response = %d %q, want %d %q", resp.StatusCode, body, tc.wantStatus, tc.wantBody)
			}
			if resp.Header.Get("Content-Range") != tc.wantRange ||
				resp.Header.Get("Content-Length") != tc.wantLength ||
				resp.Header.Get("Accept-Ranges") != "bytes" ||
				resp.Header.Get("ETag") == "" || resp.Header.Get("Last-Modified") == "" ||
				resp.Header.Get("X-Mingyu-Size") != "11" {
				t.Fatalf("exact headers = %v", resp.Header)
			}
		})
	}
}

func TestProgressiveResponseByOutputFormat(t *testing.T) {
	cases := []struct {
		format      string
		contentType string
	}{
		{"mp3", "audio/mpeg"},
		{"flac", "audio/flac"},
		{"aac", "audio/aac"},
		{"opus", "audio/ogg"},
		{"wav", "audio/wav"},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "ffmpeg")
			release := filepath.Join(dir, "release")
			runs := filepath.Join(dir, "runs")
			script := "#!/bin/sh\necho run >> \"$TRANSCODE_COUNT_FILE\"\nprintf 'OUT'\nwhile [ ! -f \"$TRANSCODE_RELEASE_FILE\" ]; do sleep 0.02; done\n"
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TRANSCODE_COUNT_FILE", runs)
			t.Setenv("TRANSCODE_RELEASE_FILE", release)
			prev := ffmpegBin
			ffmpegBin = bin
			defer func() { ffmpegBin = prev }()

			src := filepath.Join(dir, "fake.flac")
			if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
				t.Fatal(err)
			}
			svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := svc.ServeAt(w, r, "so-1", src, 1, tc.format, 192, 0); err != nil {
					t.Errorf("ServeAt(%s): %v", tc.format, err)
				}
			}))
			defer srv.Close()
			defer func() { _ = os.WriteFile(release, []byte("go"), 0o644) }()

			type result struct {
				resp *http.Response
				err  error
			}
			got := make(chan result, 1)
			go func() {
				target := srv.URL
				if tc.format == "mp3" {
					target += "?progressive=1"
				}
				req, _ := http.NewRequest(http.MethodGet, target, nil)
				if tc.format != "mp3" {
					req.Header.Set("Range", "bytes=0-1")
				}
				resp, err := srv.Client().Do(req)
				got <- result{resp, err}
			}()

			releaseNow := func() {
				if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var first *http.Response
			if tc.format == "mp3" {
				select {
				case res := <-got:
					if res.err != nil {
						t.Fatal(res.err)
					}
					first = res.resp
				case <-time.After(2 * time.Second):
					t.Fatal("mp3 probe did not receive a progressive response")
				}
				if first.StatusCode != http.StatusOK {
					t.Fatalf("mp3 status = %d, want 200", first.StatusCode)
				}
				h := first.Header
				if h.Get("Content-Length") != "" || h.Get("Content-Range") != "" ||
					h.Get("ETag") != "" || h.Get("X-Mingyu-Size") != "" {
					t.Fatalf("mp3 progressive returned misleading headers: %v", h)
				}
				if h.Get("Content-Type") != tc.contentType || h.Get("X-Mingyu-Transcoded") != "true" {
					t.Fatalf("mp3 progressive headers = %v", h)
				}
				head := make([]byte, 3)
				if _, err := io.ReadFull(first.Body, head); err != nil || string(head) != "OUT" {
					t.Fatalf("mp3 first bytes = %q, %v", head, err)
				}
				releaseNow()
				rest, err := io.ReadAll(first.Body)
				_ = first.Body.Close()
				if err != nil || len(rest) != 0 {
					t.Fatalf("mp3 rest = %q, %v", rest, err)
				}
			} else {
				select {
				case res := <-got:
					if res.err != nil {
						t.Fatal(res.err)
					}
					first = res.resp
					defer first.Body.Close()
					t.Fatalf("uncached %s Range bytes=0-1 returned before cache completed: status=%d headers=%v", tc.format, first.StatusCode, first.Header)
				case <-time.After(300 * time.Millisecond):
				}
				releaseNow()
				select {
				case res := <-got:
					if res.err != nil {
						t.Fatal(res.err)
					}
					first = res.resp
				case <-time.After(2 * time.Second):
					t.Fatalf("%s Range response did not arrive after cache completed", tc.format)
				}
				defer first.Body.Close()
				body, err := io.ReadAll(first.Body)
				if err != nil || string(body) != "OU" {
					t.Fatalf("%s body = %q, %v", tc.format, body, err)
				}
				h := first.Header
				if first.StatusCode != http.StatusPartialContent ||
					h.Get("Content-Range") != "bytes 0-1/3" ||
					h.Get("Content-Length") != "2" ||
					h.Get("Accept-Ranges") != "bytes" ||
					h.Get("ETag") == "" || h.Get("Last-Modified") == "" ||
					h.Get("X-Mingyu-Size") != "3" ||
					h.Get("Content-Type") != tc.contentType ||
					h.Get("X-Mingyu-Transcoded") != "true" {
					t.Fatalf("%s exact range response = %d body=%q headers=%v", tc.format, first.StatusCode, body, h)
				}
			}

			// Once cached, every output format serves exact 206 without ffmpeg.
			req := httptest.NewRequest(http.MethodGet, "/stream", nil)
			req.Header.Set("Range", "bytes=0-1")
			rec := httptest.NewRecorder()
			if err := svc.ServeAt(rec, req, "so-1", src, 1, tc.format, 192, 0); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusPartialContent || rec.Body.String() != "OU" ||
				rec.Header().Get("Content-Range") != "bytes 0-1/3" ||
				rec.Header().Get("Content-Length") != "2" ||
				rec.Header().Get("ETag") == "" || rec.Header().Get("Last-Modified") == "" {
				t.Fatalf("%s cached 206 = %d %q %v", tc.format, rec.Code, rec.Body.String(), rec.Header())
			}
			if data, err := os.ReadFile(runs); err != nil || strings.Count(string(data), "run") != 1 {
				t.Fatalf("%s ffmpeg runs = %q, %v; want 1", tc.format, data, err)
			}
		})
	}
}

func TestServeProgressiveFailureAbortsAndRetries(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	runs := filepath.Join(dir, "runs")
	script := "#!/bin/sh\nn=$(cat \"$TRANSCODE_RUNS\" 2>/dev/null || true)\nif [ -z \"$n\" ]; then\n  echo 1 > \"$TRANSCODE_RUNS\"\n  printf 'partial'\n  sleep 0.3\n  exit 1\nfi\necho 2 > \"$TRANSCODE_RUNS\"\nprintf 'good'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRANSCODE_RUNS", runs)
	prev := ffmpegBin
	ffmpegBin = bin
	defer func() { ffmpegBin = prev }()

	src := filepath.Join(dir, "fake.flac")
	if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	svc := New(cacheDir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := svc.ServeAt(w, r, "so-1", src, 1, "mp3", 192, 0); err != nil {
			t.Errorf("ServeAt: %v", err)
		}
	}))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr == nil {
		t.Fatalf("failed progressive stream ended normally with body %q, want aborted connection", body)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed transcode left cache files: %v", entries)
	}

	resp, err = srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != "good" {
		t.Fatalf("retry = status %d body %q err=%v", resp.StatusCode, body, readErr)
	}
}

func TestDisableCacheRunsEveryRequest(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\necho run >> \"$TRANSCODE_COUNT_FILE\"\nprintf 'OUT'\n"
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
	svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.SetDisableCache(true)
	if !svc.CacheDisabled() {
		t.Fatal("CacheDisabled = false, want true")
	}
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		rec := httptest.NewRecorder()
		if err := svc.ServeAt(rec, req, "so-1", src, 1, "mp3", 192, 0); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || rec.Body.String() != "OUT" {
			t.Fatalf("request %d = %d %q", i, rec.Code, rec.Body.String())
		}
	}
	runs, err := os.ReadFile(counter)
	if err != nil || strings.Count(string(runs), "run") != 2 {
		t.Fatalf("ffmpeg runs = %q, %v; want 2", runs, err)
	}
}

func waitForTranscodeCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func logLineCount(path string) int {
	data, _ := os.ReadFile(path)
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}

func TestPrewarmStatesReplacementAndPriority(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	release := filepath.Join(dir, "release")
	argsLog := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$TRANSCODE_ARGS\"\nwhile [ ! -f \"$TRANSCODE_RELEASE\" ]; do sleep 0.02; done\nprintf 'OUT'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRANSCODE_ARGS", argsLog)
	t.Setenv("TRANSCODE_RELEASE", release)
	defer func() { _ = os.WriteFile(release, []byte("go"), 0o644) }()
	prev := ffmpegBin
	ffmpegBin = bin
	defer func() { ffmpegBin = prev }()

	src := func(name string) string {
		p := filepath.Join(dir, name+".flac")
		if err := os.WriteFile(p, []byte("source-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b, c, d, e := src("a"), src("b"), src("c"), src("d"), src("e")
	svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)), 1)
	in := func(key, path string) Input { return Input{Key: key, Path: path} }

	if state, err := svc.Prewarm(in("a", a), "mp3", 192, 0, "user1"); err != nil || state != "started" {
		t.Fatalf("prewarm a = %q, %v; want started", state, err)
	}
	if state, err := svc.Prewarm(in("a", a), "mp3", 192, 0, "user2"); err != nil || state != "running" {
		t.Fatalf("prewarm running a = %q, %v; want running", state, err)
	}
	if state, err := svc.Prewarm(in("b", b), "mp3", 192, 0, "user1"); err != nil || state != "queued" {
		t.Fatalf("prewarm b = %q, %v; want queued", state, err)
	}
	// A second prewarm from the same user replaces the pending b task.
	if state, err := svc.Prewarm(in("c", c), "mp3", 192, 0, "user1"); err != nil || state != "queued" {
		t.Fatalf("prewarm c = %q, %v; want queued", state, err)
	}

	type result struct {
		rec *httptest.ResponseRecorder
		err error
	}
	dDone := make(chan result, 1)
	go func() {
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		rec := httptest.NewRecorder()
		err := svc.ServeAt(rec, req, "d", d, 0, "mp3", 192, 0)
		dDone <- result{rec, err}
	}()
	waitForTranscodeCondition(t, time.Second, func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.queueHigh) == 1
	})
	if state, err := svc.Prewarm(in("e", e), "mp3", 192, 0, "user2"); err != nil || state != "queued" {
		t.Fatalf("prewarm e = %q, %v; want queued", state, err)
	}
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := <-dDone; res.err != nil || res.rec.Body.String() != "OUT" {
		t.Fatalf("foreground d = %q, %v", res.rec.Body.String(), res.err)
	}
	waitForTranscodeCondition(t, 2*time.Second, func() bool { return logLineCount(argsLog) >= 4 })
	lines := strings.Split(strings.TrimSpace(string(mustReadFile(t, argsLog))), "\n")
	wantOrder := []string{"a.flac", "d.flac", "c.flac", "e.flac"}
	for i, want := range wantOrder {
		if !strings.Contains(lines[i], want) {
			t.Fatalf("run %d = %q, want %s; all=%v", i, lines[i], want, lines)
		}
	}
	for _, line := range lines {
		if strings.Contains(line, "b.flac") {
			t.Fatalf("replaced prewarm b still ran: %v", lines)
		}
	}
	if state, err := svc.Prewarm(in("a", a), "mp3", 192, 0, "user1"); err != nil || state != "cached" {
		t.Fatalf("prewarm completed a = %q, %v; want cached", state, err)
	}
	// A canceled prewarm job must not poison later foreground requests.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	if err := svc.ServeAt(rec, req, "b", b, 0, "mp3", 192, 0); err != nil || rec.Body.String() != "OUT" {
		t.Fatalf("foreground canceled b = %q, %v", rec.Body.String(), err)
	}
}

func TestPrewarmPromotedByForegroundStream(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	release := filepath.Join(dir, "release")
	argsLog := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$TRANSCODE_ARGS\"\nwhile [ ! -f \"$TRANSCODE_RELEASE\" ]; do sleep 0.02; done\nprintf 'OUT'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRANSCODE_ARGS", argsLog)
	t.Setenv("TRANSCODE_RELEASE", release)
	defer func() { _ = os.WriteFile(release, []byte("go"), 0o644) }()
	prev := ffmpegBin
	ffmpegBin = bin
	defer func() { ffmpegBin = prev }()

	src := func(name string) string {
		p := filepath.Join(dir, name+".flac")
		if err := os.WriteFile(p, []byte("source-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	f, b, c := src("f"), src("b"), src("c")
	svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)), 1)

	type result struct {
		rec *httptest.ResponseRecorder
		err error
	}
	runStream := func(key, path string) chan result {
		ch := make(chan result, 1)
		go func() {
			req := httptest.NewRequest(http.MethodGet, "/stream", nil)
			rec := httptest.NewRecorder()
			err := svc.ServeAt(rec, req, key, path, 0, "mp3", 192, 0)
			ch <- result{rec, err}
		}()
		return ch
	}
	fDone := runStream("f", f)
	waitForTranscodeCondition(t, time.Second, func() bool { return logLineCount(argsLog) >= 1 })
	if state, err := svc.Prewarm(Input{Key: "b", Path: b}, "mp3", 192, 0, "user1"); err != nil || state != "queued" {
		t.Fatalf("prewarm b = %q, %v; want queued", state, err)
	}
	if state, err := svc.Prewarm(Input{Key: "c", Path: c}, "mp3", 192, 0, "user2"); err != nil || state != "queued" {
		t.Fatalf("prewarm c = %q, %v; want queued", state, err)
	}
	bDone := runStream("b", b)
	waitForTranscodeCondition(t, time.Second, func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.queueHigh) == 1 && len(svc.queueLow) == 1
	})
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := <-fDone; res.err != nil || res.rec.Body.String() != "OUT" {
		t.Fatalf("foreground f = %q, %v", res.rec.Body.String(), res.err)
	}
	if res := <-bDone; res.err != nil || res.rec.Body.String() != "OUT" {
		t.Fatalf("promoted b = %q, %v", res.rec.Body.String(), res.err)
	}
	waitForTranscodeCondition(t, 2*time.Second, func() bool { return logLineCount(argsLog) >= 3 })
	lines := strings.Split(strings.TrimSpace(string(mustReadFile(t, argsLog))), "\n")
	for i, want := range []string{"f.flac", "b.flac", "c.flac"} {
		if !strings.Contains(lines[i], want) {
			t.Fatalf("run %d = %q, want %s; all=%v", i, lines[i], want, lines)
		}
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDisableCacheSharesInflightJobThenReruns(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\necho run >> \"$TRANSCODE_COUNT_FILE\"\nprintf 'first'\nsleep 0.2\nprintf 'second'\n"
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
	svc := New(filepath.Join(dir, "cache"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.SetDisableCache(true)
	run := func(rangeHeader string) (string, error) {
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		rec := httptest.NewRecorder()
		err := svc.ServeAt(rec, req, "so-1", src, 1, "mp3", 192, 0)
		return rec.Body.String(), err
	}
	type outcome struct {
		body string
		err  error
	}
	ch := make(chan outcome, 2)
	go func() { b, e := run(""); ch <- outcome{b, e} }()
	time.Sleep(30 * time.Millisecond)
	go func() { b, e := run(""); ch <- outcome{b, e} }()
	for i := 0; i < 2; i++ {
		out := <-ch
		if out.err != nil || out.body != "firstsecond" {
			t.Fatalf("concurrent outcome %d = %q, %v", i, out.body, out.err)
		}
	}
	if data, _ := os.ReadFile(counter); strings.Count(string(data), "run") != 1 {
		t.Fatalf("concurrent ffmpeg runs = %q, want 1 shared job", data)
	}
	// A later request is a new "request" in DisableCache testing mode.
	if body, err := run(""); err != nil || body != "firstsecond" {
		t.Fatalf("later outcome = %q, %v", body, err)
	}
	if data, _ := os.ReadFile(counter); strings.Count(string(data), "run") != 2 {
		t.Fatalf("sequential ffmpeg runs = %q, want 2", data)
	}
}

func TestNewTranscodeConcurrency(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cases := []struct {
		name string
		args []int
		want int
	}{
		{name: "default", want: 5},
		{name: "configured", args: []int{4}, want: 4},
		{name: "zero falls back", args: []int{0}, want: 5},
		{name: "clamped", args: []int{999}, want: 32},
	}
	for _, tc := range cases {
		svc := New(t.TempDir(), log, tc.args...)
		if got := cap(svc.sem); got != tc.want {
			t.Fatalf("%s: cap(sem) = %d, want %d", tc.name, got, tc.want)
		}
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

	// First full GET streams progressively while a concurrent bytes=0-1 probe
	// attaches to the same job, waits for the cache, and returns exact 206.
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
	// The first uncached full GET streams progressively, so total size and
	// strong cache validators are not known when headers are sent.
	if fullRec.Header().Get("Content-Length") != "" || fullRec.Header().Get("X-Mingyu-Size") != "" ||
		fullRec.Header().Get("ETag") != "" {
		t.Fatalf("progressive full headers = %v", fullRec.Header())
	}
	if fullRec.Header().Get("X-Mingyu-Format") != "mp3" || fullRec.Header().Get("X-Mingyu-BitRate") != "192" ||
		fullRec.Header().Get("X-Mingyu-SampleRate") != "44100" ||
		fullRec.Header().Get("X-Mingyu-Transcoded") != "true" {
		t.Fatalf("full metadata = %v", fullRec.Header())
	}
	// bytes=0-1 is AVPlayer's first probe: it must wait for the completed
	// cache and return exact 206/Content-Range instead of an unbounded 200.
	if probeRec.Code != http.StatusPartialContent || probeRec.Body.String() != "fi" ||
		probeRec.Header().Get("Content-Range") != "bytes 0-1/11" ||
		probeRec.Header().Get("Content-Length") != "2" {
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
		head.Header().Get("Accept-Ranges") != "bytes" || head.Header().Get("ETag") == "" ||
		head.Header().Get("X-Mingyu-Size") != "11" {
		t.Fatalf("HEAD = %d %v", head.Code, head.Header())
	}
	fullCached := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil)
	if err := svc.ServeAt(fullCached, req, "so-1", src, 1, "mp3", 192, 0); err != nil {
		t.Fatal(err)
	}
	if fullCached.Code != http.StatusOK || fullCached.Body.String() != "firstsecond" ||
		fullCached.Header().Get("Content-Length") != "11" || fullCached.Header().Get("ETag") == "" {
		t.Fatalf("cached full = %d %q %v", fullCached.Code, fullCached.Body.String(), fullCached.Header())
	}
	cachedProbe := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil)
	req.Header.Set("Range", "bytes=0-1")
	if err := svc.ServeAt(cachedProbe, req, "so-1", src, 1, "mp3", 192, 0); err != nil {
		t.Fatal(err)
	}
	if cachedProbe.Code != http.StatusPartialContent || cachedProbe.Body.String() != "fi" ||
		cachedProbe.Header().Get("Content-Range") != "bytes 0-1/11" ||
		cachedProbe.Header().Get("Content-Length") != "2" {
		t.Fatalf("cached probe = %d %q %v", cachedProbe.Code, cachedProbe.Body.String(), cachedProbe.Header())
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

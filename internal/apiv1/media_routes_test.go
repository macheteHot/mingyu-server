package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func mediaTestUpdateTrack(t *testing.T, env *testEnv, id string, mutate func(*store.Track)) {
	t.Helper()
	track, err := env.store.Track(t.Context(), id)
	if err != nil {
		t.Fatalf("load track %s: %v", id, err)
	}
	mutate(track)
	if _, err := env.store.UpsertTrack(t.Context(), *track); err != nil {
		t.Fatalf("update track %s: %v", id, err)
	}
}

func mediaTestInstallFakeFFmpeg(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\nprintf 'transcoded-bytes'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func mediaTestDecodeJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q body=%s", ct, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode JSON %q: %v", rec.Body.String(), err)
	}
}

func mediaTestSignedURI(t *testing.T, env *testEnv, kind, path string, params url.Values) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	raw, _ := env.srv.SignedMediaURL(req, kind, env.user.ID, path, params, 0)
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse signed URL %q: %v", raw, err)
	}
	return parsed.RequestURI()
}

func mediaTestExpiredSignedURI(env *testEnv, kind, path string, params url.Values) string {
	past := time.Now().Add(-time.Minute).Unix()
	q := url.Values{}
	for key, vals := range params {
		q[key] = append([]string(nil), vals...)
	}
	q.Set("uid", env.user.ID)
	q.Set("exp", strconv.FormatInt(past, 10))
	q.Set("sig", env.srv.mediaSig(kind, env.user.ID, past, q))
	return path + "?" + q.Encode()
}

func mediaTestRawRequest(t *testing.T, env *testEnv, method, target string, headers http.Header, attachToken bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for key, vals := range headers {
		for _, v := range vals {
			req.Header.Add(key, v)
		}
	}
	if attachToken {
		req.Header.Set("Authorization", "Bearer "+env.token)
	}
	rec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestMediaPlaybackDecision(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/playback", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("playback = %d %s", rec.Code, rec.Body.String())
	}
	var decision PlaybackDecision
	mediaTestDecodeJSON(t, rec, &decision)
	if decision.SongID != "so-1" || decision.Quality != "320" || decision.Mode != "direct" {
		t.Fatalf("decision = %+v", decision)
	}
	if decision.Format == nil || *decision.Format != "m4a" ||
		decision.BitRate == nil || *decision.BitRate != 256 ||
		decision.SampleRate == nil || *decision.SampleRate != 44100 ||
		decision.ContentType == nil || *decision.ContentType != "audio/mp4" ||
		decision.Size == nil || *decision.Size != 10 {
		t.Fatalf("direct decision fields = %+v", decision)
	}
	expiresAt, err := time.Parse(time.RFC3339, decision.ExpiresAt)
	if err != nil {
		t.Fatalf("expiresAt %q: %v", decision.ExpiresAt, err)
	}
	if d := time.Until(expiresAt); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatalf("expiresAt delta = %v", d)
	}

	streamParsed, err := url.Parse(decision.StreamURL)
	if err != nil {
		t.Fatal(err)
	}
	downloadParsed, err := url.Parse(decision.DownloadURL)
	if err != nil {
		t.Fatal(err)
	}
	if streamParsed.Path != "/api/v1/songs/so-1/stream" || downloadParsed.Path != "/api/v1/songs/so-1/download" {
		t.Fatalf("signed paths = %s %s", streamParsed.Path, downloadParsed.Path)
	}
	for _, parsed := range []*url.URL{streamParsed, downloadParsed} {
		q := parsed.Query()
		if q.Get("quality") != "320" || q.Get("uid") != env.user.ID ||
			q.Get("exp") == "" || q.Get("sig") == "" {
			t.Fatalf("signed query = %v", q)
		}
		for _, forbidden := range []string{"token", "apiKey", "authorization"} {
			if q.Get(forbidden) != "" {
				t.Fatalf("signed URL leaked %s: %s", forbidden, parsed.String())
			}
		}
	}
	if se, de := streamParsed.Query().Get("exp"), downloadParsed.Query().Get("exp"); se != de {
		t.Fatalf("stream/download exp differ: %s vs %s", se, de)
	}
	if strconv.FormatInt(expiresAt.Unix(), 10) != streamParsed.Query().Get("exp") {
		t.Fatalf("expiresAt = %s, exp = %s", decision.ExpiresAt, streamParsed.Query().Get("exp"))
	}

	// The signed stream URL works without Authorization and serves Range.
	rec = mediaTestRawRequest(t, env, http.MethodGet, streamParsed.RequestURI(),
		http.Header{"Range": {"bytes=0-1"}}, false)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "au" {
		t.Fatalf("signed playback stream = %d %q", rec.Code, rec.Body.String())
	}

	// quality=original requests raw for playable sources.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/playback?quality=original", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("original playback = %d %s", rec.Code, rec.Body.String())
	}
	decision = PlaybackDecision{}
	mediaTestDecodeJSON(t, rec, &decision)
	if decision.Quality != "original" || decision.Mode != "direct" || decision.Format == nil || *decision.Format != "m4a" {
		t.Fatalf("original decision = %+v", decision)
	}

	// A lossy source above the requested cap transcodes to MP3.
	mediaTestUpdateTrack(t, env, "so-2", func(track *store.Track) { track.BitRate = 320 })
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2/playback?quality=256", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("transcode playback = %d %s", rec.Code, rec.Body.String())
	}
	decision = PlaybackDecision{}
	mediaTestDecodeJSON(t, rec, &decision)
	if decision.SongID != "so-2" || decision.Quality != "256" || decision.Mode != "transcode" {
		t.Fatalf("transcode decision = %+v", decision)
	}
	if decision.Format == nil || *decision.Format != "mp3" ||
		decision.BitRate == nil || *decision.BitRate != 256 ||
		decision.SampleRate == nil || *decision.SampleRate != 44100 ||
		decision.ContentType == nil || *decision.ContentType != "audio/mpeg" ||
		decision.Size != nil {
		t.Fatalf("transcode decision fields = %+v", decision)
	}

	// Unsupported containers fall back to MP3 320k for original, and DSD FLAC
	// reports the 88.2 kHz output with no lossy bitrate.
	mediaTestUpdateTrack(t, env, "so-3", func(track *store.Track) {
		track.Suffix = "dsf"
		track.Codec = "dsd64"
		track.ContentType = ""
		track.BitRate = 2822
	})
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-3/playback?quality=original", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("original dsf playback = %d %s", rec.Code, rec.Body.String())
	}
	decision = PlaybackDecision{}
	mediaTestDecodeJSON(t, rec, &decision)
	if decision.Mode != "transcode" || decision.Format == nil || *decision.Format != "mp3" ||
		decision.BitRate == nil || *decision.BitRate != 320 ||
		decision.ContentType == nil || *decision.ContentType != "audio/mpeg" || decision.Size != nil {
		t.Fatalf("original dsf decision = %+v", decision)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-3/playback?quality=1411", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("flac dsf playback = %d %s", rec.Code, rec.Body.String())
	}
	decision = PlaybackDecision{}
	mediaTestDecodeJSON(t, rec, &decision)
	if decision.Mode != "transcode" || decision.Format == nil || *decision.Format != "flac" ||
		decision.BitRate != nil ||
		decision.SampleRate == nil || *decision.SampleRate != 88200 ||
		decision.ContentType == nil || *decision.ContentType != "audio/flac" {
		t.Fatalf("flac dsf decision = %+v", decision)
	}

	// Invalid quality, unknown id and missing auth.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/playback?quality=999", nil, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("invalid quality = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-missing/playback", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown song playback = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-1/playback", nil, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauthenticated playback = %d %s", rec.Code, rec.Body.String())
	}
}

func TestMediaPlaybackOnlineVirtual(t *testing.T) {
	env := newTestEnv(t)
	// Resolve virtual refs through a minimal HTTP plugin; only the playback
	// decision is exercised, not the upstream proxy.
	startFakeSourcePlugin(t, env.store)
	env.srv.online = online.New(
		config.External{Enabled: true},
		env.dataDir, env.libraryRoot, env.store, nil, nil, nil, env.srv.log)

	rec := env.request(t, http.MethodGet, "/api/v1/songs/ex:dQw4w9WgXcQ/playback", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("online playback = %d %s", rec.Code, rec.Body.String())
	}
	var decision PlaybackDecision
	mediaTestDecodeJSON(t, rec, &decision)
	if decision.SongID != "ex:dQw4w9WgXcQ" || decision.Quality != "320" || decision.Mode != "online" {
		t.Fatalf("online decision = %+v", decision)
	}
	if decision.Format != nil || decision.BitRate != nil || decision.SampleRate != nil ||
		decision.ContentType != nil || decision.Size != nil {
		t.Fatalf("online decision metadata should be null: %+v", decision)
	}
	streamParsed, err := url.Parse(decision.StreamURL)
	if err != nil {
		t.Fatal(err)
	}
	downloadParsed, err := url.Parse(decision.DownloadURL)
	if err != nil {
		t.Fatal(err)
	}
	if streamParsed.Path != "/api/v1/songs/ex:dQw4w9WgXcQ/stream" ||
		downloadParsed.Path != "/api/v1/songs/ex:dQw4w9WgXcQ/download" {
		t.Fatalf("online signed paths = %s %s", streamParsed.Path, downloadParsed.Path)
	}
	if streamParsed.Query().Get("uid") != env.user.ID ||
		streamParsed.Query().Get("sig") == "" ||
		streamParsed.Query().Get("quality") != "320" {
		t.Fatalf("online signed query = %v", streamParsed.Query())
	}

	// media-url also accepts virtual online ids for stream/download.
	rec = env.request(t, http.MethodPost, "/api/v1/media-url",
		MediaURLRequest{Kind: "stream", ID: "ex:dQw4w9WgXcQ"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("online media-url = %d %s", rec.Code, rec.Body.String())
	}
	var minted MediaURLResponse
	mediaTestDecodeJSON(t, rec, &minted)
	parsed, err := url.Parse(minted.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/api/v1/songs/ex:dQw4w9WgXcQ/stream" ||
		parsed.Query().Get("quality") != "320" {
		t.Fatalf("online media-url = %s", minted.URL)
	}

	// An unknown non-ref id is still 404.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/not-a-real-ref/playback", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown playback with online enabled = %d %s", rec.Code, rec.Body.String())
	}
}

func TestMediaStreamRangeSignedAndTranscode(t *testing.T) {
	env := newTestEnv(t)

	// Authenticated Range request.
	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/stream", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "au" {
		t.Fatalf("stream range = %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Accept-Ranges") != "bytes" ||
		h.Get("Content-Range") != "bytes 0-1/10" ||
		h.Get("Content-Length") != "2" ||
		h.Get("Content-Type") != "audio/mp4" ||
		h.Get("X-Mingyu-Format") != "m4a" ||
		h.Get("X-Mingyu-BitRate") != "256" ||
		h.Get("X-Mingyu-SampleRate") != "44100" ||
		h.Get("X-Mingyu-Size") != "10" ||
		h.Get("X-Mingyu-Transcoded") != "false" ||
		h.Get("ETag") == "" || h.Get("Last-Modified") == "" {
		t.Fatalf("stream headers = %v", h)
	}

	// Full body, HEAD and suffix/unsatisfiable ranges.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/stream", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "audio-so-1" ||
		rec.Header().Get("Content-Length") != "10" {
		t.Fatalf("stream full = %d %q", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodHead, "/api/v1/songs/so-1/stream", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 ||
		rec.Header().Get("Content-Length") != "10" ||
		rec.Header().Get("X-Mingyu-Format") != "m4a" {
		t.Fatalf("stream HEAD = %d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/stream", nil,
		http.Header{"Range": {"bytes=-2"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "-1" {
		t.Fatalf("stream suffix = %d %q", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/stream", nil,
		http.Header{"Range": {"bytes=99-"}})
	if rec.Code != http.StatusRequestedRangeNotSatisfiable ||
		rec.Header().Get("Content-Range") != "bytes */10" {
		t.Fatalf("stream unsatisfiable = %d %v", rec.Code, rec.Header())
	}

	// Signed URL works without Authorization; tampering, wrong kind and
	// expiry are rejected with 401.
	streamURI := mediaTestSignedURI(t, env, mediaKindStream, "/api/v1/songs/so-1/stream",
		url.Values{"quality": {"320"}})
	rec = mediaTestRawRequest(t, env, http.MethodGet, streamURI, nil, false)
	if rec.Code != http.StatusOK || rec.Body.String() != "audio-so-1" {
		t.Fatalf("signed stream = %d %q", rec.Code, rec.Body.String())
	}
	parsed, err := url.Parse(streamURI)
	if err != nil {
		t.Fatal(err)
	}
	tampered := *parsed
	tq := tampered.Query()
	tq.Set("quality", "256")
	tampered.RawQuery = tq.Encode()
	rec = mediaTestRawRequest(t, env, http.MethodGet, tampered.RequestURI(), nil, false)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("tampered stream = %d %s", rec.Code, rec.Body.String())
	}
	wrongKindURI := mediaTestSignedURI(t, env, mediaKindDownload, "/api/v1/songs/so-1/stream",
		url.Values{"quality": {"320"}})
	rec = mediaTestRawRequest(t, env, http.MethodGet, wrongKindURI, nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-kind stream = %d %s", rec.Code, rec.Body.String())
	}
	expired := mediaTestExpiredSignedURI(env, mediaKindStream, "/api/v1/songs/so-1/stream",
		url.Values{"quality": {"320"}})
	rec = mediaTestRawRequest(t, env, http.MethodGet, expired, nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired stream = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-1/stream", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stream = %d %s", rec.Code, rec.Body.String())
	}

	// Unknown ids and invalid quality.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-missing/stream", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown stream = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/stream?quality=999", nil, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("invalid quality stream = %d %s", rec.Code, rec.Body.String())
	}

	// Transcode path through the shared cache with a fake ffmpeg. AVPlayer's
	// bytes=0-1 probe waits for the completed transcode and gets exact 206
	// Range semantics; the subsequent cached request also gets exact 206.
	mediaTestInstallFakeFFmpeg(t)
	mediaTestUpdateTrack(t, env, "so-2", func(track *store.Track) { track.BitRate = 320 })
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2/stream?quality=256", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "tr" {
		t.Fatalf("transcoded stream = %d %q body=%s", rec.Code, rec.Body.String(), rec.Body.String())
	}
	h = rec.Header()
	if h.Get("Content-Range") != "bytes 0-1/16" || h.Get("Content-Length") != "2" ||
		h.Get("ETag") == "" || h.Get("Last-Modified") == "" ||
		h.Get("Content-Type") != "audio/mpeg" ||
		h.Get("X-Mingyu-Format") != "mp3" ||
		h.Get("X-Mingyu-BitRate") != "256" ||
		h.Get("X-Mingyu-SampleRate") != "44100" ||
		h.Get("X-Mingyu-Size") != "16" ||
		h.Get("X-Mingyu-Transcoded") != "true" {
		t.Fatalf("transcoded probe headers = %v", h)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2/stream?quality=256", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "tr" {
		t.Fatalf("cached transcoded range = %d %q body=%s", rec.Code, rec.Body.String(), rec.Body.String())
	}
	h = rec.Header()
	if h.Get("Content-Range") != "bytes 0-1/16" ||
		h.Get("Content-Length") != "2" ||
		h.Get("X-Mingyu-Size") != "16" ||
		h.Get("ETag") == "" || h.Get("Last-Modified") == "" {
		t.Fatalf("cached transcoded headers = %v", h)
	}
	// HEAD uses the cached transcode and its metadata.
	rec = env.request(t, http.MethodHead, "/api/v1/songs/so-2/stream?quality=256", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 ||
		rec.Header().Get("Content-Length") != "16" ||
		rec.Header().Get("X-Mingyu-Transcoded") != "true" ||
		rec.Header().Get("X-Mingyu-Format") != "mp3" {
		t.Fatalf("transcoded HEAD = %d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
}

func TestMediaPrewarm(t *testing.T) {
	env := newTestEnv(t)
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(dir, "release")
	runs := filepath.Join(dir, "runs")
	t.Setenv("PREWARM_RELEASE", release)
	t.Setenv("PREWARM_RUNS", runs)
	script := "#!/bin/sh\necho RUN >> \"$PREWARM_RUNS\"\nwhile [ ! -f \"$PREWARM_RELEASE\" ]; do sleep 0.02; done\nprintf 'transcoded-bytes'\n"
	if err := os.WriteFile(filepath.Join(binDir, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	defer func() { _ = os.WriteFile(release, []byte("go"), 0o644) }()
	mediaTestUpdateTrack(t, env, "so-2", func(track *store.Track) { track.BitRate = 320 })

	decodePrewarm := func(rec *httptest.ResponseRecorder) PrewarmResponse {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("prewarm = %d %s", rec.Code, rec.Body.String())
		}
		var out PrewarmResponse
		mediaTestDecodeJSON(t, rec, &out)
		return out
	}

	rec := env.request(t, http.MethodPost, "/api/v1/songs/so-2/prewarm",
		map[string]string{"quality": "256"}, nil)
	out := decodePrewarm(rec)
	if out.State != "started" || out.Mode != "transcode" || out.Format != "mp3" ||
		out.BitRate != 256 || out.SampleRate != 44100 {
		t.Fatalf("prewarm response = %+v", out)
	}
	rec = env.request(t, http.MethodPost, "/api/v1/songs/so-2/prewarm",
		map[string]string{"quality": "256"}, nil)
	if out = decodePrewarm(rec); out.State != "running" {
		t.Fatalf("second prewarm state = %q, want running", out.State)
	}

	// A direct-playable track needs no prewarm.
	rec = env.request(t, http.MethodPost, "/api/v1/songs/so-1/prewarm",
		map[string]string{"quality": "original"}, nil)
	if out = decodePrewarm(rec); out.State != "skipped" || out.Mode != "direct" {
		t.Fatalf("direct prewarm = %+v", out)
	}
	// Validation and error model.
	rec = env.request(t, http.MethodPost, "/api/v1/songs/so-2/prewarm",
		map[string]string{"quality": "bogus"}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("invalid quality = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, "/api/v1/songs/so-missing/prewarm",
		map[string]string{"quality": "320"}, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing song = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/songs/so-2/prewarm",
		map[string]string{"quality": "320"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated prewarm = %d %s", rec.Code, rec.Body.String())
	}

	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec = env.request(t, http.MethodPost, "/api/v1/songs/so-2/prewarm",
			map[string]string{"quality": "256"}, nil)
		out = decodePrewarm(rec)
		if out.State == "cached" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("prewarm did not become cached, last=%+v", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The stream request reuses the prewarmed cache file with exact Range
	// semantics and never starts a second ffmpeg.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2/stream?quality=256", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "tr" ||
		rec.Header().Get("Content-Range") != "bytes 0-1/16" ||
		rec.Header().Get("Content-Length") != "2" {
		t.Fatalf("cached stream after prewarm = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	data, err := os.ReadFile(runs)
	if err != nil || strings.Count(string(data), "RUN") != 1 {
		t.Fatalf("ffmpeg runs = %q, %v; want 1", data, err)
	}
}

func TestMediaDownload(t *testing.T) {
	env := newTestEnv(t)

	// Default download quality is original, returned as attachment.
	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/download", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "audio-so-1" {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	disposition := h.Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "attachment") || !strings.Contains(disposition, "01 Song One.m4a") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}
	if h.Get("Content-Type") != "audio/mp4" ||
		h.Get("Content-Length") != "10" ||
		h.Get("Accept-Ranges") != "bytes" ||
		h.Get("ETag") == "" ||
		h.Get("X-Mingyu-Format") != "m4a" ||
		h.Get("X-Mingyu-BitRate") != "256" ||
		h.Get("X-Mingyu-SampleRate") != "44100" ||
		h.Get("X-Mingyu-Size") != "10" ||
		h.Get("X-Mingyu-Transcoded") != "false" {
		t.Fatalf("download headers = %v", h)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/download", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "au" ||
		rec.Header().Get("Content-Range") != "bytes 0-1/10" ||
		rec.Header().Get("Content-Length") != "2" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download range = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	rec = env.request(t, http.MethodHead, "/api/v1/songs/so-1/download", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 ||
		rec.Header().Get("Content-Length") != "10" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download HEAD = %d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	// Signed download URL works without Authorization.
	downloadURI := mediaTestSignedURI(t, env, mediaKindDownload, "/api/v1/songs/so-1/download",
		url.Values{"quality": {"original"}})
	rec = mediaTestRawRequest(t, env, http.MethodGet, downloadURI,
		http.Header{"Range": {"bytes=0-1"}}, false)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "au" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("signed download = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	// Errors.
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-missing/download", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("unknown download = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/download?quality=bogus", nil, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("invalid quality download = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-1/download", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated download = %d %s", rec.Code, rec.Body.String())
	}

	// A non-original tier that needs transcoding serves the transcode as an
	// attachment with the actual output extension.
	mediaTestInstallFakeFFmpeg(t)
	mediaTestUpdateTrack(t, env, "so-2", func(track *store.Track) { track.BitRate = 320 })
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-2/download?quality=256", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "tr" {
		t.Fatalf("transcoded download = %d %q", rec.Code, rec.Body.String())
	}
	h = rec.Header()
	disposition = h.Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "attachment") || !strings.Contains(disposition, "02 Song Two.mp3") {
		t.Fatalf("transcoded Content-Disposition = %q", disposition)
	}
	if h.Get("Content-Type") != "audio/mpeg" ||
		h.Get("X-Mingyu-Transcoded") != "true" ||
		h.Get("X-Mingyu-Format") != "mp3" ||
		h.Get("X-Mingyu-BitRate") != "256" ||
		h.Get("X-Mingyu-Size") != "16" {
		t.Fatalf("transcoded download headers = %v", h)
	}
}

func TestMediaURLMint(t *testing.T) {
	env := newTestEnv(t)

	mint := func(body any) MediaURLResponse {
		t.Helper()
		rec := env.request(t, http.MethodPost, "/api/v1/media-url", body, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("media-url %v = %d %s", body, rec.Code, rec.Body.String())
		}
		var resp MediaURLResponse
		mediaTestDecodeJSON(t, rec, &resp)
		return resp
	}

	// stream
	resp := mint(MediaURLRequest{Kind: "stream", ID: "so-1", Quality: "320", TTL: 120})
	parsed, err := url.Parse(resp.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/api/v1/songs/so-1/stream" {
		t.Fatalf("stream URL path = %q", parsed.Path)
	}
	q := parsed.Query()
	if q.Get("quality") != "320" || q.Get("uid") != env.user.ID ||
		q.Get("exp") == "" || q.Get("sig") == "" {
		t.Fatalf("stream URL query = %v", q)
	}
	exp, err := time.Parse(time.RFC3339, resp.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(exp); d < 110*time.Second || d > 130*time.Second {
		t.Fatalf("stream ttl delta = %v", d)
	}
	rec := mediaTestRawRequest(t, env, http.MethodGet, parsed.RequestURI(), nil, false)
	if rec.Code != http.StatusOK || rec.Body.String() != "audio-so-1" {
		t.Fatalf("minted stream fetch = %d %q", rec.Code, rec.Body.String())
	}

	// download defaults to original and is an attachment
	resp = mint(MediaURLRequest{Kind: "download", ID: "so-1"})
	parsed, err = url.Parse(resp.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/api/v1/songs/so-1/download" || parsed.Query().Get("quality") != "original" {
		t.Fatalf("download URL = %s", resp.URL)
	}
	if exp, _ := time.Parse(time.RFC3339, resp.ExpiresAt); time.Until(exp) < 3500*time.Second {
		t.Fatalf("default ttl = %s", resp.ExpiresAt)
	}
	rec = mediaTestRawRequest(t, env, http.MethodGet, parsed.RequestURI(), nil, false)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("minted download fetch = %d headers=%v", rec.Code, rec.Header())
	}

	// cover with size hint and minimum TTL clamp
	resp = mint(MediaURLRequest{Kind: "cover", ID: "al-1", Size: 600, TTL: 1})
	parsed, err = url.Parse(resp.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/api/v1/covers/al-1" || parsed.Query().Get("size") != "600" ||
		parsed.Query().Get("uid") != env.user.ID {
		t.Fatalf("cover URL = %s", resp.URL)
	}
	if exp, _ := time.Parse(time.RFC3339, resp.ExpiresAt); time.Until(exp) < 55*time.Second || time.Until(exp) > 65*time.Second {
		t.Fatalf("min ttl clamp = %s", resp.ExpiresAt)
	}
	rec = mediaTestRawRequest(t, env, http.MethodGet, parsed.RequestURI(), nil, false)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("minted cover fetch = %d headers=%v", rec.Code, rec.Header())
	}
	tampered := *parsed
	tq := tampered.Query()
	tq.Set("size", "300")
	tampered.RawQuery = tq.Encode()
	rec = mediaTestRawRequest(t, env, http.MethodGet, tampered.RequestURI(), nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered cover URL = %d %s", rec.Code, rec.Body.String())
	}

	// max TTL clamp
	resp = mint(MediaURLRequest{Kind: "stream", ID: "so-1", TTL: 999999})
	if exp, _ := time.Parse(time.RFC3339, resp.ExpiresAt); time.Until(exp) < 23*time.Hour || time.Until(exp) > 25*time.Hour {
		t.Fatalf("max ttl clamp = %s", resp.ExpiresAt)
	}

	// avatar (no id, serves the user's avatar file)
	avatar := []byte("\xff\xd8\xff\xe0avatar-bytes\xff\xd9")
	avatarPath := libraryfs.AvatarPath(env.srv.avatarsDir, env.user.ID)
	if err := os.MkdirAll(filepath.Dir(avatarPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(avatarPath, avatar, 0o644); err != nil {
		t.Fatal(err)
	}
	resp = mint(MediaURLRequest{Kind: "avatar", TTL: 60})
	parsed, err = url.Parse(resp.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/api/v1/me/avatar" || parsed.Query().Get("sig") == "" {
		t.Fatalf("avatar URL = %s", resp.URL)
	}
	rec = mediaTestRawRequest(t, env, http.MethodGet, parsed.RequestURI(), nil, false)
	if rec.Code != http.StatusOK || rec.Body.String() != string(avatar) {
		t.Fatalf("minted avatar fetch = %d %q", rec.Code, rec.Body.String())
	}

	// Validation errors.
	cases := []struct {
		name   string
		body   any
		status int
		code   string
	}{
		{"malformed", []byte("{"), http.StatusBadRequest, CodeBadRequest},
		{"missing kind", MediaURLRequest{ID: "so-1"}, http.StatusBadRequest, CodeBadRequest},
		{"bad kind", MediaURLRequest{Kind: "bogus", ID: "so-1"}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"missing id", MediaURLRequest{Kind: "stream"}, http.StatusBadRequest, CodeBadRequest},
		{"unknown song", MediaURLRequest{Kind: "download", ID: "so-missing"}, http.StatusNotFound, CodeNotFound},
		{"bad quality", MediaURLRequest{Kind: "stream", ID: "so-1", Quality: "999"}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"cover missing id", MediaURLRequest{Kind: "cover"}, http.StatusBadRequest, CodeBadRequest},
		{"cover bad id", MediaURLRequest{Kind: "cover", ID: "bad.id"}, http.StatusUnprocessableEntity, CodeValidationFailed},
		{"cover negative size", MediaURLRequest{Kind: "cover", ID: "al-1", Size: -10}, http.StatusUnprocessableEntity, CodeValidationFailed},
	}
	for _, tc := range cases {
		rec := env.request(t, http.MethodPost, "/api/v1/media-url", tc.body, nil)
		if rec.Code != tc.status {
			t.Fatalf("%s: status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if got := env.decodeError(t, rec).Code; got != tc.code {
			t.Fatalf("%s: code = %q want %q", tc.name, got, tc.code)
		}
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/media-url",
		MediaURLRequest{Kind: "avatar"}, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauthenticated media-url = %d %s", rec.Code, rec.Body.String())
	}
}

func TestMediaCover(t *testing.T) {
	env := newTestEnv(t)
	if _, err := env.store.DB().Exec(`update track set locked = 1`); err != nil {
		t.Fatal(err)
	}
	want := "\xff\xd8\xff\xe0cover-al-1\xff\xd9"

	rec := env.request(t, http.MethodGet, "/api/v1/covers/al-1", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("cover = %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "image/jpeg" ||
		h.Get("Cache-Control") != "public, max-age=86400" ||
		h.Get("Accept-Ranges") != "bytes" ||
		h.Get("Content-Length") != strconv.Itoa(len(want)) ||
		h.Get("ETag") == "" ||
		h.Get("Last-Modified") == "" {
		t.Fatalf("cover headers = %v", h)
	}
	etag := h.Get("ETag")

	rec = env.request(t, http.MethodGet, "/api/v1/covers/al-1", nil,
		http.Header{"If-None-Match": {etag}})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("cover 304 = %d body=%q", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/covers/al-1", nil,
		http.Header{"Range": {"bytes=0-1"}})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "\xff\xd8" ||
		rec.Header().Get("Content-Range") != "bytes 0-1/"+strconv.Itoa(len(want)) ||
		rec.Header().Get("Content-Length") != "2" {
		t.Fatalf("cover range = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	rec = env.request(t, http.MethodHead, "/api/v1/covers/al-1", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 ||
		rec.Header().Get("Content-Length") != strconv.Itoa(len(want)) ||
		rec.Header().Get("ETag") != etag {
		t.Fatalf("cover HEAD = %d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	// Signed cover URL works without auth; tampered/expired rejected.
	coverURI := mediaTestSignedURI(t, env, mediaKindCover, "/api/v1/covers/al-1",
		url.Values{"size": {"600"}})
	rec = mediaTestRawRequest(t, env, http.MethodGet, coverURI, nil, false)
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("signed cover = %d %q", rec.Code, rec.Body.String())
	}
	rec = mediaTestRawRequest(t, env, http.MethodGet,
		mediaTestExpiredSignedURI(env, mediaKindCover, "/api/v1/covers/al-1",
			url.Values{"size": {"600"}}), nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired signed cover = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/covers/al-1", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated cover = %d %s", rec.Code, rec.Body.String())
	}

	// Missing and invalid cover ids.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/al-999", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing cover = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, "/api/v1/covers/bad.id", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("invalid cover id = %d %s", rec.Code, rec.Body.String())
	}

	// Playlist grid falls back to the first entry's album cover and is
	// private/no-cache. (The fixture cover bytes are intentionally tiny and not
	// a decodable JPEG, so covergrid.Ensure falls back to the single source.)
	rec = env.request(t, http.MethodGet, "/api/v1/covers/pl-"+env.playlistID, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != want ||
		rec.Header().Get("Cache-Control") != "private, no-cache" ||
		rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("playlist cover = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	// FM built-in cover.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/fm-cover-v1", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 ||
		rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("fm cover = %d len=%d headers=%v", rec.Code, rec.Body.Len(), rec.Header())
	}
}

func TestMediaRouteMetadata(t *testing.T) {
	routes := mediaRoutes()
	if len(routes) != 6 {
		t.Fatalf("media routes = %d", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		byKey[spec.Method+" "+spec.Pattern] = spec
	}
	wantAuth := map[string]AuthMode{
		"GET /api/v1/songs/{id}/playback": AuthUser,
		"POST /api/v1/songs/{id}/prewarm": AuthUser,
		"POST /api/v1/media-url":          AuthUser,
		"GET /api/v1/songs/{id}/stream":   AuthUserOrSigned,
		"GET /api/v1/songs/{id}/download": AuthUserOrSigned,
		"GET /api/v1/covers/{id}":         AuthUserOrSigned,
	}
	for key, auth := range wantAuth {
		spec, ok := byKey[key]
		if !ok {
			t.Fatalf("missing media route %s", key)
		}
		if spec.Auth != auth || spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("route %s metadata = %+v", key, spec)
		}
		if spec.Tag != TagMedia {
			t.Fatalf("route %s tag = %q", key, spec.Tag)
		}
	}
	if byKey["POST /api/v1/media-url"].RequestType == nil {
		t.Fatal("media-url missing RequestType")
	}
	playback := byKey["GET /api/v1/songs/{id}/playback"]
	if playback.ResponseTypes[0].Status != http.StatusOK || playback.ResponseTypes[0].Type == nil {
		t.Fatalf("playback responses = %+v", playback.ResponseTypes)
	}
	if len(playback.PathParams) != 1 || len(playback.QueryParams) != 1 {
		t.Fatalf("playback params = %+v %+v", playback.PathParams, playback.QueryParams)
	}
	for _, key := range []string{"GET /api/v1/songs/{id}/stream", "GET /api/v1/songs/{id}/download", "GET /api/v1/covers/{id}"} {
		spec := byKey[key]
		has200, has401, has404 := false, false, false
		for _, resp := range spec.ResponseTypes {
			switch resp.Status {
			case http.StatusOK:
				has200 = resp.Type == nil
			case http.StatusUnauthorized:
				has401 = true
			case http.StatusNotFound:
				has404 = true
			}
		}
		if !has200 || !has401 || !has404 {
			t.Fatalf("route %s responses = %+v", key, spec.ResponseTypes)
		}
		if len(spec.PathParams) != 1 {
			t.Fatalf("route %s missing path param: %+v", key, spec.PathParams)
		}
	}
	// AllRoutes includes the media endpoints.
	found := map[string]bool{}
	for _, spec := range AllRoutes() {
		found[spec.Method+" "+spec.Pattern] = true
	}
	for key := range wantAuth {
		if !found[key] {
			t.Fatalf("AllRoutes missing %s", key)
		}
	}
}

package plugincheck

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
)

func testPNG(t *testing.T, size int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func goodPluginServer(t *testing.T, keyDefault any) *httptest.Server {
	t.Helper()
	thumb := testPNG(t, 32)
	avatar := testPNG(t, 128)
	var mu sync.Mutex
	initialized := false
	manifest := plugin.Manifest{
		APIVersion: 1,
		ID:         "good",
		Label:      "Good Plugin",
		Prefix:     "gp",
		Aliases:    []string{"good"},
		Capabilities: []string{
			plugin.CapSourceSearch, plugin.CapSourceResolve, plugin.CapSourceMeta,
			plugin.CapSourceStream, plugin.CapSourceThumbnail, plugin.CapSourceLyrics,
			plugin.CapLyricsSearch, plugin.CapLyricsGenerate, plugin.CapMetadataSearch,
			plugin.CapArtistAvatar,
		},
		URLPatterns: []string{"example.com"},
		ConfigSchema: []plugin.ConfigField{
			{Key: "api_key", Label: "API Key", Type: plugin.ConfigTypePassword, Required: true, Default: keyDefault},
			{Key: "region", Label: "Region", Type: plugin.ConfigTypeSelect, Default: "cn", Options: []plugin.ConfigOption{
				{Value: "cn", Label: "China"}, {Value: "overseas", Label: "Overseas"},
			}},
			{Key: "concurrency", Label: "Concurrency", Type: plugin.ConfigTypeNumber, Default: 2},
		},
	}
	mux := http.NewServeMux()
	requireAuth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid_token","message":"bad token"}}`)
			return false
		}
		return true
	}
	requireInit := func(w http.ResponseWriter) bool {
		mu.Lock()
		ok := initialized
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusPreconditionRequired)
			_, _ = io.WriteString(w, `{"error":{"code":"not_initialized","message":"config required"}}`)
			return false
		}
		return true
	}
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := initialized
		mu.Unlock()
		if !ok {
			writeJSON(w, map[string]any{"ok": false, "reason": "uninitialized"})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "version": "1.2.0"})
	})
	mux.HandleFunc("/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		writeJSON(w, manifest)
	})
	mux.HandleFunc("/v1/init", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) {
			return
		}
		var body struct {
			Config map[string]any `json:"config"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid_request","message":"bad json"}}`)
			return
		}
		if s, _ := body.Config["api_key"].(string); strings.TrimSpace(s) == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid_request","message":"api_key required","fields":{"api_key":"required"}}}`)
			return
		}
		mu.Lock()
		initialized = true
		mu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/v1/source/search", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		writeJSON(w, map[string]any{"tracks": []plugin.Track{{
			ID: "song1", Title: "Song One", Artist: "Artist One", Album: "Album One", Duration: 240,
		}}})
	})
	mux.HandleFunc("/v1/source/resolve", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		writeJSON(w, map[string]string{"id": "song1"})
	})
	mux.HandleFunc("/v1/source/meta", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		id := r.URL.Query().Get("id")
		writeJSON(w, plugin.Track{ID: id, Title: "Song One", Artist: "Artist One", Duration: 240})
	})
	mux.HandleFunc("/v1/source/stream", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		w.Header().Set("Content-Type", "audio/webm")
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", "bytes 0-0/8")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "S")
			return
		}
		_, _ = io.WriteString(w, "STREAMED")
	})
	mux.HandleFunc("/v1/source/thumbnail", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(thumb)
	})
	mux.HandleFunc("/v1/source/lyrics", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		writeJSON(w, plugin.LyricsResult{ID: "1", Content: "[00:00.00]hello", Format: "lrc", Synced: true})
	})
	mux.HandleFunc("/v1/lyrics/search", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		writeJSON(w, map[string]any{"results": []plugin.LyricsResult{
			{ID: "1", Content: "[00:00.00]hello", Format: "lrc", Synced: true},
		}})
	})
	mux.HandleFunc("/v1/lyrics/generate", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		writeJSON(w, plugin.LyricsResult{ID: "g1", Content: "[00:00.00]generated", Format: "lrc", Synced: true})
	})
	mux.HandleFunc("/v1/metadata/search", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		writeJSON(w, map[string]any{"results": []plugin.MetadataResult{
			{ID: "m1", Title: "Song One", Artist: "Artist One", Album: "Album One"},
		}})
	})
	mux.HandleFunc("/v1/artist/avatar", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r) || !requireInit(w) {
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(avatar)
	})
	return httptest.NewServer(mux)
}

func TestRunGoodPlugin(t *testing.T) {
	srv := goodPluginServer(t, nil)
	defer srv.Close()
	audio := filepath.Join(t.TempDir(), "sample.wav")
	if err := os.WriteFile(audio, []byte("RIFF....WAVE"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := Run(context.Background(), Options{
		BaseURL:   srv.URL,
		Token:     "tok",
		Config:    map[string]any{"api_key": "secret"},
		Query:     "song",
		Link:      "https://example.com/watch?v=1",
		AudioPath: audio,
		Limit:     3,
		Timeout:   5 * time.Second,
	})
	if report.Summary.Fail != 0 || report.Summary.Warn != 0 {
		t.Fatalf("unexpected report:\n%s", report.String())
	}
	for _, name := range []string{
		"manifest", "auth", "health", "health_probe", "source.search_uninitialized", "lyrics.generate_uninitialized", "config", "init", "init_idempotent",
		"health_after_init", "source.search", "source.resolve", "source.meta",
		"source.stream", "source.thumbnail", "source.lyrics", "lyrics.search",
		"lyrics.generate", "metadata.search", "artist.avatar",
	} {
		found := false
		for _, c := range report.Checks {
			if c.Name == name && c.Status == "pass" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing passing check %q; report:\n%s", name, report.String())
		}
	}
	if report.PluginID != "good" || report.Label != "Good Plugin" {
		t.Fatalf("plugin metadata = %q %q", report.PluginID, report.Label)
	}
}

func TestProbeBeforeDefaultInit(t *testing.T) {
	srv := goodPluginServer(t, "test-default")
	defer srv.Close()
	for _, expected := range []struct{ name, status string }{
		{"source.search_uninitialized", "pass"},
		{"uninitialized_contract", "skip"},
	} {
		report := Run(context.Background(), Options{BaseURL: srv.URL, Token: "tok", Query: "song"})
		found := false
		for _, c := range report.Checks {
			if c.Name == expected.name && c.Status == expected.status {
				found = true
			}
		}
		if !found || report.Summary.Fail != 0 {
			t.Fatalf("expected %s=%s:\n%s", expected.name, expected.status, report.String())
		}
	}
}

func TestRunUninitializedContract(t *testing.T) {
	srv := goodPluginServer(t, nil)
	defer srv.Close()
	report := Run(context.Background(), Options{
		BaseURL: srv.URL,
		Token:   "tok",
		Query:   "song",
		Timeout: 5 * time.Second,
	})
	if report.Summary.Fail != 0 {
		t.Fatalf("uninitialized plugin should not fail:\n%s", report.String())
	}
	if report.Summary.Warn == 0 {
		t.Fatalf("expected config/health warnings when required config is missing:\n%s", report.String())
	}
	passedProbe := 0
	for _, c := range report.Checks {
		if strings.HasSuffix(c.Name, "_uninitialized") && c.Status == "pass" {
			passedProbe++
		}
	}
	if passedProbe == 0 {
		t.Fatalf("expected uninitialized 428 probes to pass:\n%s", report.String())
	}
}

func TestRunBadPluginReportsFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "bad", Label: "Bad", Prefix: "bd",
				Capabilities: []string{plugin.CapSourceSearch},
				URLPatterns:  []string{"bad.example"},
			})
		case "/v1/health":
			_, _ = io.WriteString(w, `{"ok":false}`)
		case "/v1/source/search":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"tracks":[{"id":"","title":"","duration":0}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	report := Run(context.Background(), Options{BaseURL: srv.URL, Timeout: 5 * time.Second})
	statuses := map[string]string{}
	for _, c := range report.Checks {
		statuses[c.Name] = c.Status
	}
	if statuses["manifest_consistency"] != "fail" {
		t.Errorf("manifest_consistency = %q, want fail; report:\n%s", statuses["manifest_consistency"], report.String())
	}
	if statuses["health"] != "fail" {
		t.Errorf("health = %q, want fail; report:\n%s", statuses["health"], report.String())
	}
	if statuses["source.search"] != "fail" {
		t.Errorf("source.search = %q, want fail; report:\n%s", statuses["source.search"], report.String())
	}
	if report.Summary.Fail < 3 {
		t.Fatalf("failures = %d; report:\n%s", report.Summary.Fail, report.String())
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"http://127.0.0.1:9100/", "http://127.0.0.1:9100", true},
		{"https://example.com/mingyu/", "https://example.com/mingyu", true},
		{"127.0.0.1:9100", "http://127.0.0.1:9100", true},
		{"http://127.0.0.1:9100/v1", "", false},
		{"http://127.0.0.1:9100/v1/", "", false},
		{"http://example.com?x=1", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := NormalizeBaseURL(tc.in)
		if tc.ok && (err != nil || got != tc.want) {
			t.Errorf("NormalizeBaseURL(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Errorf("NormalizeBaseURL(%q) succeeded with %q, want error", tc.in, got)
		}
	}
}

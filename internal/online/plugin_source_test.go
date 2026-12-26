package online

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func fakePluginServer(t *testing.T) *httptest.Server {
	t.Helper()
	return fakePluginServerWithStored(t, nil)
}

func fakePluginServerWithStored(t *testing.T, onStored func(string) bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, `{"error":{"code":"auth_required","message":"bad token"}}`, http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(plugin.Manifest{
			APIVersion: 1,
			ID:         "fake",
			Label:      "Fake",
			Prefix:     "fk",
			Aliases:    []string{"fake"},
			Capabilities: []string{
				plugin.CapSourceSearch, plugin.CapSourceMeta, plugin.CapSourceResolve,
				plugin.CapSourceStream, plugin.CapSourceLyrics, plugin.CapSourceThumbnail,
				plugin.CapSourceStored,
			},
			URLPatterns: []string{"example.test", "*.alt.example.test"},
			SettingsURL: "/ui",
		})
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/v1/source/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "" {
			http.Error(w, `{"error":{"code":"invalid_request","message":"empty q"}}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tracks": []plugin.Track{{
			ID: "song1", Title: "夜曲", Artist: "周杰伦", Album: "十一月的萧邦",
			Duration: 120, CoverURL: "", PageURL: "https://example.test/song1",
		}}})
	})
	mux.HandleFunc("/v1/source/meta", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(plugin.Track{
			ID: r.URL.Query().Get("id"), Title: "夜曲", Artist: "周杰伦", Duration: 120,
			PageURL: "https://example.test/song1",
		})
	})
	mux.HandleFunc("/v1/source/resolve", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(plugin.ResolveResult{
			URL:       "http://" + r.Host + "/audio/" + r.URL.Query().Get("id"),
			Headers:   map[string]string{"Referer": "https://example.test/"},
			ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("/audio/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != "https://example.test/" {
			http.Error(w, "missing referer", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "FAKEAUDIO-"+strings.TrimPrefix(r.URL.Path, "/audio/"))
	})
	mux.HandleFunc("/v1/source/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = io.WriteString(w, "STREAMED")
	})
	mux.HandleFunc("/v1/source/lyrics", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(plugin.LyricsResult{Content: "[00:00.00]hi", Format: "lrc", Synced: true})
	})
	mux.HandleFunc("/v1/source/thumbnail", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "PNGDATA")
	})
	mux.HandleFunc("/v1/source/stored", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == "" {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if onStored != nil && !onStored(body.ID) {
			http.Error(w, "stored handler failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/ui/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<h1>plugin settings</h1>")
	})
	return httptest.NewServer(mux)
}

func newPluginTestService(t *testing.T, srv *httptest.Server) *Service {
	t.Helper()
	return newPluginTestServiceAt(t, srv.URL)
}

func newPluginTestServiceAt(t *testing.T, baseURL string) *Service {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, name := range []string{"example", "other"} {
		if err := st.SetSetting(context.Background(), "source."+name+".enabled", "0"); err != nil {
			t.Fatal(err)
		}
	}
	cfg := []plugin.Config{{ID: "fake", BaseURL: baseURL, Token: "secret", Enabled: true}}
	if err := plugin.SaveConfigs(context.Background(), st, cfg); err != nil {
		t.Fatal(err)
	}
	svc := New(config.External{Enabled: true}, dir, t.TempDir(), st, nil, nil, nil, testLogger())
	return svc
}

func TestPluginSourceSearchResolveDownload(t *testing.T) {
	srv := fakePluginServer(t)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	ctx := context.Background()

	if svc.sourceByPrefix("fk") == nil || svc.sourceByPrefix("fake") == nil {
		t.Fatal("plugin prefix/alias not registered")
	}
	tracks, err := svc.SearchExplicitAs(ctx, "", "fk", "夜曲")
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].Title != "夜曲" || tracks[0].Source != "fake" || tracks[0].Prefix != "fk" {
		t.Fatalf("tracks = %+v", tracks)
	}

	// Pasting a URL routes to the plugin via manifest url_patterns.
	prefix, ok := svc.matchURLSource(ctx, "https://music.example.test/watch?v=abc")
	if !ok || prefix != "fk" {
		t.Fatalf("matchURLSource = %q, %v; want fk, true", prefix, ok)
	}
	direct, ok := svc.directMatchURL(ctx, "https://music.example.test/watch?v=abc")
	if !ok || len(direct) != 1 || direct[0].Source != "fake" || direct[0].Title != "夜曲" {
		t.Fatalf("directMatchURL = %+v, %v", direct, ok)
	}

	// Resolve returns per-track headers, which the audio proxy must forward.
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rec := httptest.NewRecorder()
	if err := svc.serveProxy(rec, req, "fk", "song1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "FAKEAUDIO-song1") {
		t.Fatalf("proxy response = %d %q", rec.Code, rec.Body.String())
	}

	// Download persistence through source.resolve.
	job := newDownloadJob()
	dest, err := svc.download("fk", "song1", job)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "FAKEAUDIO-song1" {
		t.Fatalf("download content = %q", data)
	}
}

func TestPluginSourceStreamFallbackAndAdmin(t *testing.T) {
	srv := fakePluginServer(t)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	ctx := context.Background()

	// Direct Downloader fallback to source.stream when resolve is unavailable.
	src := &pluginSource{
		svc: svc,
		def: sourcecfg.Definition{Name: "fake", Label: "Fake", Prefix: "fk", Plugin: true},
		manifest: plugin.Manifest{
			APIVersion: 1, ID: "fake", Label: "Fake", Prefix: "fk",
			Capabilities: []string{plugin.CapSourceStream, plugin.CapSourceLyrics, plugin.CapSourceThumbnail},
		},
		cfg: plugin.Config{ID: "fake", BaseURL: srv.URL, Token: "secret", Enabled: true},
	}
	dir := t.TempDir()
	if err := src.Download(ctx, "song1", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "audio.webm")); err != nil {
		t.Fatal("stream fallback did not produce audio.webm")
	}
	text, err := src.Lyrics(ctx, "song1")
	if err != nil || text != "[00:00.00]hi" {
		t.Fatalf("lyrics = %q err %v", text, err)
	}
	destBase := filepath.Join(t.TempDir(), "cover")
	if err := src.FetchThumbnail(ctx, "song1", destBase); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(destBase + ".png"); err != nil || string(data) != "PNGDATA" {
		t.Fatalf("thumbnail = %q err %v", data, err)
	}

	infos := svc.PluginInfos()
	if len(infos) != 1 || infos[0].ID != "fake" || !infos[0].Healthy || infos[0].Prefix != "fk" {
		t.Fatalf("plugin infos = %+v", infos)
	}
	// Reject a prefix conflict from a second plugin manifest.
	if _, err := svc.UpsertPlugin(ctx, "", srv.URL, "secret", true); err == nil {
		t.Fatal("expected duplicate plugin rejection")
	}
	if err := svc.DeletePlugin(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	if svc.sourceByPrefix("fk") != nil {
		t.Fatal("deleted plugin source still registered")
	}
	if len(svc.PluginInfos()) != 0 {
		t.Fatal("deleted plugin still listed")
	}
}

func TestPluginBaseURLPathPrefix(t *testing.T) {
	base := fakePluginServer(t)
	defer base.Close()
	const prefix = "/mingyu"
	prefixed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
		base.Config.Handler.ServeHTTP(w, r2)
	}))
	defer prefixed.Close()

	baseURL := prefixed.URL + prefix
	svc := newPluginTestServiceAt(t, baseURL)
	ctx := context.Background()
	infos := svc.PluginInfos()
	if len(infos) != 1 || !infos[0].Healthy || infos[0].BaseURL != baseURL {
		t.Fatalf("prefixed plugin infos = %+v", infos)
	}
	tracks, err := svc.SearchExplicitAs(ctx, "", "fk", "夜曲")
	if err != nil || len(tracks) != 1 || tracks[0].Title != "夜曲" {
		t.Fatalf("prefixed search = %+v, %v", tracks, err)
	}
	client := plugin.NewClient(plugin.Config{BaseURL: baseURL, Token: "secret"}, "")
	m, err := client.Manifest(ctx)
	if err != nil {
		t.Fatalf("prefixed manifest: %v", err)
	}
	if got := client.SettingsURL(m); got != prefixed.URL+prefix+"/ui" {
		t.Fatalf("prefixed settings URL = %q", got)
	}
	if _, err := svc.UpsertPlugin(ctx, "", baseURL+"/v1", "secret", true); err == nil {
		t.Fatal("base URL ending in /v1 was accepted")
	}
	if _, err := svc.UpsertPlugin(ctx, "", baseURL+"?x=1", "secret", true); err == nil {
		t.Fatal("base URL with query was accepted")
	}
}

func TestPluginSourceStoredNotification(t *testing.T) {
	stored := make(chan string, 1)
	srv := fakePluginServerWithStored(t, func(id string) bool {
		stored <- id
		return true
	})
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	src := svc.sourceByPrefix("fk")
	if src == nil {
		t.Fatal("plugin source not registered")
	}
	svc.notifySourceStored(src, "song1")
	select {
	case id := <-stored:
		if id != "song1" {
			t.Fatalf("stored notification id = %q, want song1", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("plugin did not receive source.stored notification")
	}
}

func TestPluginSourceStoredRetryOnNextCall(t *testing.T) {
	stored := make(chan string, 4)
	var attempts atomic.Int32
	srv := fakePluginServerWithStored(t, func(id string) bool {
		stored <- id
		return attempts.Add(1) > 1
	})
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	src := svc.sourceByPrefix("fk")
	if src == nil {
		t.Fatal("plugin source not registered")
	}
	// First notification fails and remains pending.
	svc.notifySourceStored(src, "song1")
	select {
	case id := <-stored:
		if id != "song1" {
			t.Fatalf("stored id = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing first stored notification")
	}
	// The next plugin request retries the pending notification and succeeds.
	if _, err := src.Meta(context.Background(), "song1"); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-stored:
		if id != "song1" {
			t.Fatalf("retry stored id = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing retried stored notification")
	}
	// Once successful, later plugin calls do not notify again.
	if _, err := src.Meta(context.Background(), "song1"); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-stored:
		t.Fatalf("unexpected extra stored notification for %q", id)
	case <-time.After(150 * time.Millisecond):
	}
}

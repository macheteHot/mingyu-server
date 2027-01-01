package online

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type pluginTestHits struct {
	stream  atomic.Int64
	resolve atomic.Int64
	meta    atomic.Int64
}

func fakePluginServer(t *testing.T) (*httptest.Server, *pluginTestHits) {
	t.Helper()
	hits := &pluginTestHits{}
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
	mux.HandleFunc("/v1/source/resolve", func(w http.ResponseWriter, r *http.Request) {
		hits.resolve.Add(1)
		u, err := url.Parse(strings.TrimSpace(r.URL.Query().Get("url")))
		if err != nil || u.Host == "" {
			http.Error(w, `{"error":{"code":"invalid_request","message":"invalid url"}}`, http.StatusBadRequest)
			return
		}
		id := u.Query().Get("v")
		if id == "" {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) > 0 {
				id = parts[len(parts)-1]
			}
		}
		if id == "" {
			http.Error(w, `{"error":{"code":"invalid_request","message":"missing id"}}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
	mux.HandleFunc("/v1/source/meta", func(w http.ResponseWriter, r *http.Request) {
		hits.meta.Add(1)
		_ = json.NewEncoder(w).Encode(plugin.Track{
			ID: r.URL.Query().Get("id"), Title: "夜曲", Artist: "周杰伦", Duration: 120,
			PageURL: "https://example.test/song1",
		})
	})
	mux.HandleFunc("/v1/source/stream", func(w http.ResponseWriter, r *http.Request) {
		hits.stream.Add(1)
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
	mux.HandleFunc("/ui/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<h1>plugin settings</h1>")
	})
	return httptest.NewServer(mux), hits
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

func TestPluginSourceSearchStreamCacheDownload(t *testing.T) {
	srv, hits := fakePluginServer(t)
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

	// Temporary playback pulls the full stream into the core cache and serves
	// it locally. A second request reuses the cache without calling the plugin.
	serve := func(rangeHeader string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		rec := httptest.NewRecorder()
		if err := svc.Serve(rec, req, "fk", "song1"); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	rec := serve("")
	if rec.Code != http.StatusOK || rec.Body.String() != "STREAMED" {
		t.Fatalf("playback response = %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "audio/webm") {
		t.Fatalf("playback content type = %q", ct)
	}
	rec = serve("bytes=0-2")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "STR" {
		t.Fatalf("range response = %d %q", rec.Code, rec.Body.String())
	}
	if got := hits.stream.Load(); got != 1 {
		t.Fatalf("source.stream calls after two plays = %d, want 1", got)
	}

	// Saving to the library reuses the cached original instead of hitting
	// source.stream again.
	job := newDownloadJob()
	dest, err := svc.download("fk", "song1", job)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "STREAMED" {
		t.Fatalf("download content = %q", data)
	}
	if got := hits.stream.Load(); got != 1 {
		t.Fatalf("source.stream calls after download = %d, want 1", got)
	}
}

func TestPluginResolveSkipsMetaForLocalTrack(t *testing.T) {
	srv, hits := fakePluginServer(t)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	ctx := context.Background()

	res, err := svc.store.DB().Exec(
		`insert into library (name, root_path, created_at) values ('t', '/music', ?)`, store.Now())
	if err != nil {
		t.Fatal(err)
	}
	libID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.DB().Exec(
		`insert into track (id, library_id, title, duration, file_path, origin_type, origin_id, download_state, locked)
		 values ('so-local', ?, '夜曲', 120, 'song.m4a', 'fake', 'abc', 'done', 1)`, libID); err != nil {
		t.Fatal(err)
	}

	// Extra query parameters and host variants still canonicalize to "abc", so
	// the local row is found without source.meta.
	for _, raw := range []string{
		"https://music.example.test/watch?v=abc&list=PL123&si=xyz",
		"https://music.example.test/watch?v=abc&si=other",
	} {
		got, ok := svc.directMatchURL(ctx, raw)
		if !ok || len(got) != 1 || got[0].Source != "local" || got[0].ID != "so-local" {
			t.Fatalf("directMatchURL(%q) = %+v, %v", raw, got, ok)
		}
	}
	if got := hits.resolve.Load(); got != 2 {
		t.Fatalf("source.resolve calls = %d, want 2", got)
	}
	// The exact same URL reuses the short-lived resolve cache.
	if got, ok := svc.directMatchURL(ctx, "https://music.example.test/watch?v=abc&si=other"); !ok ||
		len(got) != 1 || got[0].ID != "so-local" {
		t.Fatalf("cached directMatchURL = %+v, %v", got, ok)
	}
	if got := hits.resolve.Load(); got != 2 {
		t.Fatalf("source.resolve calls after cached search = %d, want 2", got)
	}
	if got := hits.meta.Load(); got != 0 {
		t.Fatalf("source.meta calls for local track = %d, want 0", got)
	}

	// Share resolution follows the same local-first shortcut.
	const shared = "https://music.example.test/watch?v=abc&si=share"
	result, err := svc.resolveShareRef(ctx, "fk", shared, shared, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Songs) != 1 || result.Songs[0].Source != "local" || result.Songs[0].ID != "so-local" {
		t.Fatalf("resolveShareRef songs = %+v", result.Songs)
	}
	if got := hits.meta.Load(); got != 0 {
		t.Fatalf("source.meta calls after share resolve = %d, want 0", got)
	}
}

func TestPluginSourceStreamFallbackAndAdmin(t *testing.T) {
	srv, _ := fakePluginServer(t)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	ctx := context.Background()

	// Direct Downloader uses source.stream.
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
	text, err := src.Lyrics(ctx, "song1", "so-test")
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
	base, _ := fakePluginServer(t)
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

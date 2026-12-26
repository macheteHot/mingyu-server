package lyric

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestPluginLyricsProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "lyr", Label: "Lyrics Plugin", Prefix: "lyr",
				Capabilities: []string{plugin.CapLyricsSearch},
			})
		case "/v1/lyrics/search":
			if r.URL.Query().Get("title") != "夜曲" {
				http.Error(w, `{"error":{"code":"invalid_request"}}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []plugin.LyricsResult{{
				ID: "1", Title: "夜曲", Artist: "周杰伦", Duration: 226,
				Synced: true, Format: "lrc", Content: "[00:01.00]一群嗜血的蚂蚁",
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := plugin.SaveConfigs(ctx, st, []plugin.Config{{ID: "lyr", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	svc := New(st, t.TempDir(), slog.Default())
	// Disable built-in providers so the test only exercises the plugin.
	if err := svc.SaveSettings(ctx, Settings{}); err != nil {
		t.Fatal(err)
	}
	svc.ReloadPlugins(ctx)
	res, err := svc.Search(ctx, Query{Title: "夜曲", Artist: "周杰伦", Duration: 226}, 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Provider != "lyr" || res[0].Content == "" {
		t.Fatalf("results = %+v", res)
	}
}

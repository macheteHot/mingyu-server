package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// startFakeSourcePlugin registers a minimal example plugin (prefix ex) so
// tests of virtual source ids work without built-in sources or network calls.
func startFakeSourcePlugin(t *testing.T, st *store.Store) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "example", Label: "Example", Prefix: "ex", Aliases: []string{"y"},
				Capabilities: []string{plugin.CapSourceSearch, plugin.CapSourceMeta, plugin.CapSourceStream, plugin.CapSourceThumbnail},
			})
		case "/v1/source/meta":
			_ = json.NewEncoder(w).Encode(plugin.Track{ID: r.URL.Query().Get("id"), Title: "Song", Artist: "Artist", Duration: 120})
		case "/v1/source/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"tracks": []plugin.Track{{ID: "dQw4w9WgXcQ", Title: "Song", Artist: "Artist", Duration: 120}}})
		case "/v1/source/stream":
			w.Header().Set("Content-Type", "audio/mp4")
			_, _ = w.Write([]byte("FAKEAUDIO"))
		case "/v1/source/thumbnail":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0, 'T', 'H', 'U', 'M', 'B'})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if err := plugin.SaveConfigs(t.Context(), st, []plugin.Config{{ID: "example", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	return srv
}

// startFakeSourcePluginWithLyrics is the same minimal example plugin with a
// source.lyrics endpoint returning the supplied LRC text.
func startFakeSourcePluginWithLyrics(t *testing.T, st *store.Store, content string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "example", Label: "Example", Prefix: "ex", Aliases: []string{"y"},
				Capabilities: []string{plugin.CapSourceSearch, plugin.CapSourceMeta, plugin.CapSourceStream, plugin.CapSourceThumbnail, plugin.CapSourceLyrics},
			})
		case "/v1/source/meta":
			_ = json.NewEncoder(w).Encode(plugin.Track{ID: r.URL.Query().Get("id"), Title: "Song", Artist: "Artist", Duration: 120})
		case "/v1/source/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"tracks": []plugin.Track{{ID: "dQw4w9WgXcQ", Title: "Song", Artist: "Artist", Duration: 120}}})
		case "/v1/source/lyrics":
			_ = json.NewEncoder(w).Encode(plugin.LyricsResult{Content: content, Format: "lrc", Synced: true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if err := plugin.SaveConfigs(t.Context(), st, []plugin.Config{{ID: "example", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	return srv
}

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
				Capabilities: []string{plugin.CapSourceSearch, plugin.CapSourceMeta, plugin.CapSourceResolve},
			})
		case "/v1/source/meta":
			_ = json.NewEncoder(w).Encode(plugin.Track{ID: r.URL.Query().Get("id"), Title: "Song", Artist: "Artist", Duration: 120})
		case "/v1/source/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"tracks": []plugin.Track{{ID: "dQw4w9WgXcQ", Title: "Song", Artist: "Artist", Duration: 120}}})
		case "/v1/source/resolve":
			_ = json.NewEncoder(w).Encode(plugin.ResolveResult{URL: "https://cdn.example/audio.m4a"})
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

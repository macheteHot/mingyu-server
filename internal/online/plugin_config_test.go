package online

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestPluginConfigSchemaInitAndRecovery(t *testing.T) {
	var (
		mu          sync.Mutex
		initialized bool
		lastConfig  map[string]any
		initCalls   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion:   1,
				ID:           "cfg",
				Label:        "Configured",
				Prefix:       "cfg",
				Capabilities: []string{plugin.CapSourceSearch},
				ConfigSchema: []plugin.ConfigField{
					{Key: "api_key", Label: "API Key", Type: plugin.ConfigTypePassword, Required: true},
					{Key: "region", Label: "Region", Type: plugin.ConfigTypeSelect, Default: "cn", Options: []plugin.ConfigOption{
						{Value: "cn", Label: "China"}, {Value: "overseas", Label: "Overseas"},
					}},
				},
			})
		case "/v1/init":
			var body struct {
				Config map[string]any `json:"config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, `{"error":{"code":"invalid_request","message":"bad body"}}`, http.StatusBadRequest)
				return
			}
			if s, _ := body.Config["api_key"].(string); strings.TrimSpace(s) == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":"invalid_request","message":"api_key required","fields":{"api_key":"required"}}}`)
				return
			}
			mu.Lock()
			lastConfig = body.Config
			initialized = true
			initCalls++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/health":
			mu.Lock()
			ok := initialized
			mu.Unlock()
			if !ok {
				_, _ = io.WriteString(w, `{"ok":false,"reason":"uninitialized"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/source/search":
			mu.Lock()
			ok := initialized
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusPreconditionRequired)
				_, _ = io.WriteString(w, `{"error":{"code":"not_initialized","message":"need config"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"tracks":[{"id":"s1","title":"Song","artist":"A","duration":120}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	svc := New(config.External{Enabled: true}, dir, t.TempDir(), st, nil, nil, nil, testLogger())
	svc.SetPluginKey(bytes.Repeat([]byte{5}, 32))

	info, err := svc.UpsertPlugin(ctx, "", srv.URL, "tok", true)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != "needs_config" || info.Healthy || len(info.MissingConfig) != 1 || info.MissingConfig[0] != "API Key" {
		t.Fatalf("info after add = %+v", info)
	}
	if svc.sourceByPrefix("cfg") != nil {
		t.Fatal("plugin with missing config must not register as a source")
	}
	mu.Lock()
	calls := initCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("init called %d times before config was complete", calls)
	}

	// Missing required value is rejected locally and never reaches init.
	if _, err := svc.UpdatePluginConfig(ctx, "cfg", map[string]any{"region": "overseas"}); err == nil {
		t.Fatal("missing api_key accepted")
	}
	mu.Lock()
	calls = initCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("init called after invalid save")
	}

	info, err = svc.UpdatePluginConfig(ctx, "cfg", map[string]any{"api_key": "top-secret", "region": "overseas"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != "ok" || !info.Healthy {
		t.Fatalf("info after config = %+v", info)
	}
	if len(info.ConfigSecrets) != 1 || info.ConfigSecrets[0] != "api_key" {
		t.Fatalf("configSecrets = %#v", info.ConfigSecrets)
	}
	if info.Config["api_key"] != nil || info.Config["region"] != "overseas" {
		t.Fatalf("config view = %#v", info.Config)
	}
	if svc.sourceByPrefix("cfg") == nil {
		t.Fatal("configured plugin source not registered")
	}
	stored, err := plugin.LoadConfigs(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	rawSecret, _ := stored[0].Config["api_key"].(string)
	if rawSecret == "top-secret" || !strings.HasPrefix(rawSecret, "enc:v1:") {
		t.Fatalf("stored api_key not encrypted: %q", rawSecret)
	}
	mu.Lock()
	if lastConfig["api_key"] != "top-secret" || lastConfig["region"] != "overseas" {
		t.Fatalf("init config = %#v", lastConfig)
	}
	mu.Unlock()

	// Simulate a plugin process restart losing its in-memory config. The next
	// capability call returns 428; the client re-inits and retries once.
	mu.Lock()
	initialized = false
	lastConfig = nil
	initCalls = 0
	mu.Unlock()
	tracks, err := svc.SearchExplicitAs(ctx, "", "cfg", "song")
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].Title != "Song" {
		t.Fatalf("tracks after retry = %+v", tracks)
	}
	mu.Lock()
	if !initialized || initCalls != 1 || lastConfig["api_key"] != "top-secret" {
		t.Fatalf("auto re-init failed: initialized=%v calls=%d config=%#v", initialized, initCalls, lastConfig)
	}
	mu.Unlock()

	// Reload after another restart recovers by init + health instead of
	// leaving the plugin marked unavailable.
	mu.Lock()
	initialized = false
	initCalls = 0
	mu.Unlock()
	svc.ReloadPlugins(ctx)
	info, ok := pluginInfoByID(svc.PluginInfos(), "cfg")
	if !ok || info.Status != "ok" || !info.Healthy {
		t.Fatalf("info after reload = %+v ok=%v", info, ok)
	}
	mu.Lock()
	if !initialized || initCalls == 0 {
		t.Fatalf("reload did not re-init: initialized=%v calls=%d", initialized, initCalls)
	}
	mu.Unlock()
}

func TestPluginWithoutSchemaUninitializedNeedsConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "self", Label: "Self", Prefix: "sf",
				Capabilities: []string{plugin.CapSourceSearch},
			})
		case "/v1/health":
			_, _ = io.WriteString(w, `{"ok":false,"reason":"uninitialized"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := plugin.SaveConfigs(ctx, st, []plugin.Config{{ID: "self", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	svc := New(config.External{Enabled: true}, dir, t.TempDir(), st, nil, nil, nil, testLogger())
	info, ok := pluginInfoByID(svc.PluginInfos(), "self")
	if !ok {
		t.Fatal("plugin not listed")
	}
	if info.Status != "needs_config" || info.Healthy || len(info.ConfigSchema) != 0 {
		t.Fatalf("info = %+v", info)
	}
}

func pluginInfoByID(infos []PluginInfo, id string) (PluginInfo, bool) {
	for _, info := range infos {
		if info.ID == id {
			return info, true
		}
	}
	return PluginInfo{}, false
}

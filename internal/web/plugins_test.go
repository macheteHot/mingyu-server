package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/plugin"
)

func TestPluginAdminAndSettingsProxy(t *testing.T) {
	pluginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mingyu/v1/health":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/mingyu/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "fake", Label: "Fake", Prefix: "fk",
				Capabilities: []string{plugin.CapSourceSearch, plugin.CapSourceStream},
				SettingsURL:  "/ui",
			})
		case "/mingyu/ui/":
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Cookie") != "" {
				http.Error(w, "core cookie leaked", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, "<h1>settings</h1>")
		case "/mingyu/ui/app.js":
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "console.log('ok')")
		default:
			http.NotFound(w, r)
		}
	}))
	defer pluginSrv.Close()

	rig := newPlaylistTestRig(t)
	rig.srv.online = online.New(config.External{Enabled: true}, rig.data, t.TempDir(), rig.store, nil, nil, nil, rig.srv.log)

	rec := rig.do(t, http.MethodPost, "/api/admin/plugins",
		bytes.NewBufferString(`{"baseUrl":"`+pluginSrv.URL+`/mingyu","token":"tok","enabled":true}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("install plugin = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"prefix":"fk"`) {
		t.Fatalf("install response = %s", rec.Body.String())
	}
	rec = rig.do(t, http.MethodGet, "/api/admin/plugins", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"healthy":true`) {
		t.Fatalf("list plugins = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodGet, "/plugins/fake/", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "settings") {
		t.Fatalf("settings proxy = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodGet, "/plugins/fake/app.js", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("settings asset proxy = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodDelete, "/api/admin/plugins/fake", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete plugin = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPluginRefreshReloadsManifest(t *testing.T) {
	var caps atomic.Value
	caps.Store([]string{plugin.CapSourceSearch})
	pluginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "fake", Label: "Fake", Prefix: "fk",
				Capabilities: caps.Load().([]string),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer pluginSrv.Close()

	rig := newPlaylistTestRig(t)
	rig.srv.online = online.New(config.External{Enabled: true}, rig.data, t.TempDir(), rig.store, nil, nil, nil, rig.srv.log)
	rec := rig.do(t, http.MethodPost, "/api/admin/plugins",
		bytes.NewBufferString(`{"baseUrl":"`+pluginSrv.URL+`","enabled":true}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("install plugin = %d %s", rec.Code, rec.Body.String())
	}
	caps.Store([]string{plugin.CapSourceSearch, plugin.CapMetadataSearch})
	rec = rig.do(t, http.MethodPost, "/api/admin/plugins/refresh", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh plugins = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"metadata.search"`) {
		t.Fatalf("refresh response did not include new capability: %s", rec.Body.String())
	}
}

func TestPluginConfigAdminEndpoint(t *testing.T) {
	var initConfig map[string]any
	pluginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion:   1,
				ID:           "fake",
				Label:        "Fake",
				Prefix:       "fk",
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
			_ = json.NewDecoder(r.Body).Decode(&body)
			initConfig = body.Config
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/health":
			if initConfig == nil {
				_, _ = io.WriteString(w, `{"ok":false,"reason":"uninitialized"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer pluginSrv.Close()

	rig := newPlaylistTestRig(t)
	rig.srv.online = online.New(config.External{Enabled: true}, rig.data, t.TempDir(), rig.store, nil, nil, nil, rig.srv.log)
	rec := rig.do(t, http.MethodPost, "/api/admin/plugins",
		bytes.NewBufferString(`{"baseUrl":"`+pluginSrv.URL+`","enabled":true}`), "application/json")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"needs_config"`) {
		t.Fatalf("install plugin = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodPost, "/api/admin/plugins/fake/config",
		bytes.NewBufferString(`{"config":{"api_key":"top-secret","region":"overseas"}}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("save config = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"healthy":true`) || strings.Contains(body, "top-secret") {
		t.Fatalf("save response = %s", body)
	}
	if initConfig["api_key"] != "top-secret" || initConfig["region"] != "overseas" {
		t.Fatalf("init config = %#v", initConfig)
	}
	if !strings.Contains(body, `"configSecrets":["api_key"]`) || !strings.Contains(body, `"region":"overseas"`) {
		t.Fatalf("masked plugin info = %s", body)
	}
}

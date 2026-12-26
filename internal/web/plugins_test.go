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

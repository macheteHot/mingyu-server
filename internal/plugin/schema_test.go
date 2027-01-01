package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func testSchema() []ConfigField {
	min := 1.0
	max := 8.0
	return []ConfigField{
		{Key: "api_key", Label: "API Key", Type: ConfigTypePassword, Required: true},
		{Key: "region", Label: "Region", Type: ConfigTypeSelect, Default: "cn", Options: []ConfigOption{
			{Value: "cn", Label: "China"}, {Value: "overseas", Label: "Overseas"},
		}},
		{Key: "concurrency", Label: "Concurrency", Type: ConfigTypeNumber, Min: &min, Max: &max},
		{Key: "debug", Label: "Debug", Type: ConfigTypeBoolean},
		{Key: "cookies", Label: "Cookies", Type: ConfigTypeTextarea},
	}
}

func TestConfigSchemaEncryptionAndValidation(t *testing.T) {
	schema := testSchema()
	stored := map[string]any{"api_key": "secret-1", "region": "cn", "concurrency": float64(2), "debug": true, "cookies": "a=1\nb=2"}
	key := bytes.Repeat([]byte{7}, 32)
	enc, err := EncryptConfig(schema, stored, key)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := enc["api_key"].(string); raw == "secret-1" || !strings.HasPrefix(raw, encryptedConfigPrefix) {
		t.Fatalf("api_key not encrypted: %#v", enc["api_key"])
	}
	dec, err := DecryptConfig(schema, enc, key)
	if err != nil {
		t.Fatal(err)
	}
	if dec["api_key"] != "secret-1" || dec["region"] != "cn" || dec["cookies"] != "a=1\nb=2" {
		t.Fatalf("decrypted = %#v", dec)
	}

	// Blank password keeps the stored secret; omitted fields keep values.
	next, err := ApplyConfigInput(schema, dec, map[string]any{"api_key": "", "region": "overseas"})
	if err != nil {
		t.Fatal(err)
	}
	if next["api_key"] != "secret-1" || next["region"] != "overseas" || next["concurrency"] != float64(2) {
		t.Fatalf("merged = %#v", next)
	}
	// Missing required secret is rejected.
	if _, err := ApplyConfigInput(schema, map[string]any{}, map[string]any{}); err == nil {
		t.Fatal("missing required api_key accepted")
	}
	// Invalid select, number range and type are rejected.
	if _, err := ApplyConfigInput(schema, dec, map[string]any{"region": "moon"}); err == nil {
		t.Fatal("invalid select accepted")
	}
	if _, err := ApplyConfigInput(schema, dec, map[string]any{"concurrency": float64(99)}); err == nil {
		t.Fatal("out of range number accepted")
	}
	if _, err := ApplyConfigInput(schema, dec, map[string]any{"debug": "yes"}); err == nil {
		t.Fatal("invalid boolean accepted")
	}
	// EffectiveConfig reports missing required labels.
	if _, missing := EffectiveConfig(schema, map[string]any{"region": "cn"}); len(missing) != 1 || missing[0] != "API Key" {
		t.Fatalf("missing = %#v", missing)
	}
	// Manifest validation checks schema types.
	m := Manifest{APIVersion: 1, ID: "p", Label: "P", Prefix: "p", ConfigSchema: []ConfigField{{Key: "x", Label: "X", Type: "unknown"}}}
	if err := ValidateManifest(m); err == nil {
		t.Fatal("unsupported config field type accepted")
	}
}

func TestClientAutoInitRetryOn428(t *testing.T) {
	var initCalls atomic.Int64
	var initialized atomic.Bool
	var gotConfig map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/init":
			var body struct {
				Config map[string]any `json:"config"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotConfig = body.Config
			initialized.Store(true)
			initCalls.Add(1)
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/health":
			if !initialized.Load() {
				_, _ = io.WriteString(w, `{"ok":false,"reason":"uninitialized"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/source/search":
			if !initialized.Load() {
				w.WriteHeader(http.StatusPreconditionRequired)
				_, _ = io.WriteString(w, `{"error":{"code":"not_initialized","message":"need config"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"tracks":[{"id":"s1","title":"Song","artist":"A","duration":100}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := Config{BaseURL: srv.URL, Token: "tok", Config: map[string]any{"api_key": "abc"}}
	c := NewClient(cfg, "")
	health, err := c.HealthStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if health.OK || !IsNotInitialized(c.Health(context.Background())) {
		t.Fatalf("health = %+v", health)
	}
	tracks, err := c.Search(context.Background(), "q", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].ID != "s1" {
		t.Fatalf("tracks = %+v", tracks)
	}
	if initCalls.Load() != 1 || gotConfig["api_key"] != "abc" {
		t.Fatalf("initCalls=%d config=%#v", initCalls.Load(), gotConfig)
	}
}

func TestDecode428MapsToNotInitialized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPreconditionRequired)
		_, _ = io.WriteString(w, `{"error":{"message":"missing config"}}`)
	}))
	defer srv.Close()
	c := NewClient(Config{BaseURL: srv.URL}, "")
	_, err := c.Search(context.Background(), "q", 1)
	if !IsNotInitialized(err) {
		t.Fatalf("err = %#v", err)
	}
}

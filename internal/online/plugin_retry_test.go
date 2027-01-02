package online

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
)

func retryTestPluginServer(t *testing.T, failManifests int64, failFirstStream bool) (*httptest.Server, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	var manifestCalls, streamCalls atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		if manifestCalls.Add(1) <= failManifests {
			http.Error(w, "plugin starting", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(plugin.Manifest{
			APIVersion:   1,
			ID:           "fake",
			Label:        "Fake",
			Prefix:       "fk",
			Capabilities: []string{plugin.CapSourceStream},
		})
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/v1/source/stream", func(w http.ResponseWriter, r *http.Request) {
		call := streamCalls.Add(1)
		if failFirstStream && call == 1 {
			http.Error(w, "temporary upstream failure", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = io.WriteString(w, "STREAMED")
	})
	return httptest.NewServer(mux), &manifestCalls, &streamCalls
}

func TestServePluginTrackRetriesMissingSource(t *testing.T) {
	srv, manifestCalls, streamCalls := retryTestPluginServer(t, 2, false)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	if svc.sourceByPrefix("fk") != nil {
		t.Fatal("plugin source unexpectedly registered before manifest succeeds")
	}
	prev := pluginStreamRetryDelays
	pluginStreamRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { pluginStreamRetryDelays = prev })

	pt, err := svc.store.EnsurePluginTrack(context.Background(), "fake", "fk", "song1", "Song", "Artist", 120)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rec := httptest.NewRecorder()
	if err := svc.ServePluginTrack(rec, req, pt); err != nil {
		t.Fatalf("ServePluginTrack: %v", err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "STREAMED" {
		t.Fatalf("response = %d %q", rec.Code, rec.Body.String())
	}
	if manifestCalls.Load() != 3 {
		t.Fatalf("manifest calls = %d, want 3", manifestCalls.Load())
	}
	if streamCalls.Load() != 1 {
		t.Fatalf("stream calls = %d, want 1", streamCalls.Load())
	}
	if svc.sourceByPrefix("fk") == nil {
		t.Fatal("plugin source not registered after reload")
	}
}

func TestServePluginTrackRetriesStreamErrorBeforeResponse(t *testing.T) {
	srv, _, streamCalls := retryTestPluginServer(t, 0, true)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	prev := pluginStreamRetryDelays
	pluginStreamRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { pluginStreamRetryDelays = prev })

	pt, err := svc.store.EnsurePluginTrack(context.Background(), "fake", "fk", "song2", "Song", "Artist", 120)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rec := httptest.NewRecorder()
	if err := svc.ServePluginTrack(rec, req, pt); err != nil {
		t.Fatalf("ServePluginTrack: %v", err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "STREAMED" {
		t.Fatalf("response = %d %q", rec.Code, rec.Body.String())
	}
	if streamCalls.Load() != 2 {
		t.Fatalf("stream calls = %d, want 2", streamCalls.Load())
	}
}

func TestServePluginTrackReturnsErrorWhenRetriesExhausted(t *testing.T) {
	srv, manifestCalls, _ := retryTestPluginServer(t, 100, false)
	defer srv.Close()
	svc := newPluginTestService(t, srv)
	prev := pluginStreamRetryDelays
	pluginStreamRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { pluginStreamRetryDelays = prev })

	pt, err := svc.store.EnsurePluginTrack(context.Background(), "fake", "fk", "song3", "Song", "Artist", 120)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rec := httptest.NewRecorder()
	if err := svc.ServePluginTrack(rec, req, pt); err == nil {
		t.Fatal("ServePluginTrack unexpectedly succeeded")
	}
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		// httptest.ResponseRecorder defaults Code to 200 without writes.
		if rec.Body.Len() != 0 {
			t.Fatalf("failed retries wrote body %q", rec.Body.String())
		}
	}
	if manifestCalls.Load() != 4 {
		t.Fatalf("manifest calls = %d, want 4", manifestCalls.Load())
	}
}

package apiv1

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestSongProcessingPendingFlagsAndPlayingPriority(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	song := libDecode[Song](t, rec)
	if !song.MetadataPending || song.CoverArt == "" {
		t.Fatalf("unscraped song = %+v", song)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("song detail Cache-Control = %q", cc)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/albums/al-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)

	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/processing", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	proc := libDecode[map[string]any](t, rec)
	cleanup := proc["cleanup"].(map[string]any)
	if proc["metadataPending"] != true || proc["state"] != "metadata_pending" ||
		proc["shouldWait"] != false ||
		cleanup["state"] != "paused" || cleanup["reason"] != "model_disabled" {
		t.Fatalf("processing = %+v", proc)
	}
	for _, key := range []string{"trackId", "available", "stage"} {
		if _, exists := proc[key]; exists {
			t.Fatalf("processing leaked legacy field %q: %+v", key, proc)
		}
	}
	if _, exists := cleanup["shouldWait"]; exists {
		t.Fatalf("cleanup duplicated shouldWait: %+v", cleanup)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("processing Cache-Control = %q", cc)
	}

	// Cover of an album with unscraped tracks is not cacheable.
	if err := os.WriteFile(env.coversDir+"/al-1.jpg", []byte("\xff\xd8\xff\xe0cover-al-1\xff\xd9"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+env.coverRef("al-1"), nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("pending cover Cache-Control = %q", cc)
	}

	// Reporting the song as now-playing promotes it to the playing lane.
	rec = env.request(t, http.MethodPost, "/api/v1/playback/now-playing",
		NowPlayingRequest{SongID: "so-1", PositionSec: 1, IsPlaying: true}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("now-playing = %d %s", rec.Code, rec.Body.String())
	}
	item, _, ok, err := env.store.CleanupQueueState(t.Context(), "so-1")
	if err != nil || !ok || item.Priority != 0 {
		t.Fatalf("playing queue state = %+v ok=%v err=%v", item, ok, err)
	}

	// Once all tracks are scraped/locked, metadata is complete and cacheable.
	if _, err := env.store.DB().Exec(`update track set locked = 1`); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[Song](t, rec); got.MetadataPending {
		t.Fatalf("scraped song still pending = %+v", got)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/so-1/processing", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	proc = libDecode[map[string]any](t, rec)
	if proc["state"] != "ready" ||
		proc["shouldWait"] != false || proc["cleanup"].(map[string]any)["state"] != "done" {
		t.Fatalf("scraped processing = %+v", proc)
	}
	if _, exists := proc["metadataPending"]; exists {
		t.Fatalf("ready local track kept metadataPending: %+v", proc)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+env.coverRef("al-1"), nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if cc := rec.Header().Get("Cache-Control"); cc == "" || cc == "private, no-cache" {
		t.Fatalf("scraped cover Cache-Control = %q", cc)
	}
}

func TestPluginTrackDetailAndProcessingBeforeTrackExists(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()
	preview, err := env.store.EnsurePluginTrack(ctx, "example", "ex", "abcdefghijk", "Preview Song", "Preview Artist", 123)
	if err != nil {
		t.Fatalf("reserve preview: %v", err)
	}
	previewID := preview.ID

	rec := env.request(t, http.MethodGet, "/api/v1/songs/"+previewID, nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	song := libDecode[Song](t, rec)
	if song.ID != previewID || song.Title != "Preview Song" || song.Artist != "Preview Artist" ||
		!song.Temporary || song.MetadataPending || song.DownloadState != "" {
		t.Fatalf("preview song = %+v", song)
	}
	if body := rec.Body.String(); strings.Contains(body, "metadataPending") ||
		strings.Contains(body, "downloadPending") || strings.Contains(body, `"downloadState":"preview"`) {
		t.Fatalf("temporary song leaked legacy fields: %s", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("preview song Cache-Control = %q", cc)
	}

	rec = env.request(t, http.MethodGet, "/api/v1/songs/"+previewID+"/processing", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	proc := libDecode[map[string]any](t, rec)
	if proc["state"] != "preview" || proc["shouldWait"] != false ||
		proc["metadataPending"] != nil || proc["trackId"] != nil || proc["available"] != nil ||
		proc["cleanup"].(map[string]any)["state"] != "preview" ||
		proc["lyrics"].(map[string]any)["state"] != "waiting_download" {
		t.Fatalf("preview processing = %+v", proc)
	}

	// Persisted failure is reported even without a star (e.g. playlist save).
	if err := env.store.SetPluginTrackDownloadState(ctx, preview.Source, preview.RemoteID, "failed", "network down"); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/"+previewID+"/processing", nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	proc = libDecode[map[string]any](t, rec)
	if proc["state"] != "failed" || proc["shouldWait"] != false || proc["error"] != "network down" {
		t.Fatalf("failed preview processing = %+v", proc)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/songs/"+previewID, nil, nil)
	libRequireStatus(t, rec, http.StatusOK)
	if got := libDecode[Song](t, rec); got.DownloadState != "failed" || got.MetadataPending {
		t.Fatalf("failed preview song = %+v", got)
	}
}

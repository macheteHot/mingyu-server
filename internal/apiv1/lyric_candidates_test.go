package apiv1

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestLyricCandidatesRouteRegistry(t *testing.T) {
	var spec *RouteSpec
	for _, r := range AllRoutes() {
		if r.Method == http.MethodGet && r.Pattern == "/api/v1/songs/{id}/lyrics/candidates" {
			copy := r
			spec = &copy
			break
		}
	}
	if spec == nil {
		t.Fatal("lyric candidates route not registered")
	}
	if spec.Auth != AuthUser || spec.Tag != TagLyrics || spec.Handler == nil || spec.Summary == "" {
		t.Fatalf("route spec = %+v", *spec)
	}
	if len(spec.PathParams) != 1 || spec.PathParams[0].Name != "id" || !spec.PathParams[0].Required {
		t.Fatalf("path params = %+v", spec.PathParams)
	}
	byStatus := map[int]any{}
	for _, r := range spec.ResponseTypes {
		byStatus[r.Status] = r.Type
	}
	if _, ok := byStatus[http.StatusOK].(LyricCandidatesResponse); !ok {
		t.Fatalf("200 response type = %T", byStatus[http.StatusOK])
	}
	for _, status := range []int{
		http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable,
	} {
		if _, ok := byStatus[status].(ErrorResponse); !ok {
			t.Fatalf("%d response type = %T", status, byStatus[status])
		}
	}
}

func startFakeLyricsPlugin(t *testing.T, results []plugin.LyricsResult) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "lyr", Label: "Lyrics Plugin", Prefix: "lyr",
				Capabilities: []string{plugin.CapLyricsSearch},
			})
		case "/v1/lyrics/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLyricCandidatesForTemporarySongAreReadOnly(t *testing.T) {
	env := newTestEnv(t)
	srv := startFakeLyricsPlugin(t, []plugin.LyricsResult{
		{ID: "far", Title: "Song", Artist: "Artist", Duration: 120, Synced: true, Content: "[00:01.00]far"},
		{ID: "plain", Title: "Song", Artist: "Artist", Duration: 200, Synced: false, Content: "plain line"},
		{ID: "late", Title: "Song", Artist: "Artist", Duration: 202, Synced: true, Content: "[00:02.00]late"},
		{ID: "early", Title: "Song", Artist: "Artist", Duration: 199, Synced: true, Content: "[00:01.00]early"},
	})
	if err := plugin.SaveConfigs(t.Context(), env.store, []plugin.Config{{ID: "lyr", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if err := env.lyrics.SaveSettings(t.Context(), lyric.Settings{}); err != nil {
		t.Fatal(err)
	}
	env.lyrics.ReloadPlugins(t.Context())

	pt, err := env.store.EnsurePluginTrack(t.Context(), "example", "ex", "remote-1", "Song", "Artist", 200)
	if err != nil {
		t.Fatal(err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/songs/"+pt.ID+"/lyrics/candidates", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var body LyricCandidatesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode candidates: %v body=%s", err, rec.Body.String())
	}
	if body.SongID != pt.ID || len(body.Items) != 3 {
		t.Fatalf("body = %+v", body)
	}
	wantIDs := []string{"early", "late", "plain"}
	for i, want := range wantIDs {
		if body.Items[i].RemoteID != want {
			t.Fatalf("item %d = %+v, want remoteId %q", i, body.Items[i], want)
		}
		if strings.TrimSpace(body.Items[i].Content) == "" {
			t.Fatalf("item %d has no full content: %+v", i, body.Items[i])
		}
	}
	if !body.Items[0].Synced || !body.Items[1].Synced || body.Items[2].Synced {
		t.Fatalf("synced ordering = %+v", body.Items)
	}
	for _, item := range body.Items {
		if item.RemoteID == "far" {
			t.Fatalf("far duration candidate returned: %+v", item)
		}
	}

	if _, err := env.store.Track(t.Context(), pt.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("temporary song was ingested: err=%v", err)
	}
	if stored, err := env.store.Lyric(t.Context(), pt.ID); err != nil || stored != nil {
		t.Fatalf("candidate search wrote a lyric row: lyric=%+v err=%v", stored, err)
	}
}

func TestLyricCandidatesErrors(t *testing.T) {
	env := newTestEnv(t)
	if rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/songs/so-p-missing/lyrics/candidates", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := env.request(t, http.MethodGet, "/api/v1/songs/so-p-missing/lyrics/candidates", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing song status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestLyricCandidatesLocalSong(t *testing.T) {
	env := newTestEnv(t)
	srv := startFakeLyricsPlugin(t, []plugin.LyricsResult{
		{ID: "ok", Title: "Song One", Artist: "Artist One", Duration: 180, Synced: true, Content: "[00:01.00]ok"},
	})
	if err := plugin.SaveConfigs(t.Context(), env.store, []plugin.Config{{ID: "lyr", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if err := env.lyrics.SaveSettings(t.Context(), lyric.Settings{}); err != nil {
		t.Fatal(err)
	}
	env.lyrics.ReloadPlugins(t.Context())

	rec := env.request(t, http.MethodGet, "/api/v1/songs/so-1/lyrics/candidates", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body LyricCandidatesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.SongID != "so-1" || len(body.Items) != 1 || body.Items[0].RemoteID != "ok" {
		t.Fatalf("body = %+v", body)
	}
	if stored, err := env.store.Lyric(t.Context(), "so-1"); err != nil || stored != nil {
		t.Fatalf("local candidate search wrote a lyric row: lyric=%+v err=%v", stored, err)
	}
}

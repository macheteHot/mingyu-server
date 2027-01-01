package apiv1

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

// testEnv is the shared /api/v1 test fixture. It seeds a user, two artists,
// two albums, three file-backed tracks and one playlist. All library tracks
// have real files under libraryRoot so stream/download Range tests work.
type testEnv struct {
	srv         *Server
	store       *store.Store
	user        *store.User
	token       string
	dataDir     string
	libraryRoot string
	coversDir   string
	auth        *auth.Service
	online      *online.Service
	lyrics      *lyric.Service
	transcoder  *transcode.Service
	cfg         config.Config
	events      PlaybackEventStore
	playlistID  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	libraryRoot := filepath.Join(dir, "music")
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(libraryRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := t.Context()
	if err := st.SyncLibraries(ctx, []store.LibrarySpec{{Name: "Online", Path: libraryRoot}}); err != nil {
		t.Fatalf("sync libraries: %v", err)
	}
	libs, err := st.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, err = %v", libs, err)
	}
	libID := int(libs[0].ID)

	user, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatalf("ensure user: %v", err)
	}
	for _, a := range []store.Artist{
		{ID: "ar-1", Name: "Artist One", SortName: "Artist One"},
		{ID: "ar-2", Name: "Artist Two", SortName: "Artist Two"},
	} {
		if err := st.UpsertArtist(ctx, a); err != nil {
			t.Fatalf("artist %s: %v", a.ID, err)
		}
	}
	for _, al := range []store.Album{
		{ID: "al-1", Name: "Album One", ArtistID: "ar-1", CoverArtID: "al-1", Year: 2020},
		{ID: "al-2", Name: "Album Two", ArtistID: "ar-2", CoverArtID: "al-2", Year: 2021},
	} {
		if err := st.UpsertAlbum(ctx, al); err != nil {
			t.Fatalf("album %s: %v", al.ID, err)
		}
	}

	tracks := []struct {
		id, title, artistID, albumID, genre, path, originID string
		trackNo, year                                       int
		duration                                            float64
	}{
		{"so-1", "Song One", "ar-1", "al-1", "Rock", "Artist One/Album One/01 Song One.m4a", "vid1", 1, 2020, 180},
		{"so-2", "Song Two", "ar-1", "al-1", "Rock", "Artist One/Album One/02 Song Two.m4a", "vid2", 2, 2020, 200},
		{"so-3", "Song Three", "ar-2", "al-2", "Jazz", "Artist Two/Album Two/01 Song Three.m4a", "", 1, 2021, 220},
	}
	for _, spec := range tracks {
		abs := filepath.Join(libraryRoot, filepath.FromSlash(spec.path))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		data := []byte("audio-" + spec.id)
		if err := os.WriteFile(abs, data, 0o644); err != nil {
			t.Fatal(err)
		}
		originType := ""
		if spec.originID != "" {
			originType = "example"
		}
		downloadState := "done"
		if originType == "" {
			downloadState = "none"
		}
		id, err := st.UpsertTrack(ctx, store.Track{
			ID: spec.id, LibraryID: libID, ArtistID: spec.artistID, AlbumID: spec.albumID,
			Title: spec.title, SortTitle: spec.title, TrackNo: spec.trackNo, DiscNo: 1,
			Year: spec.year, Genre: spec.genre, Duration: spec.duration,
			Size: int64(len(data)), Suffix: "m4a", ContentType: "audio/mp4", Codec: "aac",
			BitRate: 256, SampleRate: 44100, Channels: 2, FilePath: spec.path,
			OriginType: originType, OriginID: spec.originID, DownloadState: downloadState,
		})
		if err != nil {
			t.Fatalf("track %s: %v", spec.id, err)
		}
		if err := st.SetTrackLocked(ctx, id, true); err != nil {
			t.Fatalf("lock track %s: %v", spec.id, err)
		}
	}
	if err := st.RefreshAlbumStats(ctx); err != nil {
		t.Fatalf("refresh album stats: %v", err)
	}

	coversDir := libraryfs.CoversDir(dataDir)
	if err := os.MkdirAll(coversDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"al-1", "al-2"} {
		if err := os.WriteFile(libraryfs.CoverPath(coversDir, id),
			[]byte("\xff\xd8\xff\xe0cover-"+id+"\xff\xd9"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	playlist, err := st.CreatePlaylist(ctx, user.ID, "Test Playlist", []string{"so-1", "so-2"})
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	authSvc := auth.New(st, bytes.Repeat([]byte("k"), 32))
	token, _, err := authSvc.CreateToken(ctx, user.ID, "test")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	lyr := lyric.New(st, libraryRoot, log)
	sc := scanner.New(st, dataDir, log, lyr)
	on := online.New(config.External{Enabled: false},
		dataDir, libraryRoot, st, nil, nil, nil, log)
	if err := st.SyncSourcePrefixes(ctx, []store.SourcePrefix{{Prefix: "ex", OriginType: "example", Primary: true}}); err != nil {
		t.Fatalf("sync source prefixes: %v", err)
	}
	tr := transcode.New(filepath.Join(dataDir, "transcode"), log)
	cfg := config.Config{
		DataFolder:    dir,
		SessionSecret: "test-session-secret",
		DevMode:       true,
		External:      config.External{Enabled: false, DownloadDir: "music"},
	}
	events := NewMemoryEventStore()
	srv := NewServer(st, authSvc, log, sc, on, lyr, tr, libraryRoot, coversDir, events, cfg)
	srv.update.feedURL = ""
	return &testEnv{
		srv:         srv,
		store:       st,
		user:        user,
		token:       token,
		dataDir:     dataDir,
		libraryRoot: libraryRoot,
		coversDir:   coversDir,
		auth:        authSvc,
		online:      on,
		lyrics:      lyr,
		transcoder:  tr,
		cfg:         cfg,
		events:      events,
		playlistID:  playlist.ID,
	}
}

func (e *testEnv) coverRef(id string) string {
	return libraryfs.VersionedCoverID(e.coversDir, id)
}

// request performs an authenticated test request using the env's bearer token
// by default. Passing any of Authorization, X-API-Key or Cookie in
// headers suppresses the default token.
func (e *testEnv) request(t *testing.T, method, path string, body any, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	return e.doRequest(t, method, path, body, headers, true)
}

// requestNoAuth performs a request without the default bearer token.
func (e *testEnv) requestNoAuth(t *testing.T, method, path string, body any, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	return e.doRequest(t, method, path, body, headers, false)
}

func (e *testEnv) doRequest(t *testing.T, method, path string, body any, headers http.Header, attachToken bool) *httptest.ResponseRecorder {
	t.Helper()
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	h := http.Header{}
	for key, vals := range headers {
		for _, v := range vals {
			h.Add(key, v)
		}
	}
	noAuth := h.Get("X-Test-No-Auth") != ""
	h.Del("X-Test-No-Auth")
	if attachToken && !noAuth &&
		h.Get("Authorization") == "" && h.Get("X-API-Key") == "" &&
		h.Get("Cookie") == "" {
		h.Set("Authorization", "Bearer "+e.token)
	}

	var reader io.Reader
	jsonBody := false
	switch b := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(b)
	case string:
		reader = strings.NewReader(b)
	case io.Reader:
		reader = b
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(encoded)
		jsonBody = true
	}
	if jsonBody && h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json")
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header = h
	rec := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// Decode helpers for tests (kept as methods to avoid package-level collisions
// with other test files).
func (e *testEnv) decodeError(t *testing.T, rec *httptest.ResponseRecorder) ErrorBody {
	t.Helper()
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

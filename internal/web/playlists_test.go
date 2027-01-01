package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type playlistTestRig struct {
	srv    *Server
	store  *store.Store
	data   string
	cookie *http.Cookie
	user   *store.User
}

func newPlaylistTestRig(t *testing.T) *playlistTestRig {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	user, err := st.EnsureDevUser(context.Background(), "alice")
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	srv := &Server{store: st, cfg: config.Config{DataFolder: dataDir},
		secret: []byte("test-secret"), log: slog.Default()}

	rec := httptest.NewRecorder()
	srv.setSession(rec, user.Username)
	res := rec.Result()
	t.Cleanup(func() { _ = res.Body.Close() })
	return &playlistTestRig{srv: srv, store: st, data: dataDir, cookie: res.Cookies()[0], user: user}
}

func (r *playlistTestRig) do(t *testing.T, method, path string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, body)
	}
	req.AddCookie(r.cookie)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	r.srv.ServeHTTP(rec, req)
	return rec
}

// jpegPart builds a multipart body with one small JPEG in the given field.
func jpegPart(t *testing.T, field, name string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile(field, name)
	if err != nil {
		t.Fatalf("multipart: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("multipart write: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestPlaylistCoverLifecycle(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	p, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "晚风", nil)
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	coverPath := libraryfs.PlaylistCoverPath(libraryfs.CoversDir(rig.data), p.ID)

	// No cover yet: the list says so and the cover endpoint 404s.
	rec := rig.do(t, http.MethodGet, "/api/admin/playlists", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var list []playlistView
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("list json: %v", err)
	}
	if len(list) != 1 || list[0].HasCover || list[0].Name != "晚风" {
		t.Fatalf("list = %+v", list)
	}
	if rec := rig.do(t, http.MethodGet, "/api/admin/playlists/"+p.ID+"/cover", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cover before upload = %d, want 404", rec.Code)
	}

	// Upload a JPEG and read it back through both endpoints.
	jpg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F'}
	body, ctype := jpegPart(t, "cover", "cover.jpg", jpg)
	rec = rig.do(t, http.MethodPost, "/api/admin/playlists/"+p.ID+"/cover", body, ctype)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	var uploaded struct {
		HasCover     bool  `json:"hasCover"`
		CoverVersion int64 `json:"coverVersion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("upload json: %v", err)
	}
	if !uploaded.HasCover || uploaded.CoverVersion == 0 {
		t.Fatalf("upload reply = %+v", uploaded)
	}
	if got, err := os.ReadFile(coverPath); err != nil || !bytes.Equal(got, jpg) {
		t.Fatalf("stored cover = %x, %v", got, err)
	}

	rec = rig.do(t, http.MethodGet, "/api/admin/playlists/"+p.ID+"/cover", nil, "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), jpg) {
		t.Fatalf("cover status = %d body=%x", rec.Code, rec.Body.Bytes())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("content-type = %q", ct)
	}

	// The cover art id must resolve to the same file.
	if id := libraryfs.PlaylistCoverID(p.ID); id != "pl-"+p.ID {
		t.Fatalf("cover id = %q", id)
	}

	// A non-JPEG upload is rejected.
	body, ctype = jpegPart(t, "cover", "cover.png", []byte("\x89PNG\r\n\x1a\n"))
	if rec := rig.do(t, http.MethodPost, "/api/admin/playlists/"+p.ID+"/cover", body, ctype); rec.Code != http.StatusBadRequest {
		t.Fatalf("png upload = %d, want 400", rec.Code)
	}

	// Removing the cover deletes the file.
	if rec := rig.do(t, http.MethodDelete, "/api/admin/playlists/"+p.ID+"/cover", nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete cover = %d", rec.Code)
	}
	if _, err := os.Stat(coverPath); !os.IsNotExist(err) {
		t.Fatalf("cover still on disk: %v", err)
	}
}

func TestPlaylistDetailResolvesVirtualIDs(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	installExampleTestPlugin(t, rig.store)
	rig.srv.online = online.New(
		config.External{Enabled: true},
		t.TempDir(), t.TempDir(), rig.store, nil, nil, nil, slog.Default())

	if err := rig.store.SyncLibraries(ctx, []store.LibrarySpec{{Name: "Online", Path: t.TempDir()}}); err != nil {
		t.Fatalf("sync libraries: %v", err)
	}
	libs, err := rig.store.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	if id, err := rig.store.UpsertTrack(ctx, store.Track{
		ID: "so-downloaded", LibraryID: int(libs[0].ID), Title: "Downloaded",
		SortTitle: "Downloaded", Duration: 120, Suffix: "m4a", ContentType: "audio/mp4",
		FilePath: "Artist/Album/Downloaded.m4a", OriginType: "example", OriginID: "dQw4w9WgXcQ",
		DownloadState: "done",
	}); err != nil {
		t.Fatalf("track: %v", err)
	} else if err := rig.store.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatalf("lock: %v", err)
	}
	p, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "mixed",
		[]string{"so-downloaded", "ex:dQw4w9WgXcQ", "ex:gone"})
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}

	if err := rig.store.RecordPlay(ctx, rig.user.ID, "so-downloaded", time.Now()); err != nil {
		t.Fatalf("record play: %v", err)
	}
	if err := rig.store.RecordPlay(ctx, rig.user.ID, "so-downloaded", time.Now()); err != nil {
		t.Fatalf("record play: %v", err)
	}

	rec := rig.do(t, http.MethodGet, "/api/admin/playlists/"+p.ID, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail playlistDetailView
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	if len(detail.Entries) != 3 {
		t.Fatalf("entries = %+v", detail.Entries)
	}
	if detail.Entries[2].ID != "so-downloaded" || !detail.Entries[2].Ready || detail.Entries[2].Missing {
		t.Fatalf("oldest entry = %+v", detail.Entries[2])
	}
	if detail.Entries[0].PlayCount != 0 || detail.Entries[1].PlayCount != 2 || detail.Entries[2].PlayCount != 2 {
		t.Fatalf("play counts = %d/%d/%d, want 0/2/2", detail.Entries[0].PlayCount, detail.Entries[1].PlayCount, detail.Entries[2].PlayCount)
	}
	// The virtual id resolves to the downloaded row, so it stays playable.
	if detail.Entries[1].ID != "so-downloaded" || !detail.Entries[1].Ready {
		t.Fatalf("virtual entry = %+v", detail.Entries[1])
	}
	if !detail.Entries[0].Missing || detail.Entries[0].ID != "ex:gone" {
		t.Fatalf("missing entry = %+v", detail.Entries[0])
	}

	// Another user cannot see or change this playlist.
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	rec = httptest.NewRecorder()
	rig.srv.setSession(rec, bob.Username)
	other := rec.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodGet, "/api/admin/playlists/"+p.ID, nil)
	req.AddCookie(other)
	out := httptest.NewRecorder()
	rig.srv.ServeHTTP(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("other user detail = %d, want 404", out.Code)
	}
}

func TestPlaylistDeleteRemovesPlaylistAndCover(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	p, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "待删除", []string{"so-one"})
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	coverPath := libraryfs.PlaylistCoverPath(libraryfs.CoversDir(rig.data), p.ID)
	if err := os.MkdirAll(filepath.Dir(coverPath), 0o755); err != nil {
		t.Fatalf("mkdir covers: %v", err)
	}
	if err := os.WriteFile(coverPath, []byte("jpg"), 0o644); err != nil {
		t.Fatalf("write cover: %v", err)
	}

	// A different user cannot delete it.
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	rec := httptest.NewRecorder()
	rig.srv.setSession(rec, bob.Username)
	other := rec.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodDelete, "/api/admin/playlists/"+p.ID, nil)
	req.AddCookie(other)
	out := httptest.NewRecorder()
	rig.srv.ServeHTTP(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("other user delete = %d, want 404", out.Code)
	}

	if rec := rig.do(t, http.MethodDelete, "/api/admin/playlists/"+p.ID, nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := rig.store.Playlist(ctx, rig.user.ID, p.ID); err == nil {
		t.Fatalf("playlist still exists after delete")
	}
	if ids, err := rig.store.PlaylistTrackIDs(ctx, p.ID); err != nil || len(ids) != 0 {
		t.Fatalf("track ids after delete = %v, %v", ids, err)
	}
	if _, err := os.Stat(coverPath); !os.IsNotExist(err) {
		t.Fatalf("cover still on disk: %v", err)
	}
	if rec := rig.do(t, http.MethodDelete, "/api/admin/playlists/"+p.ID, nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", rec.Code)
	}
}

func TestPlaylistRemoveTrack(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	installExampleTestPlugin(t, rig.store)
	rig.srv.online = online.New(
		config.External{Enabled: true},
		t.TempDir(), t.TempDir(), rig.store, nil, nil, nil, slog.Default())
	p, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "mixed", []string{"ex:one", "ex:two", "ex:three"})
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}

	// Another user cannot remove a track.
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	rec := httptest.NewRecorder()
	rig.srv.setSession(rec, bob.Username)
	other := rec.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodDelete, "/api/admin/playlists/"+p.ID+"/tracks/0", nil)
	req.AddCookie(other)
	out := httptest.NewRecorder()
	rig.srv.ServeHTTP(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("other user remove = %d, want 404", out.Code)
	}

	if rec := rig.do(t, http.MethodDelete, "/api/admin/playlists/"+p.ID+"/tracks/1", nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove status = %d body=%s", rec.Code, rec.Body.String())
	}
	ids, err := rig.store.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || len(ids) != 2 || ids[0] != "ex:three" || ids[1] != "ex:one" {
		t.Fatalf("ids after remove = %v, %v", ids, err)
	}
	rec = rig.do(t, http.MethodGet, "/api/admin/playlists/"+p.ID, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d", rec.Code)
	}
	var detail playlistDetailView
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	if len(detail.Entries) != 2 || detail.SongCount != 2 {
		t.Fatalf("detail = %+v", detail)
	}

	if rec := rig.do(t, http.MethodDelete, "/api/admin/playlists/"+p.ID+"/tracks/9", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("out of range remove = %d, want 404", rec.Code)
	}
	if rec := rig.do(t, http.MethodDelete, "/api/admin/playlists/"+p.ID+"/tracks/x", nil, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid index remove = %d, want 400", rec.Code)
	}
	if rec := rig.do(t, http.MethodPost, "/api/admin/playlists/"+p.ID+"/tracks/0", nil, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post remove = %d, want 405", rec.Code)
	}
}

func TestPlaylistPublicToggle(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	rig.srv.online = online.New(config.External{}, t.TempDir(), t.TempDir(),
		rig.store, nil, nil, nil, slog.Default())
	p, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "公开测试", []string{"so-one"})
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}

	body := bytes.NewBufferString(`{"public":true}`)
	rec := rig.do(t, http.MethodPatch, "/api/admin/playlists/"+p.ID, body, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", rec.Code, rec.Body.String())
	}
	var view playlistView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("patch json: %v", err)
	}
	if view.ID != p.ID || !view.Public {
		t.Fatalf("patched view = %+v", view)
	}
	updated, err := rig.store.Playlist(ctx, rig.user.ID, p.ID)
	if err != nil {
		t.Fatalf("load playlist: %v", err)
	}
	if !updated.Public || updated.Revision != p.Revision+1 || updated.ChangedAt == p.ChangedAt {
		t.Fatalf("updated playlist = %+v (was %+v)", updated, p)
	}
	ids, err := rig.store.PlaylistTrackIDs(ctx, p.ID)
	if err != nil || len(ids) != 1 || ids[0] != "so-one" {
		t.Fatalf("entries changed by public toggle: %v %v", ids, err)
	}

	// Another user cannot toggle it.
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	session := httptest.NewRecorder()
	rig.srv.setSession(session, bob.Username)
	req := httptest.NewRequest(http.MethodPatch, "/api/admin/playlists/"+p.ID,
		bytes.NewBufferString(`{"public":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(session.Result().Cookies()[0])
	out := httptest.NewRecorder()
	rig.srv.ServeHTTP(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("other user patch = %d, want 404", out.Code)
	}

	// Toggle back to private; missing/invalid body is rejected.
	rec = rig.do(t, http.MethodPatch, "/api/admin/playlists/"+p.ID,
		bytes.NewBufferString(`{"public":false}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("private patch = %d body=%s", rec.Code, rec.Body.String())
	}
	updated, err = rig.store.Playlist(ctx, rig.user.ID, p.ID)
	if err != nil || updated.Public {
		t.Fatalf("playlist still public: %+v, %v", updated, err)
	}
	if rec := rig.do(t, http.MethodPatch, "/api/admin/playlists/"+p.ID,
		bytes.NewBufferString(`{}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty patch = %d, want 400", rec.Code)
	}
}

func installExampleTestPlugin(t *testing.T, st *store.Store) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "example", Label: "Example", Prefix: "ex",
				Capabilities: []string{plugin.CapSourceMeta, plugin.CapSourceStream},
			})
		case "/v1/source/meta":
			_ = json.NewEncoder(w).Encode(plugin.Track{ID: r.URL.Query().Get("id"), Title: "Song", Artist: "Artist", Duration: 120})
		case "/v1/source/stream":
			w.Header().Set("Content-Type", "audio/mp4")
			_, _ = io.WriteString(w, "FAKEAUDIO")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if err := plugin.SaveConfigs(t.Context(), st, []plugin.Config{{ID: "example", BaseURL: srv.URL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
}

package apiv1

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

func extraTestJPEGPart(t *testing.T, field, name string, data []byte) ([]byte, string) {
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
	return buf.Bytes(), mw.FormDataContentType()
}

func TestWebPlaylistExtraRouteSpecs(t *testing.T) {
	routes := webPlaylistExtraRoutes()
	if len(routes) != 5 {
		t.Fatalf("web playlist extra routes = %d want 5", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("incomplete route: %+v", spec)
		}
		if spec.Tag != TagPlaylists || spec.Auth != AuthUser {
			t.Fatalf("route %s %s tag/auth = %q/%q", spec.Method, spec.Pattern, spec.Tag, spec.Auth)
		}
		key := spec.Method + " " + spec.Pattern
		if _, dup := byKey[key]; dup {
			t.Fatalf("duplicate route %s", key)
		}
		byKey[key] = spec
	}

	checks := []struct {
		key         string
		requestType any
		status      int
		respType    any
	}{
		{"POST /api/v1/playlists/{id}/cover", nil, http.StatusOK, PlaylistCoverResponse{}},
		{"DELETE /api/v1/playlists/{id}/cover", nil, http.StatusOK, PlaylistCoverResponse{}},
		{"GET /api/v1/smart-playlists", nil, http.StatusOK, ItemsTotal[SmartPlaylistDTO]{}},
		{"POST /api/v1/smart-playlists", CreateSmartPlaylistRequest{}, http.StatusCreated, SmartPlaylistDTO{}},
		{"DELETE /api/v1/smart-playlists/{id}", nil, http.StatusNoContent, nil},
	}
	for _, tc := range checks {
		spec, ok := byKey[tc.key]
		if !ok {
			t.Fatalf("missing route %s", tc.key)
		}
		if reflect.TypeOf(spec.RequestType) != reflect.TypeOf(tc.requestType) {
			t.Fatalf("%s request type = %T want %T", tc.key, spec.RequestType, tc.requestType)
		}
		found := false
		for _, resp := range spec.ResponseTypes {
			if resp.Status == tc.status && reflect.TypeOf(resp.Type) == reflect.TypeOf(tc.respType) && resp.Description != "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing response %d/%T: %+v", tc.key, tc.status, tc.respType, spec.ResponseTypes)
		}
	}
	if got := byKey["POST /api/v1/playlists/{id}/cover"].PathParams; len(got) != 1 || got[0].Name != "id" || !got[0].Required {
		t.Fatalf("cover upload path params = %+v", got)
	}
	if got := byKey["DELETE /api/v1/playlists/{id}/cover"].PathParams; len(got) != 1 || got[0].Name != "id" || !got[0].Required {
		t.Fatalf("cover delete path params = %+v", got)
	}
	if got := byKey["DELETE /api/v1/smart-playlists/{id}"].PathParams; len(got) != 1 || got[0].Name != "id" || !got[0].Required {
		t.Fatalf("smart delete path params = %+v", got)
	}

	all := map[string]RouteSpec{}
	for _, spec := range AllRoutes() {
		key := spec.Method + " " + spec.Pattern
		if _, dup := all[key]; dup {
			t.Fatalf("duplicate AllRoutes entry %s", key)
		}
		all[key] = spec
	}
	for key := range byKey {
		if _, ok := all[key]; !ok {
			t.Fatalf("AllRoutes missing %s", key)
		}
	}
}

func TestPlaylistCoverUploadDeleteLifecycle(t *testing.T) {
	env := newTestEnv(t)
	id := env.playlistID
	path := "/api/v1/playlists/" + id + "/cover"
	jpg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0xff, 0xd9}
	body, ctype := extraTestJPEGPart(t, "cover", "cover.jpg", jpg)

	rec := env.request(t, http.MethodPost, path, body, http.Header{"Content-Type": {ctype}})
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("upload content-type = %q", got)
	}
	var uploaded PlaylistCoverResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("decode upload %q: %v", rec.Body.String(), err)
	}
	coverPath := libraryfs.PlaylistCoverPath(env.coversDir, id)
	st, err := os.Stat(coverPath)
	if err != nil {
		t.Fatalf("stat cover: %v", err)
	}
	if !uploaded.HasCover || uploaded.CoverVersion == 0 || uploaded.CoverVersion != st.ModTime().UnixMilli() {
		t.Fatalf("upload response = %+v, mtime ms = %d", uploaded, st.ModTime().UnixMilli())
	}
	stored, err := os.ReadFile(coverPath)
	if err != nil || !bytes.Equal(stored, jpg) {
		t.Fatalf("stored cover = %x, err=%v", stored, err)
	}

	// The media cover route serves the uploaded file with playlist no-cache headers.
	rec = env.request(t, http.MethodGet, "/api/v1/covers/"+libraryfs.PlaylistCoverID(id), nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), jpg) {
		t.Fatalf("media cover status = %d body=%x", rec.Code, rec.Body.Bytes())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("media cover content-type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("media cover cache-control = %q", got)
	}

	// A non-JPEG upload is rejected and leaves the stored cover intact.
	body, ctype = extraTestJPEGPart(t, "cover", "cover.png", []byte("\x89PNG\r\n\x1a\n"))
	rec = env.request(t, http.MethodPost, path, body, http.Header{"Content-Type": {ctype}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("png upload = %d %s", rec.Code, rec.Body.String())
	}
	if stored, err := os.ReadFile(coverPath); err != nil || !bytes.Equal(stored, jpg) {
		t.Fatalf("cover changed after bad upload: %x %v", stored, err)
	}

	// A multipart body without the cover field is rejected.
	body, ctype = extraTestJPEGPart(t, "image", "cover.jpg", jpg)
	rec = env.request(t, http.MethodPost, path, body, http.Header{"Content-Type": {ctype}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("missing cover field = %d %s", rec.Code, rec.Body.String())
	}

	// DELETE removes the file and returns the same state shape as POST.
	rec = env.request(t, http.MethodDelete, path, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	var deleted PlaylistCoverResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &deleted); err != nil {
		t.Fatalf("decode delete %q: %v", rec.Body.String(), err)
	}
	if deleted.HasCover || deleted.CoverVersion != 0 {
		t.Fatalf("delete response = %+v", deleted)
	}
	if _, err := os.Stat(coverPath); !os.IsNotExist(err) {
		t.Fatalf("cover still exists after delete: %v", err)
	}
	// Deleting an absent cover is idempotent.
	rec = env.request(t, http.MethodDelete, path, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second delete status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Missing playlist and unauthenticated calls fail with v1 errors.
	rec = env.request(t, http.MethodDelete, "/api/v1/playlists/does-not-exist/cover", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing playlist delete = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, "/api/v1/playlists/does-not-exist/cover", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing playlist upload = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodDelete, path, nil, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth delete = %d %s", rec.Code, rec.Body.String())
	}
	body, ctype = extraTestJPEGPart(t, "cover", "cover.jpg", jpg)
	rec = env.requestNoAuth(t, http.MethodPost, path, body, http.Header{"Content-Type": {ctype}})
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth upload = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPlaylistCoverOwnership(t *testing.T) {
	env := newTestEnv(t)
	_, bobToken := playlistTestUserToken(t, env, "bob")
	body, ctype := extraTestJPEGPart(t, "cover", "cover.jpg", []byte{0xff, 0xd8, 0xff, 0xe0, 0xff, 0xd9})
	path := "/api/v1/playlists/" + env.playlistID + "/cover"

	// Alice's playlist starts private: Bob sees 404 for upload and delete.
	rec := playlistTestRequestAs(t, env, bobToken, http.MethodPost, path, body, http.Header{"Content-Type": {ctype}})
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("foreign private upload = %d %s", rec.Code, rec.Body.String())
	}
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodDelete, path, nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("foreign private delete = %d %s", rec.Code, rec.Body.String())
	}

	// Foreign playlists stay hidden even if the legacy public flag is set.
	public := true
	if err := env.store.UpdatePlaylistV1(t.Context(), env.user.ID, env.playlistID, nil, &public, nil); err != nil {
		t.Fatalf("set legacy public flag: %v", err)
	}
	body, ctype = extraTestJPEGPart(t, "cover", "cover.jpg", []byte{0xff, 0xd8, 0xff, 0xe0, 0xff, 0xd9})
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodPost, path, body, http.Header{"Content-Type": {ctype}})
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("foreign upload = %d %s", rec.Code, rec.Body.String())
	}
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodDelete, path, nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("foreign delete = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(libraryfs.PlaylistCoverPath(env.coversDir, env.playlistID)); !os.IsNotExist(err) {
		t.Fatalf("foreign request wrote a cover: %v", err)
	}
}

func TestSmartPlaylistLifecycle(t *testing.T) {
	env := newTestEnv(t)
	base := "/api/v1/smart-playlists"

	rec := env.request(t, http.MethodGet, base, nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty list = %d %s", rec.Code, rec.Body.String())
	}
	var page ItemsTotal[SmartPlaylistDTO]
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode empty list: %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("empty page = %+v", page)
	}
	rec = env.requestNoAuth(t, http.MethodGet, base, nil, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth list = %d %s", rec.Code, rec.Body.String())
	}

	createReq := CreateSmartPlaylistRequest{
		Name:  "  Rock  ",
		Rules: "artist=ar-1&tab=albums&songsQ=hi&songsSort=title%3Aasc&detailSort=name%3Adesc&evil=1&album=",
	}
	rec = env.request(t, http.MethodPost, base, createReq, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created SmartPlaylistDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create %q: %v", rec.Body.String(), err)
	}
	if created.ID == "" || created.Name != "Rock" {
		t.Fatalf("created = %+v", created)
	}
	rules, err := url.ParseQuery(created.Rules)
	if err != nil {
		t.Fatalf("parse saved rules %q: %v", created.Rules, err)
	}
	if rules.Get("tab") != "songs" || rules.Get("artist") != "ar-1" || rules.Get("songsQ") != "hi" ||
		rules.Get("songsSort") != "title:asc" || rules.Get("detailSort") != "name:desc" {
		t.Fatalf("saved rules = %v", rules)
	}
	if rules.Has("evil") || rules.Has("album") {
		t.Fatalf("disallowed/empty rules leaked: %v", rules)
	}

	rec = env.request(t, http.MethodGet, base, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", rec.Code, rec.Body.String())
	}
	page = ItemsTotal[SmartPlaylistDTO]{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0] != created {
		t.Fatalf("list = %+v want %+v", page, created)
	}
	stored, err := env.store.SmartPlaylists(t.Context(), env.user.ID)
	if err != nil || len(stored) != 1 || stored[0].Name != "Rock" || stored[0].Rules != created.Rules {
		t.Fatalf("store smart playlists = %+v err=%v", stored, err)
	}

	// Duplicate names are 409.
	rec = env.request(t, http.MethodPost, base, CreateSmartPlaylistRequest{Name: " Rock ", Rules: "artist=ar-2"}, nil)
	if rec.Code != http.StatusConflict || env.decodeError(t, rec).Code != CodeConflict {
		t.Fatalf("duplicate create = %d %s", rec.Code, rec.Body.String())
	}

	// Validation failures are 422 with v1 errors.
	for _, req := range []CreateSmartPlaylistRequest{
		{Name: "   ", Rules: "artist=ar-1"},
		{Name: strings.Repeat("x", 513), Rules: ""},
		{Name: "BadRules", Rules: "artist=%zz"},
	} {
		rec = env.request(t, http.MethodPost, base, req, nil)
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("validation %+v = %d %s", req, rec.Code, rec.Body.String())
		}
	}
	rec = env.request(t, http.MethodPost, base, []byte("{"), http.Header{"Content-Type": {"application/json"}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed JSON = %d %s", rec.Code, rec.Body.String())
	}

	// Second playlist for deletion and cross-user isolation.
	rec = env.request(t, http.MethodPost, base, CreateSmartPlaylistRequest{Name: "Jazz", Rules: "artist=ar-2"}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("second create = %d %s", rec.Code, rec.Body.String())
	}
	var second SmartPlaylistDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second create: %v", err)
	}

	bob, bobToken := playlistTestUserToken(t, env, "bob")
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodDelete, base+"/"+created.ID, nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("foreign delete = %d %s", rec.Code, rec.Body.String())
	}
	// Bob sees an empty list and may create his own playlist with the same name.
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodGet, base, nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("bob list = %d %s", rec.Code, rec.Body.String())
	}
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodPost, base,
		CreateSmartPlaylistRequest{Name: "Rock", Rules: "artist=ar-1"}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("bob create same name = %d %s", rec.Code, rec.Body.String())
	}
	_ = bob

	rec = env.request(t, http.MethodDelete, base+"/"+second.ID, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodDelete, base+"/"+second.ID, nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("delete missing = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodDelete, base+"/"+created.ID, nil, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth delete = %d %s", rec.Code, rec.Body.String())
	}
}

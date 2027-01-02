package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func playlistTestUserToken(t *testing.T, env *testEnv, username string) (*store.User, string) {
	t.Helper()
	u, err := env.store.EnsureDevUser(t.Context(), username)
	if err != nil {
		t.Fatalf("ensure user %s: %v", username, err)
	}
	token, _, err := env.auth.CreateToken(t.Context(), u.ID, "test-"+username)
	if err != nil {
		t.Fatalf("create token %s: %v", username, err)
	}
	return u, token
}

func playlistTestRequestAs(t *testing.T, env *testEnv, token, method, path string, body any, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	h := http.Header{}
	for k, vals := range headers {
		for _, v := range vals {
			h.Add(k, v)
		}
	}
	if h.Get("Authorization") == "" && h.Get("X-API-Key") == "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return env.request(t, method, path, body, h)
}

func playlistTestDecodeDetail(t *testing.T, rec *httptest.ResponseRecorder) PlaylistDetail {
	t.Helper()
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("unexpected status %d body=%s", rec.Code, rec.Body.String())
	}
	var detail PlaylistDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode playlist detail %q: %v", rec.Body.String(), err)
	}
	return detail
}

func playlistTestDecodePaginated(t *testing.T, rec *httptest.ResponseRecorder) Paginated[PlaylistSummary] {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected status %d body=%s", rec.Code, rec.Body.String())
	}
	var page Paginated[PlaylistSummary]
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode playlist page %q: %v", rec.Body.String(), err)
	}
	return page
}

func playlistTestPreconditionDetails(t *testing.T, env *testEnv, rec *httptest.ResponseRecorder) (string, int) {
	t.Helper()
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("status = %d want 412 body=%s", rec.Code, rec.Body.String())
	}
	body := env.decodeError(t, rec)
	if body.Code != CodePreconditionFailed {
		t.Fatalf("error code = %q want %q", body.Code, CodePreconditionFailed)
	}
	details, ok := body.Details.(map[string]any)
	if !ok {
		t.Fatalf("details = %#v", body.Details)
	}
	etag, _ := details["etag"].(string)
	rev, _ := details["revision"].(float64)
	return etag, int(rev)
}

func TestPlaylistRouteSpecs(t *testing.T) {
	routes := playlistRoutes()
	if len(routes) != 8 {
		t.Fatalf("playlist routes = %d want 8", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("incomplete playlist route: %+v", spec)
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
		{"GET /api/v1/playlists", nil, http.StatusOK, Paginated[PlaylistSummary]{}},
		{"POST /api/v1/playlists", CreatePlaylistRequest{}, http.StatusCreated, PlaylistDetail{}},
		{"GET /api/v1/playlists/{id}", nil, http.StatusOK, PlaylistDetail{}},
		{"PATCH /api/v1/playlists/{id}", UpdatePlaylistRequest{}, http.StatusOK, PlaylistDetail{}},
		{"DELETE /api/v1/playlists/{id}", nil, http.StatusNoContent, nil},
		{"POST /api/v1/playlists/{id}/entries", AddPlaylistEntriesRequest{}, http.StatusOK, PlaylistDetail{}},
		{"DELETE /api/v1/playlists/{id}/entries/{entryId}", nil, http.StatusOK, PlaylistDetail{}},
		{"PUT /api/v1/playlists/{id}/entries/order", ReorderPlaylistEntriesRequest{}, http.StatusOK, PlaylistDetail{}},
	}
	for _, tc := range checks {
		spec, ok := byKey[tc.key]
		if !ok {
			t.Fatalf("missing route %s", tc.key)
		}
		if reflect.TypeOf(spec.RequestType) != reflect.TypeOf(tc.requestType) {
			t.Fatalf("%s request type = %#v want %#v", tc.key, spec.RequestType, tc.requestType)
		}
		found := false
		for _, resp := range spec.ResponseTypes {
			if resp.Status == tc.status && reflect.TypeOf(resp.Type) == reflect.TypeOf(tc.respType) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing response %d/%#v: %+v", tc.key, tc.status, tc.respType, spec.ResponseTypes)
		}
	}
	if got := byKey["GET /api/v1/playlists/{id}"].QueryParams; len(got) != 2 {
		t.Fatalf("detail query params = %+v", got)
	}
	if got := byKey["DELETE /api/v1/playlists/{id}/entries/{entryId}"].PathParams; len(got) != 2 {
		t.Fatalf("entry delete path params = %+v", got)
	}
}

func TestPlaylistListAndPagination(t *testing.T) {
	env := newTestEnv(t)
	bob, _ := playlistTestUserToken(t, env, "bob")

	if _, err := env.store.CreatePlaylistV1(t.Context(), bob.ID, "Bob Private", false, []string{"so-1"}); err != nil {
		t.Fatal(err)
	}

	rec := env.request(t, http.MethodGet, "/api/v1/playlists", nil, nil)
	page := playlistTestDecodePaginated(t, rec)
	if page.Total != 1 || page.Offset != 0 || page.Limit != 50 || len(page.Items) != 1 {
		t.Fatalf("default page = %+v", page)
	}
	own := page.Items[0]
	if own.ID != env.playlistID || own.Name != "Test Playlist" || own.Owner != "alice" || own.OwnerID != env.user.ID ||
		own.Readonly || own.System || own.SongCount != 2 || own.Duration != 380 ||
		own.Changed == "" || own.Revision != 1 || own.CoverArt != libraryfs.PlaylistCoverID(env.playlistID) {
		t.Fatalf("own summary = %+v", own)
	}

	// Other users' playlists are never exposed.
	if strings.Contains(rec.Body.String(), "Bob Public") || strings.Contains(rec.Body.String(), "Bob Private") {
		t.Fatalf("foreign playlist leaked into list: %s", rec.Body.String())
	}

	rec = env.request(t, http.MethodGet, "/api/v1/playlists?offset=99&limit=1", nil, nil)
	page = playlistTestDecodePaginated(t, rec)
	if page.Total != 1 || len(page.Items) != 0 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty page = %+v body=%s", page, rec.Body.String())
	}

	rec = env.request(t, http.MethodGet, "/api/v1/playlists?limit=999", nil, nil)
	page = playlistTestDecodePaginated(t, rec)
	if page.Limit != 200 {
		t.Fatalf("limit cap = %d want 200", page.Limit)
	}

	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/playlists", nil, nil)
	if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
		t.Fatalf("unauth list = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPlaylistDetailEntriesETag(t *testing.T) {
	env := newTestEnv(t)
	path := "/api/v1/playlists/" + env.playlistID

	rec := env.request(t, http.MethodGet, path, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d body=%s", rec.Code, rec.Body.String())
	}
	wantETag := `"pl-` + env.playlistID + `-1"`
	if got := rec.Header().Get("ETag"); got != wantETag {
		t.Fatalf("ETag = %q want %q", got, wantETag)
	}
	detail := playlistTestDecodeDetail(t, rec)
	if detail.ID != env.playlistID || detail.Name != "Test Playlist" || detail.Owner != "alice" ||
		detail.OwnerID != env.user.ID || detail.Readonly || detail.System ||
		detail.SongCount != 2 || detail.Duration != 380 || detail.Changed == "" ||
		detail.Revision != 1 || detail.CoverArt != libraryfs.PlaylistCoverID(env.playlistID) ||
		detail.EntryTotal != 2 || len(detail.Entries) != 2 {
		t.Fatalf("detail = %+v", detail)
	}
	seenEntryIDs := map[string]bool{}
	seenSongIDs := map[string]bool{}
	entryIDs := make([]string, 0, len(detail.Entries))
	for _, entry := range detail.Entries {
		if !strings.HasPrefix(entry.ID, "pli-") || seenEntryIDs[entry.ID] {
			t.Fatalf("bad/duplicate entry id: %+v", entry)
		}
		seenEntryIDs[entry.ID] = true
		entryIDs = append(entryIDs, entry.ID)
		if _, err := parsePlaylistEntryID(entry.ID); err != nil {
			t.Fatalf("parse entry id %q: %v", entry.ID, err)
		}
		if _, err := time.Parse(time.RFC3339, entry.AddedAt); err != nil {
			t.Fatalf("addedAt %q: %v", entry.AddedAt, err)
		}
		if entry.Song == nil {
			t.Fatalf("entry song not hydrated: %+v", entry)
		}
		if entry.Song.ID != entry.SongID || entry.Song.Title == "" {
			t.Fatalf("hydrated song = %+v songId=%q", entry.Song, entry.SongID)
		}
		seenSongIDs[entry.SongID] = true
	}
	if !seenSongIDs["so-1"] || !seenSongIDs["so-2"] {
		t.Fatalf("entry song ids = %v", seenSongIDs)
	}

	// Entry ids are stable across requests.
	detail2 := playlistTestDecodeDetail(t, env.request(t, http.MethodGet, path, nil, nil))
	if len(detail2.Entries) != len(entryIDs) {
		t.Fatalf("second detail entries = %+v", detail2.Entries)
	}
	for i, entry := range detail2.Entries {
		if entry.ID != entryIDs[i] {
			t.Fatalf("entry id changed at %d: %q -> %q", i, entryIDs[i], entry.ID)
		}
	}

	// Entry pagination keeps EntryTotal for the whole playlist.
	pageRec := env.request(t, http.MethodGet, path+"?offset=1&limit=1", nil, nil)
	pageDetail := playlistTestDecodeDetail(t, pageRec)
	if pageDetail.EntryTotal != 2 || len(pageDetail.Entries) != 1 || pageDetail.Entries[0].ID != entryIDs[1] {
		t.Fatalf("entry page = %+v", pageDetail)
	}
	emptyRec := env.request(t, http.MethodGet, path+"?offset=5&limit=5", nil, nil)
	emptyDetail := playlistTestDecodeDetail(t, emptyRec)
	if emptyDetail.EntryTotal != 2 || len(emptyDetail.Entries) != 0 ||
		!strings.Contains(emptyRec.Body.String(), `"entries":[]`) {
		t.Fatalf("empty entry page = %+v body=%s", emptyDetail, emptyRec.Body.String())
	}

	// Conditional GET.
	notModified := env.request(t, http.MethodGet, path, nil, http.Header{"If-None-Match": {wantETag}})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 ||
		notModified.Header().Get("ETag") != wantETag {
		t.Fatalf("304 = %d body=%q etag=%q", notModified.Code, notModified.Body.String(), notModified.Header().Get("ETag"))
	}
	staleTag := env.request(t, http.MethodGet, path, nil,
		http.Header{"If-None-Match": {`"pl-` + env.playlistID + `-99"`}})
	if staleTag.Code != http.StatusOK {
		t.Fatalf("non-matching If-None-Match = %d %s", staleTag.Code, staleTag.Body.String())
	}

	// Unresolved virtual id keeps songId with song null.
	virtual, err := env.store.CreatePlaylistV1(t.Context(), env.user.ID, "Virtual", false, []string{"ex:missing"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.DB().ExecContext(t.Context(),
		`insert into playlist_item (playlist_id, track_id, added_at) values (?, ?, null)`,
		virtual.ID, "so-1"); err != nil {
		t.Fatal(err)
	}
	virtualRec := env.request(t, http.MethodGet, "/api/v1/playlists/"+virtual.ID, nil, nil)
	virtualDetail := playlistTestDecodeDetail(t, virtualRec)
	if virtualDetail.EntryTotal != 2 || len(virtualDetail.Entries) != 2 {
		t.Fatalf("virtual detail = %+v", virtualDetail)
	}
	var foundVirtual, foundLegacy bool
	for _, entry := range virtualDetail.Entries {
		switch entry.SongID {
		case "ex:missing":
			foundVirtual = true
			if entry.Song != nil || entry.AddedAt == "" {
				t.Fatalf("virtual entry = %+v", entry)
			}
		case "so-1":
			foundLegacy = true
			if entry.AddedAt != "" || entry.Song == nil || entry.Song.ID != "so-1" {
				t.Fatalf("legacy entry = %+v", entry)
			}
		}
	}
	if !foundVirtual || !foundLegacy {
		t.Fatalf("virtual/legacy entries = %+v", virtualDetail.Entries)
	}
	if !strings.Contains(virtualRec.Body.String(), `"song":null`) {
		t.Fatalf("unresolved entry did not encode song null: %s", virtualRec.Body.String())
	}

	// Missing playlist.
	rec = env.request(t, http.MethodGet, "/api/v1/playlists/no-such-playlist", nil, nil)
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("missing playlist = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPlaylistAccessPermissions(t *testing.T) {
	env := newTestEnv(t)
	bob, bobToken := playlistTestUserToken(t, env, "bob")

	bobPublic, err := env.store.CreatePlaylistV1(t.Context(), bob.ID, "Bob Public", true, []string{"so-3"})
	if err != nil {
		t.Fatal(err)
	}
	bobPrivate, err := env.store.CreatePlaylistV1(t.Context(), bob.ID, "Bob Private", false, []string{"so-1"})
	if err != nil {
		t.Fatal(err)
	}

	// Foreign playlists are hidden whether or not the public flag is set.
	for _, foreignID := range []string{bobPublic.ID, bobPrivate.ID} {
		rec := env.request(t, http.MethodGet, "/api/v1/playlists/"+foreignID, nil, nil)
		if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
			t.Fatalf("foreign playlist %s = %d %s", foreignID, rec.Code, rec.Body.String())
		}
	}
	rec := env.request(t, http.MethodGet, "/api/v1/playlists/no-such-playlist", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing playlist detail = %d %s", rec.Code, rec.Body.String())
	}

	// Owner can read their own playlist without the readonly flag.
	rec = playlistTestRequestAs(t, env, bobToken, http.MethodGet, "/api/v1/playlists/"+bobPrivate.ID, nil, nil)
	own := playlistTestDecodeDetail(t, rec)
	if own.Readonly || own.OwnerID != bob.ID || len(own.Entries) != 1 {
		t.Fatalf("owner detail = %+v", own)
	}
	entryID := own.Entries[0].ID

	// Mutations on a foreign playlist are hidden as 404.
	mutations := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPatch, "/api/v1/playlists/" + bobPublic.ID, UpdatePlaylistRequest{Name: playlistTestStrPtr("hacked")}},
		{http.MethodDelete, "/api/v1/playlists/" + bobPublic.ID, nil},
		{http.MethodPost, "/api/v1/playlists/" + bobPublic.ID + "/entries", AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}}},
		{http.MethodDelete, "/api/v1/playlists/" + bobPublic.ID + "/entries/" + entryID, nil},
		{http.MethodPut, "/api/v1/playlists/" + bobPublic.ID + "/entries/order", ReorderPlaylistEntriesRequest{EntryIDs: []string{entryID}}},
	}
	for _, mut := range mutations {
		rec := env.request(t, mut.method, mut.path, mut.body, nil)
		if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
			t.Fatalf("%s %s = %d %s", mut.method, mut.path, rec.Code, rec.Body.String())
		}
	}

	// Unauthenticated access to every playlist endpoint is rejected.
	unauth := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/playlists", nil},
		{http.MethodPost, "/api/v1/playlists", CreatePlaylistRequest{Name: "x"}},
		{http.MethodGet, "/api/v1/playlists/" + env.playlistID, nil},
		{http.MethodPatch, "/api/v1/playlists/" + env.playlistID, UpdatePlaylistRequest{Name: playlistTestStrPtr("x")}},
		{http.MethodDelete, "/api/v1/playlists/" + env.playlistID, nil},
		{http.MethodPost, "/api/v1/playlists/" + env.playlistID + "/entries", AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}}},
		{http.MethodDelete, "/api/v1/playlists/" + env.playlistID + "/entries/pli-1", nil},
		{http.MethodPut, "/api/v1/playlists/" + env.playlistID + "/entries/order", ReorderPlaylistEntriesRequest{EntryIDs: []string{"pli-1"}}},
	}
	for _, tc := range unauth {
		rec := env.requestNoAuth(t, tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusUnauthorized || env.decodeError(t, rec).Code != CodeInvalidToken {
			t.Fatalf("unauth %s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestPlaylistCreate(t *testing.T) {
	env := newTestEnv(t)

	rec := env.request(t, http.MethodPost, "/api/v1/playlists",
		CreatePlaylistRequest{Name: "  Road Trip  ", SongIDs: []string{"so-3", "so-1"}}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	detail := playlistTestDecodeDetail(t, rec)
	if detail.Name != "Road Trip" || detail.Readonly || detail.System ||
		detail.Owner != "alice" || detail.OwnerID != env.user.ID || detail.Revision != 1 ||
		detail.SongCount != 2 || detail.Duration != 400 || detail.EntryTotal != 2 ||
		len(detail.Entries) != 2 || detail.CoverArt != libraryfs.PlaylistCoverID(detail.ID) {
		t.Fatalf("created detail = %+v", detail)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/v1/playlists/"+detail.ID {
		t.Fatalf("Location = %q", loc)
	}
	if etag := rec.Header().Get("ETag"); etag != `"pl-`+detail.ID+`-1"` {
		t.Fatalf("ETag = %q", etag)
	}
	if detail.Entries[0].SongID != "so-3" || detail.Entries[1].SongID != "so-1" {
		t.Fatalf("entry order = %+v", detail.Entries)
	}
	if detail.Entries[0].Song == nil || detail.Entries[0].Song.Title != "Song Three" ||
		detail.Entries[1].Song == nil || detail.Entries[1].Song.Title != "Song One" {
		t.Fatalf("hydrated songs = %+v", detail.Entries)
	}

	// Malformed JSON.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists", "{", nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed create = %d %s", rec.Code, rec.Body.String())
	}
	// Empty name.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists", CreatePlaylistRequest{Name: "   "}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("empty name create = %d %s", rec.Code, rec.Body.String())
	}
	// Unknown song id.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists",
		CreatePlaylistRequest{Name: "Bad", SongIDs: []string{"so-1", "so-nope"}}, nil)
	errBody := env.decodeError(t, rec)
	if rec.Code != http.StatusUnprocessableEntity || errBody.Code != CodeValidationFailed {
		t.Fatalf("unknown song create = %d %s", rec.Code, rec.Body.String())
	}
	if details, ok := errBody.Details.(map[string]any); !ok || details["songId"] != "so-nope" {
		t.Fatalf("unknown song details = %#v", errBody.Details)
	}
	// Blank song id.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists",
		CreatePlaylistRequest{Name: "Bad", SongIDs: []string{""}}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("blank song create = %d %s", rec.Code, rec.Body.String())
	}
	// Empty song list yields an empty JSON array.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists", CreatePlaylistRequest{Name: "Empty"}, nil)
	empty := playlistTestDecodeDetail(t, rec)
	if rec.Code != http.StatusCreated || empty.EntryTotal != 0 || len(empty.Entries) != 0 ||
		!strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("empty create = %d %+v body=%s", rec.Code, empty, rec.Body.String())
	}
}

func TestPlaylistUpdateDeleteAndPreconditions(t *testing.T) {
	env := newTestEnv(t)
	path := "/api/v1/playlists/" + env.playlistID
	etag1 := `"pl-` + env.playlistID + `-1"`
	etag2 := `"pl-` + env.playlistID + `-2"`
	etag3 := `"pl-` + env.playlistID + `-3"`

	rec := env.request(t, http.MethodPatch, path,
		UpdatePlaylistRequest{Name: playlistTestStrPtr("  Renamed  ")},
		http.Header{"If-Match": {etag1}})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch = %d %s", rec.Code, rec.Body.String())
	}
	detail := playlistTestDecodeDetail(t, rec)
	if detail.Name != "Renamed" || detail.Revision != 2 ||
		detail.EntryTotal != 2 || len(detail.Entries) != 2 || rec.Header().Get("ETag") != etag2 {
		t.Fatalf("patched detail = %+v etag=%q", detail, rec.Header().Get("ETag"))
	}

	// Stale If-Match returns 412 with current etag/revision details.
	rec = env.request(t, http.MethodPatch, path, UpdatePlaylistRequest{Name: playlistTestStrPtr("Stale")},
		http.Header{"If-Match": {etag1}})
	currentETag, currentRev := playlistTestPreconditionDetails(t, env, rec)
	if currentETag != etag2 || currentRev != 2 {
		t.Fatalf("stale details = %q rev %d", currentETag, currentRev)
	}

	// Malformed If-Match.
	rec = env.request(t, http.MethodPatch, path, UpdatePlaylistRequest{Name: playlistTestStrPtr("X")},
		http.Header{"If-Match": {"garbage"}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed If-Match = %d %s", rec.Code, rec.Body.String())
	}

	// Validation errors.
	rec = env.request(t, http.MethodPatch, path, UpdatePlaylistRequest{Name: playlistTestStrPtr("  ")},
		http.Header{"If-Match": {etag2}})
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("blank patch name = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPatch, path, UpdatePlaylistRequest{},
		http.Header{"If-Match": {etag2}})
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("empty patch = %d %s", rec.Code, rec.Body.String())
	}

	// If-Match is optional.
	rec = env.request(t, http.MethodPatch, path, UpdatePlaylistRequest{Name: playlistTestStrPtr("No Match")}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch without If-Match = %d %s", rec.Code, rec.Body.String())
	}
	detail = playlistTestDecodeDetail(t, rec)
	if detail.Name != "No Match" || detail.Revision != 3 || rec.Header().Get("ETag") != etag3 {
		t.Fatalf("patch without If-Match detail = %+v etag=%q", detail, rec.Header().Get("ETag"))
	}

	// Stale delete precondition.
	rec = env.request(t, http.MethodDelete, path, nil, http.Header{"If-Match": {etag1}})
	currentETag, currentRev = playlistTestPreconditionDetails(t, env, rec)
	if currentETag != etag3 || currentRev != 3 {
		t.Fatalf("delete stale details = %q rev %d", currentETag, currentRev)
	}
	// Malformed delete If-Match.
	rec = env.request(t, http.MethodDelete, path, nil, http.Header{"If-Match": {"nope"}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("delete malformed If-Match = %d %s", rec.Code, rec.Body.String())
	}
	// Successful delete.
	rec = env.request(t, http.MethodDelete, path, nil, http.Header{"If-Match": {etag3}})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete = %d body=%q", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, path, nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPlaylistEntryMutations(t *testing.T) {
	env := newTestEnv(t)

	// Duplicate songIds on create fail with 409.
	rec := env.request(t, http.MethodPost, "/api/v1/playlists",
		CreatePlaylistRequest{Name: "Dup", SongIDs: []string{"so-1", "so-1"}}, nil)
	if rec.Code != http.StatusConflict || env.decodeError(t, rec).Code != CodeConflict {
		t.Fatalf("duplicate create = %d %s", rec.Code, rec.Body.String())
	}

	// Start with an empty playlist.
	rec = env.request(t, http.MethodPost, "/api/v1/playlists", CreatePlaylistRequest{Name: "Entries"}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	detail := playlistTestDecodeDetail(t, rec)
	id := detail.ID
	base := "/api/v1/playlists/" + id
	etag1 := rec.Header().Get("ETag")
	etag := func(rev int) string { return `"pl-` + id + `-` + strconv.Itoa(rev) + `"` }

	// Add bottom.
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}, Position: "bottom"},
		http.Header{"If-Match": {etag1}})
	detail = playlistTestDecodeDetail(t, rec)
	if detail.Revision != 2 || rec.Header().Get("ETag") != etag(2) ||
		len(detail.Entries) != 1 || detail.Entries[0].SongID != "so-1" ||
		detail.Entries[0].Song == nil || detail.EntryTotal != 1 {
		t.Fatalf("add bottom = %+v etag=%q", detail, rec.Header().Get("ETag"))
	}
	e1 := detail.Entries[0].ID

	// Add top (two songs preserve requested order).
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-2", "so-3"}, Position: "top"},
		http.Header{"If-Match": {etag(2)}})
	detail = playlistTestDecodeDetail(t, rec)
	if detail.Revision != 3 || rec.Header().Get("ETag") != etag(3) ||
		len(detail.Entries) != 3 || detail.Entries[0].SongID != "so-2" ||
		detail.Entries[1].SongID != "so-3" || detail.Entries[2].ID != e1 {
		t.Fatalf("add top = %+v", detail)
	}
	e2, e3 := detail.Entries[0].ID, detail.Entries[1].ID

	// Existing and repeated songs are rejected with 409 and leave the playlist
	// unchanged.
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-1", "so-2"}},
		http.Header{"If-Match": {etag(3)}})
	if rec.Code != http.StatusConflict || env.decodeError(t, rec).Code != CodeConflict {
		t.Fatalf("duplicate add = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodGet, base, nil, nil)
	detail = playlistTestDecodeDetail(t, rec)
	if detail.Revision != 3 || rec.Header().Get("ETag") != etag(3) ||
		len(detail.Entries) != 3 ||
		detail.Entries[0].ID != e2 || detail.Entries[1].ID != e3 ||
		detail.Entries[2].ID != e1 {
		t.Fatalf("after duplicate add = %+v etag=%q", detail, rec.Header().Get("ETag"))
	}
	etag3 := rec.Header().Get("ETag")

	// Validation and precondition failures for add.
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{}, Position: "top"}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("empty add = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}, Position: "middle"}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("bad position add = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-nope"}}, nil)
	if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
		t.Fatalf("unknown add = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}}, http.Header{"If-Match": {etag(2)}})
	currentETag, currentRev := playlistTestPreconditionDetails(t, env, rec)
	if currentETag != etag(3) || currentRev != 3 {
		t.Fatalf("add stale details = %q rev %d", currentETag, currentRev)
	}
	rec = env.request(t, http.MethodPost, base+"/entries", "{", nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("add malformed JSON = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPost, base+"/entries",
		AddPlaylistEntriesRequest{SongIDs: []string{"so-1"}}, http.Header{"If-Match": {"bad"}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("add malformed If-Match = %d %s", rec.Code, rec.Body.String())
	}

	// Reorder to a valid permutation.
	wantOrder := []string{e1, e3, e2}
	rec = env.request(t, http.MethodPut, base+"/entries/order",
		ReorderPlaylistEntriesRequest{EntryIDs: wantOrder},
		http.Header{"If-Match": {etag3}})
	detail = playlistTestDecodeDetail(t, rec)
	if detail.Revision != 4 || rec.Header().Get("ETag") != etag(4) || len(detail.Entries) != 3 {
		t.Fatalf("reorder = %+v etag=%q", detail, rec.Header().Get("ETag"))
	}
	for i, entry := range detail.Entries {
		if entry.ID != wantOrder[i] {
			t.Fatalf("reordered entry %d = %q want %q", i, entry.ID, wantOrder[i])
		}
	}
	if detail.Entries[0].SongID != "so-1" || detail.Entries[1].SongID != "so-3" ||
		detail.Entries[2].SongID != "so-2" {
		t.Fatalf("reordered songs = %+v", detail.Entries)
	}
	etag4 := rec.Header().Get("ETag")

	// Invalid reorders.
	invalidOrders := [][]string{
		{e1, e3},
		{e1, e1, e2},
		{e1, e2, "pli-999999"},
		{"garbage"},
	}
	for _, order := range invalidOrders {
		rec = env.request(t, http.MethodPut, base+"/entries/order",
			ReorderPlaylistEntriesRequest{EntryIDs: order}, http.Header{"If-Match": {etag4}})
		if rec.Code != http.StatusUnprocessableEntity || env.decodeError(t, rec).Code != CodeValidationFailed {
			t.Fatalf("invalid order %v = %d %s", order, rec.Code, rec.Body.String())
		}
	}
	// Stale reorder precondition.
	rec = env.request(t, http.MethodPut, base+"/entries/order",
		ReorderPlaylistEntriesRequest{EntryIDs: wantOrder}, http.Header{"If-Match": {etag3}})
	currentETag, currentRev = playlistTestPreconditionDetails(t, env, rec)
	if currentETag != etag4 || currentRev != 4 {
		t.Fatalf("reorder stale details = %q rev %d", currentETag, currentRev)
	}

	// Remove one entry by stable id.
	rec = env.request(t, http.MethodDelete, base+"/entries/"+e2, nil,
		http.Header{"If-Match": {etag4}})
	detail = playlistTestDecodeDetail(t, rec)
	if detail.Revision != 5 || rec.Header().Get("ETag") != etag(5) ||
		detail.EntryTotal != 2 || len(detail.Entries) != 2 {
		t.Fatalf("remove = %+v etag=%q", detail, rec.Header().Get("ETag"))
	}
	for _, entry := range detail.Entries {
		if entry.ID == e2 {
			t.Fatalf("removed entry still present: %+v", detail.Entries)
		}
	}
	etag5 := rec.Header().Get("ETag")

	// Removing the same entry again is 404.
	rec = env.request(t, http.MethodDelete, base+"/entries/"+e2, nil,
		http.Header{"If-Match": {etag5}})
	if rec.Code != http.StatusNotFound || env.decodeError(t, rec).Code != CodeNotFound {
		t.Fatalf("remove missing = %d %s", rec.Code, rec.Body.String())
	}
	// Malformed entry id.
	rec = env.request(t, http.MethodDelete, base+"/entries/not-an-id", nil, nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("malformed entry id = %d %s", rec.Code, rec.Body.String())
	}
	// Malformed If-Match on remove.
	rec = env.request(t, http.MethodDelete, base+"/entries/"+e3, nil,
		http.Header{"If-Match": {"nope"}})
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("remove malformed If-Match = %d %s", rec.Code, rec.Body.String())
	}
	// Stale If-Match on remove keeps the entry.
	rec = env.request(t, http.MethodDelete, base+"/entries/"+e3, nil,
		http.Header{"If-Match": {etag4}})
	currentETag, currentRev = playlistTestPreconditionDetails(t, env, rec)
	if currentETag != etag5 || currentRev != 5 {
		t.Fatalf("remove stale details = %q rev %d", currentETag, currentRev)
	}
	rec = env.request(t, http.MethodGet, base, nil, nil)
	detail = playlistTestDecodeDetail(t, rec)
	if detail.EntryTotal != 2 {
		t.Fatalf("entry was removed despite stale If-Match: %+v", detail)
	}
}
func playlistTestStrPtr(s string) *string { return &s }
func playlistTestBoolPtr(b bool) *bool    { return &b }

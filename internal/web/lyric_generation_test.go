package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/lyricgen"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type fakeLyricGenerator struct {
	public     lyricgen.Public
	saveCalled bool
	enabled    bool
	baseURL    string
	model      string
	apiKey     string
	prompt     string
	clearKey   bool
	protocol   string
}

func (f *fakeLyricGenerator) PublicSettings(context.Context) (lyricgen.Public, error) {
	return f.public, nil
}

func (f *fakeLyricGenerator) ListModels(context.Context, string, string, bool) ([]string, error) {
	return []string{"audio-lm"}, nil
}

func (f *fakeLyricGenerator) SaveWithProtocol(_ context.Context, enabled bool, baseURL, model, apiKey, prompt string, clearKey bool, protocol string) error {
	f.saveCalled = true
	f.enabled = enabled
	f.baseURL = baseURL
	f.model = model
	f.apiKey = apiKey
	f.prompt = prompt
	f.clearKey = clearKey
	f.protocol = protocol
	f.public.Enabled = enabled
	f.public.BaseURL = baseURL
	f.public.Model = model
	f.public.Protocol = protocol
	f.public.HasKey = apiKey != "" && !clearKey
	f.public.Prompt = prompt
	return nil
}

func cookieForUser(t *testing.T, s *Server, username string) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	s.setSession(rec, username)
	return rec.Result().Cookies()[0]
}

func TestLyricModelSettingsAdmin(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := t.Context()
	if _, err := rig.store.EnsureDevUser(ctx, "viewer"); err != nil {
		t.Fatal(err)
	}
	viewer := cookieForUser(t, rig.srv, "viewer")

	// Without a generator the endpoint explains it is unavailable.
	rec := rig.do(t, http.MethodGet, "/api/admin/lyrics/model", nil, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil generator GET = %d %s", rec.Code, rec.Body.String())
	}

	fake := &fakeLyricGenerator{public: lyricgen.Public{
		Enabled: true, BaseURL: "https://model.example/v1", Model: "audio-lm",
		HasKey: true, Prompt: "prompt",
	}}
	rig.srv.lyricGen = fake

	// A regular user cannot read or write model settings.
	req := httptest.NewRequest(http.MethodGet, "/api/admin/lyrics/model", nil)
	req.AddCookie(viewer)
	w := httptest.NewRecorder()
	rig.srv.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer GET = %d", w.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/admin/lyrics/model", bytes.NewBufferString(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(viewer)
	w = httptest.NewRecorder()
	rig.srv.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer POST = %d", w.Code)
	}

	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/model", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET model = %d %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("model json: %v", err)
	}
	if got["baseUrl"] != "https://model.example/v1" || got["model"] != "audio-lm" || got["hasKey"] != true {
		t.Fatalf("model response = %s", rec.Body.String())
	}
	if _, ok := got["apiKey"]; ok {
		t.Fatal("model response must never include apiKey")
	}

	body := `{"enabled":false,"baseUrl":" https://new.example/v1 ","model":" new-model ","apiKey":"super-secret-key","clearKey":true,"prompt":"p","protocol":"responses"}`
	rec = rig.do(t, http.MethodPost, "/api/admin/lyrics/model", bytes.NewBufferString(body), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST model = %d %s", rec.Code, rec.Body.String())
	}
	if !fake.saveCalled || fake.enabled || fake.baseURL != "https://new.example/v1" || fake.model != "new-model" ||
		fake.apiKey != "super-secret-key" || !fake.clearKey || fake.prompt != "p" || fake.protocol != "responses" {
		t.Fatalf("Save args = %+v", fake)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("super-secret-key")) || bytes.Contains(rec.Body.Bytes(), []byte("apiKey")) {
		t.Fatalf("POST model leaked key: %s", rec.Body.String())
	}
}

func seedLyricTestTrack(t *testing.T, st *store.Store) string {
	t.Helper()
	ctx := context.Background()
	res, err := st.DB().Exec(`insert into library(name,root_path,created_at) values('demo','/library','')`)
	if err != nil {
		t.Fatal(err)
	}
	lid, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertArtist(ctx, store.Artist{ID: "ar-ly", Name: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAlbum(ctx, store.Album{ID: "al-ly", ArtistID: "ar-ly", CoverArtID: "al-ly", Name: "Album"}); err != nil {
		t.Fatal(err)
	}
	id := "so-ly"
	if _, err := st.UpsertTrack(ctx, store.Track{
		ID: id, LibraryID: int(lid), ArtistID: "ar-ly", AlbumID: "al-ly",
		Title: "Track", SortTitle: "Track", FilePath: "lyric.flac", Duration: 210, DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestManualLyricUploadAndHistoryRestore(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := context.Background()
	rig.srv.lyrics = lyric.New(rig.store, rig.data, rig.srv.log)
	trackID := seedLyricTestTrack(t, rig.store)
	if _, err := rig.store.EnsureDevUser(ctx, "viewer"); err != nil {
		t.Fatal(err)
	}
	viewer := cookieForUser(t, rig.srv, "viewer")

	upload := func(content string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"trackId": trackID, "content": content, "note": "n"})
		return rig.do(t, http.MethodPost, "/api/admin/lyrics/upload", bytes.NewBuffer(body), "application/json")
	}
	// A non-admin cannot upload authoritative lyrics.
	req := httptest.NewRequest(http.MethodPost, "/api/admin/lyrics/upload", bytes.NewBufferString(`{"trackId":"`+trackID+`","content":"[00:01.00]x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(viewer)
	w := httptest.NewRecorder()
	rig.srv.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer upload = %d", w.Code)
	}
	if rec := upload("   "); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty upload = %d %s", rec.Code, rec.Body.String())
	}

	firstContent := "[00:01.00]第一版"
	rec := upload(firstContent)
	if rec.Code != http.StatusOK {
		t.Fatalf("first upload = %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || !result.OK {
		t.Fatalf("first upload reply = %s (%v)", rec.Body.String(), err)
	}

	secondContent := "[00:02.00]第二版"
	rec = upload(secondContent)
	if rec.Code != http.StatusOK {
		t.Fatalf("second upload = %d %s", rec.Code, rec.Body.String())
	}
	var second struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil || !second.OK {
		t.Fatalf("second upload reply = %s (%v)", rec.Body.String(), err)
	}
	if second.Version == "" {
		t.Fatal("upload response missing latest version")
	}

	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/track?id="+trackID, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET track lyric = %d %s", rec.Code, rec.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(detail["content"].(string)) != secondContent || detail["source"] != "manual" || detail["origin"] != "manual" ||
		detail["authoritative"] != true || detail["manualBy"] != rig.user.ID || detail["version"] == "" {
		t.Fatalf("manual detail = %s", rec.Body.String())
	}

	// History keeps the earlier manual version and can restore it while
	// remaining authoritative manual.
	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/history?trackId="+trackID, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("history = %d %s", rec.Code, rec.Body.String())
	}
	var history struct {
		Versions []struct {
			ID      int64  `json:"id"`
			Content string `json:"content"`
			Origin  string `json:"origin"`
			Source  string `json:"source"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	var oldID int64
	for _, v := range history.Versions {
		if strings.TrimSpace(v.Content) == firstContent {
			oldID = v.ID
		}
	}
	if oldID == 0 {
		t.Fatalf("history missing first version: %s", rec.Body.String())
	}
	restoreBody, _ := json.Marshal(map[string]any{"trackId": trackID, "versionId": oldID})
	rec = rig.do(t, http.MethodPost, "/api/admin/lyrics/history/restore", bytes.NewBuffer(restoreBody), "application/json")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/track?id="+trackID, nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(detail["content"].(string)) != firstContent || detail["authoritative"] != true || detail["origin"] != "manual" {
		t.Fatalf("restored detail = %s", rec.Body.String())
	}

	// String version ids (as sent by the admin table) are accepted too.
	rec = rig.do(t, http.MethodPost, "/api/admin/lyrics/history/restore",
		bytes.NewBufferString(`{"trackId":"`+trackID+`","versionId":"`+strconv.FormatInt(oldID, 10)+`"}`), "application/json")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("restore with string id = %d %s", rec.Code, rec.Body.String())
	}
	// Force generation refuses authoritative manual lyrics with a conflict.
	rec = rig.do(t, http.MethodPost, "/api/admin/lyrics/queue/force",
		bytes.NewBufferString(`{"trackId":"`+trackID+`"}`), "application/json")
	if rec.Code != http.StatusConflict {
		t.Fatalf("force manual = %d %s", rec.Code, rec.Body.String())
	}
}

func TestUserLyricApprovalPatch(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := context.Background()
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	rec := rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID,
		bytes.NewBufferString(`{"lyricApprovalRequired":true}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch approval = %d %s", rec.Code, rec.Body.String())
	}
	updated, err := rig.store.UserByID(ctx, bob.ID)
	if err != nil || !updated.LyricApprovalRequired || updated.IsAdmin {
		t.Fatalf("after approval patch: %+v %v", updated, err)
	}
	rec = rig.do(t, http.MethodGet, "/api/admin/users", nil, "")
	var list usersJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range list.Users {
		if u.ID == bob.ID {
			found = true
			if !u.LyricApprovalRequired {
				t.Fatal("user list omitted lyricApprovalRequired")
			}
		}
	}
	if !found {
		t.Fatal("bob missing from user list")
	}
	// Empty patch and self admin changes are rejected; combined patch updates both.
	if rec := rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID, bytes.NewBufferString(`{}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty patch = %d", rec.Code)
	}
	if rec := rig.do(t, http.MethodPatch, "/api/admin/users/"+rig.user.ID, bytes.NewBufferString(`{"isAdmin":false}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("self admin patch = %d", rec.Code)
	}
	rec = rig.do(t, http.MethodPatch, "/api/admin/users/"+bob.ID,
		bytes.NewBufferString(`{"isAdmin":true,"lyricApprovalRequired":false}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("combined patch = %d %s", rec.Code, rec.Body.String())
	}
	updated, _ = rig.store.UserByID(ctx, bob.ID)
	if !updated.IsAdmin || updated.LyricApprovalRequired {
		t.Fatalf("combined patch result = %+v", updated)
	}
}

func TestLyricQueueAndInstrumental(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := t.Context()
	rig.srv.lyrics = lyric.New(rig.store, rig.data, rig.srv.log)
	trackID := seedLyricTestTrack(t, rig.store)
	bob, err := rig.store.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SetUserLyricApproval(ctx, bob.ID, true); err != nil {
		t.Fatalf("set approval: %v", err)
	}
	res, err := rig.store.RequestHighPrecisionLyric(ctx, bob.ID, trackID, "")
	if err != nil {
		t.Fatalf("request high precision: %v", err)
	}
	if res.TaskID == "" {
		t.Fatalf("request did not create a task: %+v", res)
	}

	rec := rig.do(t, http.MethodGet, "/api/admin/lyrics/queue?status=waiting_approval", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("queue = %d %s", rec.Code, rec.Body.String())
	}
	var queue struct {
		Tasks []struct {
			ID             string   `json:"id"`
			TrackID        string   `json:"trackId"`
			Status         string   `json:"status"`
			RequesterCount int      `json:"requesterCount"`
			Requesters     []string `json:"requesters"`
		} `json:"tasks"`
		Counts map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, task := range queue.Tasks {
		if task.ID == res.TaskID {
			found = true
			if task.TrackID != trackID || task.Status != "waiting_approval" || task.RequesterCount < 1 {
				t.Fatalf("task view = %+v", task)
			}
		}
	}
	if !found || queue.Counts["waiting_approval"] < 1 {
		t.Fatalf("queue response = %s", rec.Body.String())
	}

	if rec := rig.do(t, http.MethodPost, "/api/admin/lyrics/queue/approve",
		bytes.NewBufferString(`{"taskId":"`+res.TaskID+`"}`), "application/json"); rec.Code != http.StatusNoContent {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body.String())
	}
	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/queue?status=queued", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("queued list = %d %s", rec.Code, rec.Body.String())
	}
	queue.Tasks = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	found = false
	for _, task := range queue.Tasks {
		if task.ID == res.TaskID && task.Status == "queued" {
			found = true
		}
	}
	if !found {
		t.Fatalf("approved task not queued: %s", rec.Body.String())
	}
	if rec := rig.do(t, http.MethodPost, "/api/admin/lyrics/queue/approve",
		bytes.NewBufferString(`{"taskId":"missing"}`), "application/json"); rec.Code != http.StatusNotFound {
		t.Fatalf("approve missing = %d %s", rec.Code, rec.Body.String())
	}
	if rec := rig.do(t, http.MethodPost, "/api/admin/lyrics/queue/reject",
		bytes.NewBufferString(`{}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("reject without id = %d", rec.Code)
	}

	// Instrumental correction persists an explicit override.
	rec = rig.do(t, http.MethodPost, "/api/admin/lyrics/instrumental",
		bytes.NewBufferString(`{"trackId":"`+trackID+`","decision":"not_instrumental"}`), "application/json")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("instrumental = %d %s", rec.Code, rec.Body.String())
	}
	override, err := rig.store.InstrumentalOverride(ctx, trackID)
	if err != nil || override != "not_instrumental" {
		t.Fatalf("override = %q, %v", override, err)
	}
	if rec := rig.do(t, http.MethodPost, "/api/admin/lyrics/instrumental",
		bytes.NewBufferString(`{"trackId":"`+trackID+`","decision":"bogus"}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid instrumental decision = %d", rec.Code)
	}

	// Issues list always returns an array and resolve validates its input.
	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/issues", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("issues = %d %s", rec.Code, rec.Body.String())
	}
	var issues struct {
		Issues []any `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &issues); err != nil || issues.Issues == nil {
		t.Fatalf("issues json = %s (%v)", rec.Body.String(), err)
	}
	if rec := rig.do(t, http.MethodPost, "/api/admin/lyrics/issues/resolve",
		bytes.NewBufferString(`{"issueId":"x","status":"bogus"}`), "application/json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid resolve = %d", rec.Code)
	}
}

func TestLyricInstrumentalApply(t *testing.T) {
	rig := newPlaylistTestRig(t)
	rig.srv.lyrics = lyric.New(rig.store, rig.data, rig.srv.log)
	trackID := seedLyricTestTrack(t, rig.store)
	ctx := t.Context()

	rec := rig.do(t, http.MethodPost, "/api/admin/lyrics/instrumental",
		bytes.NewBufferString(`{"trackId":"`+trackID+`","decision":"instrumental","apply":true}`), "application/json")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("mark instrumental = %d %s", rec.Code, rec.Body.String())
	}
	stored, err := rig.store.Lyric(ctx, trackID)
	if err != nil || stored == nil || stored.Source != lyric.SourceInstrumental || !strings.Contains(stored.Content, "纯音乐") {
		t.Fatalf("instrumental lyric = %+v, %v", stored, err)
	}
	if got, _ := rig.store.InstrumentalOverride(ctx, trackID); got != "instrumental" {
		t.Fatalf("override = %q, want instrumental", got)
	}
	rec = rig.do(t, http.MethodGet, "/api/admin/lyrics/track?id="+trackID, nil, "")
	var detail struct {
		Track struct {
			Instrumental bool   `json:"instrumental"`
			LyricSource  string `json:"lyricSource"`
		} `json:"track"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	if !detail.Track.Instrumental || detail.Track.LyricSource != lyric.SourceInstrumental || detail.Source != lyric.SourceInstrumental {
		t.Fatalf("instrumental detail = %+v", detail)
	}

	rec = rig.do(t, http.MethodPost, "/api/admin/lyrics/instrumental",
		bytes.NewBufferString(`{"trackId":"`+trackID+`","decision":"not_instrumental","apply":true}`), "application/json")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unmark instrumental = %d %s", rec.Code, rec.Body.String())
	}
	if stored, err := rig.store.Lyric(ctx, trackID); err != nil || stored != nil {
		t.Fatalf("lyric after unmark = %+v, %v", stored, err)
	}
	if got, _ := rig.store.InstrumentalOverride(ctx, trackID); got != "not_instrumental" {
		t.Fatalf("override after unmark = %q", got)
	}
}

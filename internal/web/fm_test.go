package web

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestFMWebPersonalMix(t *testing.T) {
	rig := newPlaylistTestRig(t)
	rig.srv.online = online.New(config.External{Enabled: true}, rig.data, rig.data, rig.store, nil, nil, nil, slog.Default())
	const path = "/api/admin/fm"
	rec := httptest.NewRecorder()
	rig.srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != 401 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	ctx := t.Context()
	if err := rig.store.SetUserAIRecommendation(ctx, rig.user.ID, true); err != nil {
		t.Fatal(err)
	}
	song := store.FMSong{Title: "Preview", Source: "example", Prefix: "ex", RemoteID: "abcdefghijk"}
	pt, err := rig.store.EnsurePluginTrack(ctx, "example", "ex", "abcdefghijk", song.Title, song.Artist, song.Duration)
	if err != nil {
		t.Fatal(err)
	}
	id := pt.ID
	song.ID = id
	if err := rig.store.PublishFM(ctx, rig.user.ID, store.FMMix{}, store.FMBatch{Songs: []store.FMSong{song}, Log: &store.FMLog{Response: "private-response"}}); err != nil {
		t.Fatal(err)
	}
	rec = rig.do(t, "GET", path, nil, "")
	var m store.FMMix
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &m) != nil || len(m.Batches) != 1 || m.Discover || m.Batches[0].Songs[0].ID != id || bytes.Contains(rec.Body.Bytes(), []byte(song.RemoteID)) {
		t.Fatalf("private mix: %s", rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("private-response")) {
		t.Fatal("polling leaked log")
	}
	rec = rig.do(t, "GET", path+"?log="+url.QueryEscape(m.Batches[0].Changed), nil, "")
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("private-response")) || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("log: %s", rec.Body.String())
	}
	pl, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "测试", []string{id})
	if err != nil {
		t.Fatal(err)
	}
	rec = rig.do(t, "GET", "/api/admin/playlists/"+pl.ID, nil, "")
	var detail playlistDetailView
	if json.Unmarshal(rec.Body.Bytes(), &detail) != nil || len(detail.Entries) != 1 || !detail.Entries[0].Ready || detail.Entries[0].Source != "example" {
		t.Fatalf("preview: %s", rec.Body.String())
	}
	rec = rig.do(t, "POST", path, bytes.NewBufferString(`{"star":true,"id":"unknown"}`), "application/json")
	if rec.Code != 400 {
		t.Fatalf("unlisted song: %d", rec.Code)
	}
	rec = rig.do(t, "POST", "/api/admin/player/played?id="+id, nil, "")
	if rec.Code != 204 {
		t.Fatalf("played: %d", rec.Code)
	}
	seeds, err := rig.store.FMSeeds(ctx, rig.user.ID)
	if err != nil || len(seeds) != 1 || seeds[0].Title != song.Title {
		t.Fatalf("history: %+v %v", seeds, err)
	}
}

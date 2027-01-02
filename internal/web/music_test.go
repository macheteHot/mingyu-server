package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestWebMusic(t *testing.T) {
	r := newPlaylistTestRig(t)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, path, body string, code int, dest any) {
		t.Helper()
		resp := r.do(t, method, "/api/admin/"+path, bytes.NewBufferString(body), "application/json")
		if resp.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, resp.Code, resp.Body.String())
		}
		if dest != nil {
			check(json.Unmarshal(resp.Body.Bytes(), dest))
		}
	}
	lib, err := r.store.DB().Exec(`insert into library(name,root_path,created_at) values('test','/music','')`)
	check(err)
	lid, err := lib.LastInsertId()
	check(err)
	check(r.store.UpsertArtist(ctx, store.Artist{ID: "ar-a", Name: "Alpha"}))
	check(r.store.UpsertAlbum(ctx, store.Album{ID: "al-a", ArtistID: "ar-a", Name: "Album"}))
	for _, id := range []string{"so-a", "so-b", "so-c"} {
		trackID, err := r.store.UpsertTrack(ctx, store.Track{ID: id, LibraryID: int(lid), Title: id, SortTitle: id, ArtistID: "ar-a", AlbumID: "al-a", Duration: 60, FilePath: id + ".flac", Suffix: "flac", DownloadState: "done"})
		check(err)
		check(r.store.SetTrackLocked(ctx, trackID, true))
	}
	check(r.store.RefreshAlbumStats(ctx))
	const music = "player/music?kind="
	request("PUT", music+"profile&id=ar-a", `{"name":"Beta","aliases":"别名","bio":"简介"}`, 204, nil)
	stored, err := r.store.Artist(ctx, "ar-a")
	check(err)
	if stored.Name != "Beta" || stored.SortName != "Beta" {
		t.Fatalf("renamed artist = %+v", stored)
	}
	var browse browseResponse
	request("GET", "library/browse?kind=artists&q=别名", "", 200, &browse)
	if browse.Total != 1 || browse.Artists[0].Name != "Beta" {
		t.Fatalf("alias: %+v", browse)
	}
	request("GET", "library/browse?kind=songs&quality=lossless&source=local&format=flac&sort=popular", "", 200, &browse)
	if browse.Total != 3 {
		t.Fatalf("filters: %+v", browse)
	}
	request("PUT", music+"star&id=so-a", `{"star":true}`, 200, nil)
	var state struct {
		Stars    map[string]string
		Readonly bool
	}
	request("GET", music+"state", "", 200, &state)
	if state.Readonly || state.Stars["so-a"] != "so-a" {
		t.Fatalf("state: %+v", state)
	}
	request("POST", music+"smart", `{"name":"无损","rules":"songsQuality=lossless&edit=so-a"}`, 201, nil)
	var rules []store.SmartPlaylist
	request("GET", music+"smart", "", 200, &rules)
	if len(rules) != 1 || rules[0].Rules != "songsQuality=lossless&tab=songs" {
		t.Fatal(rules)
	}
	request("POST", "player/played?id=so-a", "", 204, nil)
	for kind, n := range map[string]int{"favorites": 1, "history": 1, "frequent": 1, "unplayed": 2, "radio": 3, "new": 3} {
		var rows []playerSong
		request("GET", music+kind, "", 200, &rows)
		if len(rows) != n || rows[0].ArtistID != "ar-a" {
			t.Fatalf("%s %+v", kind, rows)
		}
	}
	var p playlistView
	request("POST", "playlists", `{"name":"测试","add":["so-a","so-b","so-a"]}`, 400, nil)
	request("POST", "playlists", `{"name":"测试","add":["so-a","so-b"]}`, 201, &p)
	path := "playlists/" + p.ID
	request("PATCH", path, `{"order":[1,0],"revision":1}`, 400, nil)
	request("PATCH", path, `{"name":"编辑","comment":"说明","revision":1,"add":["so-a","so-c"]}`, 400, nil)
	request("PATCH", path, `{"name":"编辑","comment":"说明","revision":1,"add":["so-c"]}`, 200, &p)
	if p.SongCount != 3 || p.Name != "编辑" || p.Comment != "说明" {
		t.Fatalf("edit: %+v", p)
	}
	request("PATCH", path, `{"remove":[0],"revision":1}`, 409, nil)
	request("PATCH", path, `{"remove":[0,0],"revision":2}`, 409, nil)
	request("PATCH", path, `{"comment":"","remove":[2],"revision":2}`, 200, &p)
	if p.Comment != "" || p.SongCount != 2 {
		t.Fatalf("remove: %+v", p)
	}
	request("DELETE", music+"smart&id="+rules[0].ID, "", 204, nil)
	request("PUT", music+"star&id=so-a", `{"star":false}`, 200, nil)
	request("PUT", music+"star&id=so-b", `{"star":true}`, 200, nil)
	request("POST", "player/played?id=so-b", "", 204, nil)
	request("PATCH", path, `{"add":["so-a"]}`, 200, &p)
	if p.SongCount != 3 {
		t.Fatal(p)
	}
	ann, err := r.store.Annotations(ctx, r.user.ID, "track", []string{"so-a", "so-b"})
	check(err)
	if ann["so-a"].Starred() || !ann["so-b"].Starred() || ann["so-b"].PlayCount == 0 {
		t.Fatalf("annotation after updates: %+v", ann)
	}
}

func TestWebRestoreEndpointRemoved(t *testing.T) {
	r := newPlaylistTestRig(t)
	resp := r.do(t, http.MethodPut, "/api/admin/player/music?kind=restore", nil, "application/json")
	if resp.Code != http.StatusMethodNotAllowed && resp.Code != http.StatusBadRequest {
		t.Fatalf("restore status = %d %s", resp.Code, resp.Body.String())
	}
}

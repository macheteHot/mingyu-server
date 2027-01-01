package web

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"slices"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestArtistPortraitUpload(t *testing.T) {
	rig := newPlaylistTestRig(t)
	ctx := t.Context()
	rig.srv.cfg.External.Enabled = false
	a := store.Artist{ID: "ar-test", Name: "歌手"}
	if err := rig.store.UpsertArtist(ctx, a); err != nil {
		t.Fatal(err)
	}
	var img bytes.Buffer
	if err := jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{img.Bytes(), []byte("invalid")} {
		body, contentType := jpegPart(t, "cover", "portrait.jpg", data)
		resp := rig.do(t, "PUT", "/api/admin/library/artist/cover?id=ar-test", body, contentType)
		want := 200
		if !bytes.Equal(data, img.Bytes()) {
			want = 400
		}
		if resp.Code != want {
			t.Fatalf("upload: %d %s", resp.Code, resp.Body.String())
		}
	}
	if err := rig.store.UpsertArtist(ctx, a); err != nil {
		t.Fatal(err)
	}
	saved, err := rig.store.Artist(ctx, a.ID)
	if err != nil || saved.CoverArtID != a.ID {
		t.Fatalf("artist %+v: %v", saved, err)
	}
	resp := rig.do(t, "GET", "/api/admin/library/cover?id=ar-test", nil, "")
	if !bytes.Equal(resp.Body.Bytes(), img.Bytes()) {
		t.Fatal("uploaded portrait lost")
	}
}

// TestLibraryBrowseDefaultsToRecentlyAdded checks that the albums and artists
// lists lead with the newest additions when the client sends no sort column.
func TestLibraryBrowseDefaultsToRecentlyAdded(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)

	res, err := rig.store.DB().Exec(
		`insert into library (name, root_path, created_at) values ('t', '/music', '2020-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("library: %v", err)
	}
	lib, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("library id: %v", err)
	}

	seed := []struct {
		id, artist, album, created string
	}{
		{"so-a", "Artist A", "Alpha", "2020-01-01T00:00:00Z"},
		{"so-b", "Artist B", "Beta", "2021-01-01T00:00:00Z"},
		{"so-c", "Artist C", "Gamma", "2022-01-01T00:00:00Z"},
	}
	for _, s := range seed {
		artistID := "ar-" + s.artist
		albumID := "al-" + s.album
		if err := rig.store.UpsertArtist(ctx, store.Artist{ID: artistID, Name: s.artist, SortName: s.artist}); err != nil {
			t.Fatalf("artist %s: %v", s.artist, err)
		}
		if err := rig.store.UpsertAlbum(ctx, store.Album{
			ID: albumID, Name: s.album, ArtistID: artistID, ArtistName: s.artist, CoverArtID: albumID,
		}); err != nil {
			t.Fatalf("album %s: %v", s.album, err)
		}
		if id, err := rig.store.UpsertTrack(ctx, store.Track{
			ID: s.id, LibraryID: int(lib), ArtistID: artistID, AlbumID: albumID,
			Title: s.album, SortTitle: s.album, Duration: 60, Suffix: "mp3",
			ContentType: "audio/mpeg", DownloadState: "done", FilePath: s.id + ".mp3",
		}); err != nil {
			t.Fatalf("track %s: %v", s.id, err)
		} else if err := rig.store.SetTrackLocked(ctx, id, true); err != nil {
			t.Fatalf("lock %s: %v", s.id, err)
		}
		if _, err := rig.store.DB().Exec(`update track set created_at = ? where id = ?`, s.created, s.id); err != nil {
			t.Fatalf("created_at %s: %v", s.id, err)
		}
	}
	if err := rig.store.RefreshAlbumStats(ctx); err != nil {
		t.Fatalf("album stats: %v", err)
	}
	for query, want := range map[string]int{
		"kind=artists&q=Artist%20B": 1, "kind=albums&q=Artist%20B": 0, "kind=songs&q=Artist%20B": 0,
		"kind=songs&q=so-b": 1, "kind=albums&q=beta": 1, "kind=songs&album=al-Beta": 1,
		"kind=albums&artist=ar-Artist%20B&q=absent": 0,
	} {
		resp := rig.do(t, "GET", "/api/admin/library/browse?"+query, nil, "")
		var got browseResponse
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil || got.Total != want {
			t.Fatalf("%s: %s", query, resp.Body.String())
		}
		if query == "kind=songs&album=al-Beta" && (got.Album == nil || got.Album.ArtistID != "ar-Artist B") {
			t.Fatal("album detail missing artist link")
		}
		if query == "kind=albums&artist=ar-Artist%20B&q=absent" && (got.Artist == nil || got.Artist.SongCount != 1) {
			t.Fatal("artist detail lost on empty search")
		}
	}
	queue := rig.do(t, http.MethodGet, "/api/admin/player/queue?artist=ar-Artist%20B", nil, "")
	var subset []playerSong
	if err := json.Unmarshal(queue.Body.Bytes(), &subset); err != nil || len(subset) != 1 || subset[0].ID != "so-b" {
		t.Fatalf("filtered queue: %s", queue.Body.String())
	}
	played := rig.do(t, http.MethodPost, "/api/admin/player/played?id=so-b", nil, "")
	if id, err := rig.store.PlaybackTarget(ctx, rig.user.ID); err != nil || id != "so-b" || played.Code != 204 {
		t.Fatalf("playback id %q status %d: %v", id, played.Code, err)
	}

	rec := rig.do(t, http.MethodGet, "/api/admin/library/browse?kind=albums&perPage=10", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("albums status = %d: %s", rec.Code, rec.Body.String())
	}
	var albums browseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &albums); err != nil {
		t.Fatalf("albums json: %v", err)
	}
	var albumOrder []string
	for _, a := range albums.Albums {
		albumOrder = append(albumOrder, a.ID)
	}
	if want := []string{"al-Gamma", "al-Beta", "al-Alpha"}; !slices.Equal(albumOrder, want) {
		t.Fatalf("album order = %v, want %v", albumOrder, want)
	}

	rec = rig.do(t, http.MethodGet, "/api/admin/library/browse?kind=artists&perPage=10", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("artists status = %d: %s", rec.Code, rec.Body.String())
	}
	var artists browseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &artists); err != nil {
		t.Fatalf("artists json: %v", err)
	}
	var artistOrder []string
	for _, a := range artists.Artists {
		artistOrder = append(artistOrder, a.ID)
	}
	if want := []string{"ar-Artist C", "ar-Artist B", "ar-Artist A"}; !slices.Equal(artistOrder, want) {
		t.Fatalf("artist order = %v, want %v", artistOrder, want)
	}
	// Adding tracks to an existing artist or album must not change its creation date.
	for i, s := range seed {
		created := seed[len(seed)-1-i].created
		if _, err := rig.store.DB().Exec(`update artist set created_at=? where name=?`, created, s.artist); err != nil {
			t.Fatal(err)
		}
		if _, err := rig.store.DB().Exec(`update album set created_at=? where name=?`, created, s.album); err != nil {
			t.Fatal(err)
		}
		if _, err := rig.store.DB().Exec(`update track set bit_rate=?,size=? where id=?`, 100+i, 300-i, s.id); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ query, id, created string }{
		{"artists&sort=created&order=desc", "ar-Artist A", seed[2].created},
		{"artists&sort=created&order=asc", "ar-Artist C", seed[0].created},
		{"albums&sort=created&order=desc", "al-Alpha", seed[2].created},
		{"albums&sort=created&order=asc", "al-Gamma", seed[0].created},
		{"songs&sort=created&order=desc", "so-c", seed[2].created},
		{"songs&sort=created&order=asc", "so-a", seed[0].created},
		{"artists&sort=songCount&page=2", "ar-Artist B", seed[1].created},
		{"artists&sort=albumCount&page=3", "ar-Artist C", seed[0].created},
		{"albums&sort=artist&order=desc&page=2", "al-Beta", seed[1].created},
		{"albums&sort=duration&page=2", "al-Beta", seed[1].created},
		{"songs&sort=bitRate&order=desc", "so-c", seed[2].created},
		{"songs&sort=size&order=desc", "so-a", seed[0].created},
	} {
		resp := rig.do(t, http.MethodGet, "/api/admin/library/browse?perPage=1&kind="+tc.query, nil, "")
		var got browseResponse
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %s", tc.query, resp.Body.String())
		}
		var id, created string
		switch {
		case len(got.Artists) == 1:
			id, created = got.Artists[0].ID, got.Artists[0].CreatedAt
		case len(got.Albums) == 1:
			id, created = got.Albums[0].ID, got.Albums[0].CreatedAt
		case len(got.Songs) == 1:
			id, created = got.Songs[0].ID, got.Songs[0].CreatedAt
		}
		if id != tc.id || created != tc.created {
			t.Errorf("%s: got %q %q, want %q %q", tc.query, id, created, tc.id, tc.created)
		}
	}
}

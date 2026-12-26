package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestAlbumCoverLookupAndApply(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			img.Set(x, y, color.RGBA{R: 90, G: 120, B: 200, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	coverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBuf.Bytes())
	}))
	defer coverSrv.Close()

	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "meta", Label: "Meta", Prefix: "mt",
				Capabilities: []string{plugin.CapMetadataSearch},
			})
		case "/v1/health":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/metadata/search":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []plugin.MetadataResult{{
				ID: "1", Title: "Song", Artist: "Artist", Album: "测试专辑",
				Year: 2020, CoverURL: coverSrv.URL + "/cover.png",
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer metaSrv.Close()

	rig := newPlaylistTestRig(t)
	ctx := context.Background()
	if err := rig.store.UpsertArtist(ctx, store.Artist{ID: "ar-test", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.UpsertAlbum(ctx, store.Album{ID: "al-test", Name: "测试专辑", ArtistID: "ar-test", ArtistName: "Artist", CoverArtID: "al-test", SongCount: 1}); err != nil {
		t.Fatal(err)
	}
	var libID int
	if err := rig.store.DB().QueryRowContext(ctx,
		`insert into library (name, root_path, created_at) values ('t', '/music', '2020-01-01T00:00:00Z') returning id`).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.store.UpsertTrack(ctx, store.Track{
		ID: "so-test", LibraryID: libID, ArtistID: "ar-test", AlbumID: "al-test",
		Title: "Song", FilePath: "song.wav", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SaveArtistProfile(ctx, "ar-test", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := plugin.SaveConfigs(ctx, rig.store, []plugin.Config{{
		ID: "meta", BaseURL: metaSrv.URL, Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	rig.srv.online = online.New(config.External{Enabled: true}, rig.data, t.TempDir(), rig.store, nil, nil, nil, rig.srv.log)

	rec := rig.do(t, http.MethodPost, "/api/admin/library/album/cover/search",
		bytes.NewBufferString(`{"id":"al-test"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}
	var search struct {
		OK      bool                     `json:"ok"`
		Error   string                   `json:"error"`
		Preview online.AlbumCoverPreview `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &search); err != nil {
		t.Fatal(err)
	}
	if !search.OK || search.Error != "" || len(search.Preview.Candidates) != 1 {
		t.Fatalf("search response = %s", rec.Body.String())
	}
	candPath := fmt.Sprintf("/api/admin/library/album/cover/candidate?token=%s&index=0", search.Preview.Token)
	imageRec := rig.do(t, http.MethodGet, candPath, nil, "")
	if imageRec.Code != http.StatusOK || imageRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("candidate = %d %q", imageRec.Code, imageRec.Header().Get("Content-Type"))
	}
	rec = rig.do(t, http.MethodPost, "/api/admin/library/album/cover/apply",
		bytes.NewBufferString(`{"id":"al-test","token":"`+search.Preview.Token+`","selection":0}`),
		"application/json")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if kind := rig.store.AlbumCoverKind(ctx, "al-test"); kind != store.CoverPlugin {
		t.Fatalf("cover kind = %q", kind)
	}
	if _, err := libraryfs.CoverPath(libraryfs.CoversDir(rig.data), "al-test"), error(nil); err != nil {
		t.Fatal(err)
	}
}

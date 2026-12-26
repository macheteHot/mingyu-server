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
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestArtistAvatarLookupAndApply(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			img.Set(x, y, color.RGBA{R: 180, G: 60, B: 90, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	var gotName, gotAliases string
	pluginSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/manifest":
			_ = json.NewEncoder(w).Encode(plugin.Manifest{
				APIVersion: 1, ID: "avatar", Label: "Avatar Plugin", Prefix: "av",
				Capabilities: []string{plugin.CapArtistAvatar},
			})
		case "/v1/health":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/artist/avatar":
			gotName = r.URL.Query().Get("name")
			gotAliases = r.URL.Query().Get("aliases")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer pluginSrv.Close()

	rig := newPlaylistTestRig(t)
	ctx := context.Background()
	if err := rig.store.UpsertArtist(ctx, store.Artist{ID: "ar-test", Name: "歌手", SortName: "歌手"}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SaveArtistProfile(ctx, "ar-test", "", "Alias A"); err != nil {
		t.Fatal(err)
	}
	if err := plugin.SaveConfigs(ctx, rig.store, []plugin.Config{{
		ID: "avatar", BaseURL: pluginSrv.URL, Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	rig.srv.online = online.New(config.External{Enabled: true}, rig.data, t.TempDir(), rig.store, nil, nil, nil, rig.srv.log)

	rec := rig.do(t, http.MethodPost, "/api/admin/library/artist/avatar/search",
		bytes.NewBufferString(`{"id":"ar-test"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}
	var search struct {
		OK      bool                       `json:"ok"`
		Error   string                     `json:"error"`
		Preview online.ArtistAvatarPreview `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &search); err != nil {
		t.Fatal(err)
	}
	if !search.OK || search.Error != "" || len(search.Preview.Candidates) != 1 {
		t.Fatalf("search response = %s", rec.Body.String())
	}
	if gotName != "歌手" || gotAliases != "Alias A" {
		t.Fatalf("plugin query name=%q aliases=%q", gotName, gotAliases)
	}
	cand := search.Preview.Candidates[0]
	if cand.Source != "avatar" || cand.SourceLabel != "Avatar Plugin" {
		t.Fatalf("candidate = %+v", cand)
	}

	candPath := fmt.Sprintf("/api/admin/library/artist/avatar/candidate?token=%s&index=0",
		search.Preview.Token)
	imageRec := rig.do(t, http.MethodGet, candPath, nil, "")
	if imageRec.Code != http.StatusOK || imageRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("candidate = %d %q", imageRec.Code, imageRec.Header().Get("Content-Type"))
	}
	if !bytes.HasPrefix(imageRec.Body.Bytes(), []byte{0xff, 0xd8, 0xff}) {
		t.Fatal("candidate is not JPEG")
	}

	// An out-of-range selection is rejected.
	rec = rig.do(t, http.MethodPost, "/api/admin/library/artist/avatar",
		bytes.NewBufferString(`{"id":"ar-test","token":"`+search.Preview.Token+`","selection":3}`),
		"application/json")
	if !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("bad selection = %s", rec.Body.String())
	}
	// That attempt consumed the token; search again before applying.
	rec = rig.do(t, http.MethodPost, "/api/admin/library/artist/avatar/search",
		bytes.NewBufferString(`{"id":"ar-test"}`), "application/json")
	if err := json.Unmarshal(rec.Body.Bytes(), &search); err != nil {
		t.Fatal(err)
	}
	if !search.OK {
		t.Fatalf("second search = %s", rec.Body.String())
	}
	rec = rig.do(t, http.MethodPost, "/api/admin/library/artist/avatar",
		bytes.NewBufferString(`{"id":"ar-test","token":"`+search.Preview.Token+`","selection":0}`),
		"application/json")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	saved, err := rig.store.Artist(ctx, "ar-test")
	if err != nil || saved.CoverArtID != "ar-test" {
		t.Fatalf("artist = %+v, %v", saved, err)
	}
	cover := rig.do(t, http.MethodGet, "/api/admin/library/cover?id=ar-test", nil, "")
	if cover.Code != http.StatusOK || !bytes.Equal(cover.Body.Bytes(), imageRec.Body.Bytes()) {
		t.Fatalf("stored cover = %d len=%d", cover.Code, cover.Body.Len())
	}
}

package online

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func testAvatarPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			img.Set(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type avatarFakePlugin struct {
	id, label, prefix string
	status            int
	png               []byte
	mu                sync.Mutex
	names             []string
	aliases           []string
	hits              atomic.Int64
}

func (p *avatarFakePlugin) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(plugin.Manifest{
			APIVersion: 1, ID: p.id, Label: p.label, Prefix: p.prefix,
			Capabilities: []string{plugin.CapArtistAvatar},
		})
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/v1/artist/avatar", func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		p.mu.Lock()
		p.names = append(p.names, r.URL.Query().Get("name"))
		p.aliases = append(p.aliases, r.URL.Query().Get("aliases"))
		p.mu.Unlock()
		if p.status != 0 && p.status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(p.status)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no match"}}`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(p.png)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newAvatarTestService(t *testing.T, plugins ...*avatarFakePlugin) (*Service, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var cfgs []plugin.Config
	for _, p := range plugins {
		srv := p.server(t)
		cfgs = append(cfgs, plugin.Config{ID: p.id, BaseURL: srv.URL, Enabled: true})
	}
	if len(cfgs) > 0 {
		if err := plugin.SaveConfigs(context.Background(), st, cfgs); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(config.External{Enabled: true}, dir, t.TempDir(), st, nil, nil, nil, testLogger())
	return svc, st, dir
}

func seedArtistWithTrack(t *testing.T, st *store.Store, artistID, name, aliases string) {
	t.Helper()
	ctx := context.Background()
	if err := st.UpsertArtist(ctx, store.Artist{ID: artistID, Name: name, SortName: name}); err != nil {
		t.Fatal(err)
	}
	if aliases != "" {
		if err := st.SaveArtistProfile(ctx, artistID, "", aliases); err != nil {
			t.Fatal(err)
		}
	}
	var libID int
	if err := st.DB().QueryRowContext(ctx,
		`insert into library (name, root_path, created_at) values ('t', '/music', '2020-01-01T00:00:00Z') returning id`).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertTrack(ctx, store.Track{
		ID: "so-" + artistID, LibraryID: libID, ArtistID: artistID, Title: "Song",
		FilePath: "song-" + artistID + ".mp3", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewAndApplyArtistAvatarFromAllPlugins(t *testing.T) {
	p1 := &avatarFakePlugin{id: "av1", label: "Avatar One", prefix: "av1", png: testAvatarPNG(t, 220, 40, 40)}
	p2 := &avatarFakePlugin{id: "av2", label: "Avatar Two", prefix: "av2", png: testAvatarPNG(t, 40, 80, 220)}
	svc, st, dir := newAvatarTestService(t, p1, p2)
	ctx := context.Background()
	seedArtistWithTrack(t, st, "ar-1", "周杰伦", "Jay, 周董")

	preview, err := svc.PreviewArtistAvatars(ctx, "ar-1")
	if err != nil {
		t.Fatal(err)
	}
	if preview.ArtistID != "ar-1" || preview.ArtistName != "周杰伦" || preview.Token == "" {
		t.Fatalf("preview = %+v", preview)
	}
	if len(preview.Candidates) != 2 ||
		preview.Candidates[0].Source != "av1" || preview.Candidates[0].SourceLabel != "Avatar One" ||
		preview.Candidates[1].Source != "av2" || preview.Candidates[1].SourceLabel != "Avatar Two" {
		t.Fatalf("candidates = %+v", preview.Candidates)
	}
	for _, p := range []*avatarFakePlugin{p1, p2} {
		p.mu.Lock()
		if len(p.names) != 1 || p.names[0] != "周杰伦" || p.aliases[0] != "Jay,周董" {
			t.Fatalf("%s requests name=%v aliases=%v", p.id, p.names, p.aliases)
		}
		p.mu.Unlock()
	}

	first, err := svc.ArtistAvatarCandidate(preview.Token, 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.ArtistAvatarCandidate(preview.Token, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(first, []byte{0xff, 0xd8, 0xff}) || !bytes.HasPrefix(second, []byte{0xff, 0xd8, 0xff}) {
		t.Fatal("candidates were not converted to JPEG")
	}
	if bytes.Equal(first, second) {
		t.Fatal("different plugin images produced identical JPEG bytes")
	}

	if err := svc.ApplyArtistAvatar(ctx, "ar-1", preview.Token, 1); err != nil {
		t.Fatal(err)
	}
	got, err := st.Artist(ctx, "ar-1")
	if err != nil || got.CoverArtID != "ar-1" {
		t.Fatalf("artist = %+v, %v", got, err)
	}
	saved, err := os.ReadFile(libraryfs.CoverPath(libraryfs.CoversDir(dir), "ar-1"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, second) {
		t.Fatal("saved cover does not match selected candidate")
	}
	// The preview token is consumed after writing.
	if err := svc.ApplyArtistAvatar(ctx, "ar-1", preview.Token, 0); err == nil {
		t.Fatal("expected consumed preview token to fail")
	}
}

func TestBackfillArtistCoversAndAttemptCooldown(t *testing.T) {
	okPlugin := &avatarFakePlugin{id: "av1", label: "Avatar", prefix: "av1", png: testAvatarPNG(t, 20, 160, 90)}
	svc, st, _ := newAvatarTestService(t, okPlugin)
	ctx := context.Background()
	seedArtistWithTrack(t, st, "ar-1", "Artist One", "")
	seedArtistWithTrack(t, st, "ar-2", "Artist Two", "")
	// Unscraped tracks must not enter the avatar queue.
	if filled := svc.BackfillArtistCovers(ctx, 10); filled != 0 || okPlugin.hits.Load() != 0 {
		t.Fatalf("unscraped filled = %d hits = %d, want 0/0", filled, okPlugin.hits.Load())
	}
	for _, id := range []string{"so-ar-1", "so-ar-2"} {
		if err := st.SetTrackLocked(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}

	if filled := svc.BackfillArtistCovers(ctx, 10); filled != 2 {
		t.Fatalf("filled = %d, want 2", filled)
	}
	for _, id := range []string{"ar-1", "ar-2"} {
		a, err := st.Artist(ctx, id)
		if err != nil || a.CoverArtID != id {
			t.Fatalf("%s cover = %+v, %v", id, a, err)
		}
	}

	failPlugin := &avatarFakePlugin{id: "av2", label: "Missing", prefix: "av2", status: http.StatusNotFound}
	svc2, st2, _ := newAvatarTestService(t, failPlugin)
	seedArtistWithTrack(t, st2, "ar-3", "Nobody", "")
	if err := st2.SetTrackLocked(ctx, "so-ar-3", true); err != nil {
		t.Fatal(err)
	}
	if filled := svc2.BackfillArtistCovers(ctx, 10); filled != 0 {
		t.Fatalf("filled = %d, want 0", filled)
	}
	if failPlugin.hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", failPlugin.hits.Load())
	}
	// A failed lookup is recorded and skipped on the next pass.
	if filled := svc2.BackfillArtistCovers(ctx, 10); filled != 0 {
		t.Fatalf("second filled = %d, want 0", filled)
	}
	if failPlugin.hits.Load() != 1 {
		t.Fatalf("hits after retry window = %d, want 1", failPlugin.hits.Load())
	}
}

func TestSplitArtistAliases(t *testing.T) {
	got := splitArtistAliases("Jay, 周董；jay\n其他", "周杰伦")
	if strings.Join(got, "|") != "Jay|周董|其他" {
		t.Fatalf("aliases = %v", got)
	}
	got = splitArtistAliases("周杰伦，周杰伦", "周杰伦")
	if len(got) != 0 {
		t.Fatalf("aliases duplicate name = %v", got)
	}
}

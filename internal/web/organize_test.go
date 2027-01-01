package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestAutoOrganizeStaged(t *testing.T) {
	for _, modelEnabled := range []bool{false, true} {
		label := "disabled"
		if modelEnabled {
			label = "model-failure"
		}
		t.Run(label, func(t *testing.T) {
			ctx := t.Context()
			rig := newPlaylistTestRig(t)
			s, st := rig.srv, rig.store
			root := t.TempDir()
			s.libraryPath = root
			if err := st.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: root}}); err != nil {
				t.Fatal(err)
			}
			libs, err := st.Libraries(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer endpoint.Close()
			model := ai.New(st, make([]byte, 32), slog.Default())
			if err := model.Save(ctx, modelEnabled, endpoint.URL, "test", "", false); err != nil {
				t.Fatal(err)
			}
			s.scanner = scanner.New(st, rig.data, s.log, nil)
			// Keep the metadata service independent of ffprobe in this test.
			s.online = online.New(config.External{}, rig.data, root, st, model, nil, nil, s.log)
			rel := ".incoming/ex-abc/Track [abc].m4a"
			for _, tr := range []store.Track{
				{ID: "staged", Title: "Track", FilePath: rel, OriginType: "example", OriginID: "abc", DownloadState: "done"},
				{ID: "pending", Title: "Pending", FilePath: ".incoming/ex-pending/Track.m4a", OriginType: "example", OriginID: "pending", DownloadState: "pending"},
				{ID: "local", Title: "Local", FilePath: "Loose.m4a", DownloadState: "done"},
				{ID: "filed", Title: "Filed", FilePath: "Custom/Track.m4a", OriginType: "example", OriginID: "filed", DownloadState: "done"},
			} {
				tr.LibraryID = int(libs[0].ID)
				tr.Suffix = "m4a"
				abs := filepath.Join(root, tr.FilePath)
				if err = os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(abs, []byte("audio"), 0644); err != nil {
					t.Fatal(err)
				}
				if _, err = st.UpsertTrack(ctx, tr); err != nil {
					t.Fatal(err)
				}
			}
			lyric := strings.TrimSuffix(filepath.Join(root, rel), ".m4a") + ".lrc"
			if err = os.WriteFile(lyric, []byte("lyrics"), 0644); err != nil {
				t.Fatal(err)
			}
			if err = s.organizeStaged(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}
			if s.organizer.status().Moved != 0 {
				t.Fatal("organized too early")
			}
			later := time.Now().Add(2 * time.Minute)
			if !s.scanner.BeginMove() {
				t.Fatal("cannot reserve scanner")
			}
			if s.scanner.Start(ctx) || s.scanner.StartStaged(ctx) {
				t.Fatal("scan overlapped move")
			}
			s.scanner.EndMove()
			if err = s.organizeStaged(ctx, later); err != nil {
				t.Fatal(err)
			}
			got, err := st.Track(ctx, "staged")
			if err != nil || got.FilePath == rel || got.Locked || s.organizer.status().Moved != 1 {
				t.Fatalf("after organize: %+v, %v", got, err)
			}
			if b, err := os.ReadFile(strings.TrimSuffix(filepath.Join(root, got.FilePath), ".m4a") + ".lrc"); err != nil || string(b) != "lyrics" {
				t.Fatalf("lyrics: %s %v", b, err)
			}
			for _, rel := range []string{"Loose.m4a", "Custom/Track.m4a", ".incoming/ex-pending/Track.m4a"} {
				if _, err = os.Stat(filepath.Join(root, rel)); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.organizeStaged(ctx, later); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 0 {
				t.Fatalf("model calls: %d, automatic cleanup now runs through the persistent queue", calls.Load())
			}
		})
	}
}

// Organize rewrites the file path, artist and album rows, but the track id and
// the playlist entry must survive.
func TestOrganizeKeepsTrackIDAndPlaylist(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	libDir := filepath.Join(root, "music")
	st, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SyncLibraries(ctx, []store.LibrarySpec{{Name: "Online", Path: libDir}}); err != nil {
		t.Fatalf("sync libraries: %v", err)
	}
	libs, err := st.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	user, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := st.UpsertArtist(ctx, store.Artist{ID: "ar-artist", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatalf("artist: %v", err)
	}
	if err := st.UpsertAlbum(ctx, store.Album{ID: "al-album", Name: "Album", ArtistID: "ar-artist",
		ArtistName: "Artist", CoverArtID: "al-album"}); err != nil {
		t.Fatalf("album: %v", err)
	}

	rel := ".incoming/ex-abc/Song [abc123].m4a"
	src := filepath.Join(libDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	audio := []byte("not really audio")
	if err := os.WriteFile(src, audio, 0o644); err != nil {
		t.Fatal(err)
	}

	id, err := st.UpsertTrack(ctx, store.Track{
		ID: "so-old", LibraryID: int(libs[0].ID), ArtistID: "ar-artist", AlbumID: "al-album",
		Title: "Song", SortTitle: "Song", TrackNo: 1, Duration: 60, Size: int64(len(audio)),
		Suffix: "m4a", ContentType: "audio/mp4", FilePath: rel,
		OriginType: "example", OriginID: "abc123", DownloadState: "done",
	})
	if err != nil {
		t.Fatalf("track: %v", err)
	}
	if id != "so-old" {
		t.Fatalf("track id = %q, want so-old", id)
	}
	if err := st.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if _, err := st.CreatePlaylist(ctx, user.ID, "playlist", []string{id}); err != nil {
		t.Fatalf("playlist: %v", err)
	}

	srv := &Server{store: st, libraryPath: libDir, cfg: config.Config{DataFolder: dataDir}}
	res, err := srv.runOrganize(ctx)
	if err != nil {
		t.Fatalf("organize: %v", err)
	}
	if res.Moved != 1 {
		t.Fatalf("moved = %d, want 1", res.Moved)
	}

	got, err := st.Track(ctx, "so-old")
	if err != nil {
		t.Fatalf("track after organize: %v", err)
	}
	if got.FilePath == rel {
		t.Fatal("organize did not update the file path")
	}
	if got.OriginType != "example" || got.OriginID != "abc123" {
		t.Fatalf("origin = %s/%s, want example/abc123", got.OriginType, got.OriginID)
	}

	playlists, err := st.Playlists(ctx, user.ID)
	if err != nil || len(playlists) != 1 {
		t.Fatalf("playlists = %v, %v", playlists, err)
	}
	ids, err := st.PlaylistTrackIDs(ctx, playlists[0].ID)
	if err != nil {
		t.Fatalf("playlist ids: %v", err)
	}
	if len(ids) != 1 || ids[0] != "so-old" {
		t.Fatalf("playlist ids = %v, want [so-old]", ids)
	}
}

func TestSameOrganizedPath(t *testing.T) {
	cases := []struct {
		rel, target string
		want        bool
	}{
		{"A/B/01 Song.flac", "A/B/01 Song.flac", true},
		{"A/B/01 Song (2).flac", "A/B/01 Song.flac", true},
		{"A/B/01 Song (12).flac", "A/B/01 Song.flac", true},
		{"A/B/01 Song (2) (3).flac", "A/B/01 Song (2).flac", true},
		{"A/B/01 Song (1999) (2).flac", "A/B/01 Song (1999).flac", true},
		{"A/B/01 Song (2).mp3", "A/B/01 Song.flac", false},
		{"C/B/01 Song (2).flac", "A/B/01 Song.flac", false},
		{"A/B/01 Song (2) Live.flac", "A/B/01 Song.flac", false},
		{"A/B/01 Song (x).flac", "A/B/01 Song.flac", false},
		{"A/B/01 Song.mp3", "01 Song.flac", false},
		{".incoming/ex-x/Song [x].m4a", "A/B/Song.m4a", false},
	}
	for _, c := range cases {
		if got := sameOrganizedPath(c.rel, c.target); got != c.want {
			t.Errorf("sameOrganizedPath(%q, %q) = %v, want %v", c.rel, c.target, got, c.want)
		}
	}
}

func TestOrganizeDownloadsOnlyLeavesLocalFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	libDir := filepath.Join(root, "music")
	st, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SyncLibraries(ctx, []store.LibrarySpec{{Name: "Online", Path: libDir}}); err != nil {
		t.Fatalf("sync libraries: %v", err)
	}
	libs, _ := st.Libraries(ctx)
	if err := st.UpsertArtist(ctx, store.Artist{ID: "ar-a", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatalf("artist: %v", err)
	}
	if err := st.UpsertAlbum(ctx, store.Album{ID: "al-a", Name: "Album", ArtistID: "ar-a",
		ArtistName: "Artist", CoverArtID: "al-a"}); err != nil {
		t.Fatalf("album: %v", err)
	}

	mk := func(rel string) string {
		full := filepath.Join(libDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}
	localRel := "Loose/Local.m4a"
	localPath := mk(localRel)
	dlRel := ".incoming/ex-abc/Downloaded [abc].m4a"
	mk(dlRel)

	for _, tr := range []store.Track{
		{ID: "so-local", LibraryID: int(libs[0].ID), ArtistID: "ar-a", AlbumID: "al-a",
			Title: "Local", SortTitle: "Local", TrackNo: 1, Duration: 60, Size: 5,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: localRel, DownloadState: "none"},
		{ID: "so-dl", LibraryID: int(libs[0].ID), ArtistID: "ar-a", AlbumID: "al-a",
			Title: "Downloaded", SortTitle: "Downloaded", TrackNo: 2, Duration: 60, Size: 5,
			Suffix: "m4a", ContentType: "audio/mp4", FilePath: dlRel,
			OriginType: "example", OriginID: "abc", DownloadState: "done"},
	} {
		if _, err := st.UpsertTrack(ctx, tr); err != nil {
			t.Fatalf("track %s: %v", tr.ID, err)
		}
	}

	srv := &Server{store: st, libraryPath: libDir, cfg: config.Config{DataFolder: dataDir}}
	res, err := srv.runOrganizeFiltered(ctx, true)
	if err != nil {
		t.Fatalf("organize: %v", err)
	}
	if res.Moved != 1 || res.Failed != 0 {
		t.Fatalf("result = %+v", res)
	}
	local, _ := st.Track(ctx, "so-local")
	if local.FilePath != localRel {
		t.Fatalf("local file was moved to %q", local.FilePath)
	}
	if _, err := os.Stat(localPath); err != nil {
		t.Fatalf("local file disappeared: %v", err)
	}
	dl, _ := st.Track(ctx, "so-dl")
	if dl.FilePath == dlRel {
		t.Fatal("download was not organized")
	}
	if _, err := os.Stat(filepath.Join(libDir, filepath.FromSlash(dl.FilePath))); err != nil {
		t.Fatalf("organized download missing: %v", err)
	}
}

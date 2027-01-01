package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

func testWAV(sampleRate, channels int, seconds float64) []byte {
	return testWAVWithTags(sampleRate, channels, seconds, "", "", "")
}

func testWAVWithTags(sampleRate, channels int, seconds float64, title, artist, album string) []byte {
	const bits = 16
	frames := int(float64(sampleRate) * seconds)
	dataSize := frames * channels * bits / 8

	chunk := func(id string, payload []byte) []byte {
		var b bytes.Buffer
		b.WriteString(id)
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
		b.Write(payload)
		if len(payload)%2 == 1 {
			b.WriteByte(0)
		}
		return b.Bytes()
	}
	var fmtPayload bytes.Buffer
	_ = binary.Write(&fmtPayload, binary.LittleEndian, uint16(1))
	_ = binary.Write(&fmtPayload, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&fmtPayload, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&fmtPayload, binary.LittleEndian, uint32(sampleRate*channels*bits/8))
	_ = binary.Write(&fmtPayload, binary.LittleEndian, uint16(channels*bits/8))
	_ = binary.Write(&fmtPayload, binary.LittleEndian, uint16(bits))

	wave := []byte("WAVE")
	wave = append(wave, chunk("fmt ", fmtPayload.Bytes())...)
	if title != "" || artist != "" || album != "" {
		info := []byte("INFO")
		for _, tag := range []struct{ id, value string }{
			{"INAM", title}, {"IART", artist}, {"IPRD", album},
		} {
			if tag.value == "" {
				continue
			}
			info = append(info, chunk(tag.id, append([]byte(tag.value), 0))...)
		}
		wave = append(wave, chunk("LIST", info)...)
	}
	wave = append(wave, chunk("data", make([]byte, dataSize))...)

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(wave)))
	buf.Write(wave)
	return buf.Bytes()
}

func TestLowBitrateListSettingsAndReplace(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	root := filepath.Join(rig.data, "music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: root}}); err != nil {
		t.Fatal(err)
	}
	libs, err := rig.store.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	libID := int(libs[0].ID)
	rig.srv.libraryPath = root
	rig.srv.scanner = scanner.New(rig.store, rig.data, rig.srv.log, nil)
	rig.srv.online = online.New(config.External{}, rig.data, root, rig.store, nil, nil, nil, rig.srv.log)
	rig.srv.lyrics = lyric.New(rig.store, root, rig.srv.log)
	cacheDir := filepath.Join(rig.data, "transcode")
	rig.srv.transcoder = transcode.New(cacheDir, rig.srv.log)

	for _, a := range []store.Artist{{ID: "ar-a", Name: "Artist", SortName: "Artist"}} {
		if err := rig.store.UpsertArtist(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := rig.store.UpsertAlbum(ctx, store.Album{
		ID: "al-a", Name: "Album", ArtistID: "ar-a", ArtistName: "Artist", CoverArtID: "al-a",
	}); err != nil {
		t.Fatal(err)
	}

	oldRel := "Artist/Album/01 Low.mp3"
	oldAbs := filepath.Join(root, filepath.FromSlash(oldRel))
	if err := os.MkdirAll(filepath.Dir(oldAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	oldData := []byte("old-low-audio")
	if err := os.WriteFile(oldAbs, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(oldAbs)
	if err != nil {
		t.Fatal(err)
	}
	tracks := []store.Track{
		{
			ID: "so-low", LibraryID: libID, ArtistID: "ar-a", AlbumID: "al-a",
			Title: "Low", SortTitle: "Low", TrackNo: 1, Duration: 180, Size: int64(len(oldData)),
			FileMTime: oldInfo.ModTime().UnixNano(), Suffix: "mp3", ContentType: "audio/mpeg",
			BitRate: 128, Codec: "mp3", SampleRate: 44100, Channels: 2, FilePath: oldRel,
			OriginType: "example", OriginID: "vid-low", DownloadState: "done",
		},
		{
			ID: "so-high", LibraryID: libID, ArtistID: "ar-a", AlbumID: "al-a",
			Title: "High", SortTitle: "High", Duration: 180, Suffix: "mp3",
			BitRate: 320, Codec: "mp3", FilePath: "Artist/Album/02 High.mp3",
			DownloadState: "done",
		},
		{
			ID: "so-flac", LibraryID: libID, ArtistID: "ar-a", AlbumID: "al-a",
			Title: "Lossless", SortTitle: "Lossless", Duration: 180, Suffix: "flac",
			BitRate: 200, Codec: "flac", FilePath: "Artist/Album/03 Lossless.flac",
			DownloadState: "done",
		},
		{
			ID: "so-zero", LibraryID: libID, ArtistID: "ar-a", AlbumID: "al-a",
			Title: "Unknown", SortTitle: "Unknown", Duration: 180, Suffix: "mp3",
			BitRate: 0, Codec: "mp3", FilePath: "Artist/Album/04 Unknown.mp3",
			DownloadState: "done",
		},
	}
	for _, tr := range tracks {
		if _, err := rig.store.UpsertTrack(ctx, tr); err != nil {
			t.Fatalf("track %s: %v", tr.ID, err)
		}
	}
	if err := rig.store.SetTrackLocked(ctx, "so-low", true); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SetTrackNote(ctx, "so-low", "keep-note"); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.RefreshAlbumStats(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SetStar(ctx, rig.user.ID, "track", "so-low", true); err != nil {
		t.Fatal(err)
	}
	playlist, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "mix", []string{"so-low"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := rig.store.RecordPlay(ctx, rig.user.ID, "so-low", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := rig.srv.lyrics.ApplyText(ctx, "so-low", "[00:01.00]old lyric", "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.srv.lyrics.SetUserOffset(ctx, "so-low", rig.user.ID, 250); err != nil {
		t.Fatal(err)
	}
	oldSidecar := filepath.Join(root, "Artist/Album/01 Low.lrc")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheFile := filepath.Join(cacheDir, "so-low.123.mp3.192.mp3")
	otherCache := filepath.Join(cacheDir, "so-low2.123.mp3.192.mp3")
	for _, p := range []string{cacheFile, otherCache} {
		if err := os.WriteFile(p, []byte("cache"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	list := func(t *testing.T, query string) lowBitrateList {
		t.Helper()
		rec := rig.do(t, http.MethodGet, "/api/admin/library/low-bitrate"+query, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
		}
		var out lowBitrateList
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	got := list(t, "")
	if got.Threshold != 320 || got.Total != 1 || len(got.Songs) != 1 || got.Songs[0].ID != "so-low" {
		t.Fatalf("low bitrate list = %+v", got)
	}
	if got.Songs[0].Codec != "mp3" || got.Songs[0].BitRate != 128 || got.Songs[0].FilePath != oldRel ||
		got.Songs[0].Source != "example" || got.Songs[0].OriginID != "vid-low" {
		t.Fatalf("low bitrate song = %+v", got.Songs[0])
	}
	if got := list(t, "?q=Low"); got.Total != 1 {
		t.Fatalf("matching search = %+v", got)
	}
	if got := list(t, "?q=zzz"); got.Total != 0 {
		t.Fatalf("non-matching search = %+v", got)
	}

	exportRec := rig.do(t, http.MethodGet, "/api/admin/library/low-bitrate/export", nil, "")
	if exportRec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", exportRec.Code, exportRec.Body.String())
	}
	if got := exportRec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/csv") {
		t.Fatalf("export content type = %q", got)
	}
	if !strings.HasPrefix(exportRec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("export disposition = %q", exportRec.Header().Get("Content-Disposition"))
	}
	exportBody := exportRec.Body.String()
	if !strings.HasPrefix(exportBody, "\xEF\xBB\xBF") ||
		!strings.Contains(exportBody, "id,title,artist,album\nso-low,Low,Artist,Album\n") ||
		strings.Contains(exportBody, "so-high") {
		t.Fatalf("export body = %q", exportBody)
	}
	exportRec = rig.do(t, http.MethodGet, "/api/admin/library/low-bitrate/export?q=zzz", nil, "")
	if exportRec.Code != http.StatusOK || strings.Contains(exportRec.Body.String(), "so-low") {
		t.Fatalf("filtered export = %d %q", exportRec.Code, exportRec.Body.String())
	}

	// A regular user cannot read or modify low-bitrate management.
	if _, err := rig.store.EnsureDevUser(ctx, "viewer"); err != nil {
		t.Fatal(err)
	}
	viewerRec := httptest.NewRecorder()
	rig.srv.setSession(viewerRec, "viewer")
	viewer := viewerRec.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodGet, "/api/admin/library/low-bitrate", nil)
	req.AddCookie(viewer)
	rec := httptest.NewRecorder()
	rig.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer list = %d", rec.Code)
	}

	rec = rig.do(t, http.MethodPut, "/api/admin/library/low-bitrate/settings",
		bytes.NewBufferString(`{"threshold":192}`), "application/json")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"threshold":192`)) {
		t.Fatalf("save threshold = %d %s", rec.Code, rec.Body.String())
	}
	if got := list(t, ""); got.Threshold != 192 || got.Total != 1 {
		t.Fatalf("list after threshold = %+v", got)
	}
	rec = rig.do(t, http.MethodPut, "/api/admin/library/low-bitrate/settings",
		bytes.NewBufferString(`{"threshold":10}`), "application/json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid threshold = %d", rec.Code)
	}
	rec = rig.do(t, http.MethodPut, "/api/admin/library/low-bitrate/settings",
		bytes.NewBufferString(`{"threshold":320}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore threshold = %d %s", rec.Code, rec.Body.String())
	}

	// Invalid uploads leave the old file untouched.
	body, ctype := jpegPart(t, "file", "fake.mp3", []byte("not audio"))
	rec = rig.do(t, http.MethodPost, "/api/admin/library/low-bitrate/replace?id=so-low", body, ctype)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid audio upload = %d %s", rec.Code, rec.Body.String())
	}
	body, ctype = jpegPart(t, "file", "fake.txt", []byte("text"))
	rec = rig.do(t, http.MethodPost, "/api/admin/library/low-bitrate/replace?id=so-low", body, ctype)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported upload = %d %s", rec.Code, rec.Body.String())
	}
	if data, err := os.ReadFile(oldAbs); err != nil || !bytes.Equal(data, oldData) {
		t.Fatalf("old file changed after rejected upload: %q %v", data, err)
	}

	// The uploaded file carries conflicting tags; replacement must inherit the
	// existing library artist/album/title instead of using these tags.
	wav := testWAVWithTags(44100, 2, 0.5, "Wrong Title", "Wrong Artist", "Wrong Album")
	body, ctype = jpegPart(t, "file", "higher.wav", wav)
	rec = rig.do(t, http.MethodPost, "/api/admin/library/low-bitrate/replace?id=so-low", body, ctype)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace upload = %d %s", rec.Code, rec.Body.String())
	}
	var result lowBitrateReplaceResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Song.ID != "so-low" || result.Song.Source != "example" || result.Song.OriginID != "vid-low" ||
		result.OldBitRate != 128 || result.Song.BitRate < 320 ||
		result.Song.Suffix != "wav" || result.Song.Codec != "pcm_s16le" ||
		result.Song.SampleRate != 44100 || result.Song.Channels != 2 ||
		result.Song.Size != int64(len(wav)) || result.ClearedTranscode != 1 || !result.LyricsRebuilt {
		t.Fatalf("replace result = %+v", result)
	}

	newRel := "Artist/Album/01 Low.wav"
	newAbs := filepath.Join(root, filepath.FromSlash(newRel))
	if data, err := os.ReadFile(newAbs); err != nil || !bytes.Equal(data, wav) {
		t.Fatalf("new file = %d bytes, %v", len(data), err)
	}
	if _, err := os.Stat(oldAbs); !os.IsNotExist(err) {
		t.Fatalf("old file still exists: %v", err)
	}
	if _, err := os.Stat(cacheFile); !os.IsNotExist(err) {
		t.Fatalf("transcode cache not removed: %v", err)
	}
	if _, err := os.Stat(otherCache); err != nil {
		t.Fatalf("unrelated transcode cache removed: %v", err)
	}
	storedLyric, err := rig.store.Lyric(ctx, "so-low")
	if err != nil || storedLyric == nil {
		t.Fatalf("ordinary lyric lost: %v, %v", storedLyric, err)
	}
	if storedLyric.Origin != store.LyricOriginScraped || storedLyric.Source != "lrclib" ||
		!strings.Contains(storedLyric.Content, "old lyric") || strings.Contains(storedLyric.Content, "[offset") {
		t.Fatalf("lyric after replace = %+v", storedLyric)
	}
	if offsets, err := rig.store.LyricOffsets(ctx, "so-low"); err != nil || len(offsets) != 0 {
		t.Fatalf("offsets after replace = %+v, %v", offsets, err)
	}
	if data, err := os.ReadFile(oldSidecar); err != nil || strings.Contains(string(data), "[offset") ||
		!strings.Contains(string(data), "old lyric") {
		t.Fatalf("old lyric sidecar = %q, %v", data, err)
	}

	updated, err := rig.store.Track(ctx, "so-low")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "Low" || updated.ArtistName != "Artist" || updated.AlbumName != "Album" ||
		updated.ArtistID != "ar-a" || updated.AlbumID != "al-a" {
		t.Fatalf("metadata not inherited: %+v", updated)
	}
	if updated.BitRate < 320 || updated.Suffix != "wav" || updated.FilePath != newRel ||
		updated.ContentType != "audio/wav" || updated.Duration <= 0 || updated.Duration > 2 {
		t.Fatalf("updated file info = %+v", updated)
	}
	if !updated.Locked || updated.Note != "keep-note" || updated.OriginType != "example" ||
		updated.OriginID != "vid-low" || updated.DownloadState != "done" ||
		updated.LyricState != store.LyricDone {
		t.Fatalf("track state lost: %+v", updated)
	}
	ann, err := rig.store.Annotations(ctx, rig.user.ID, "track", []string{"so-low"})
	if err != nil || !ann["so-low"].Starred() || ann["so-low"].PlayCount != 2 {
		t.Fatalf("annotation after replace = %+v, %v", ann, err)
	}
	ids, err := rig.store.PlaylistTrackIDs(ctx, playlist.ID)
	if err != nil || !slices.Equal(ids, []string{"so-low"}) {
		t.Fatalf("playlist after replace = %v, %v", ids, err)
	}
	if got := list(t, ""); got.Total != 0 || len(got.Songs) != 0 {
		t.Fatalf("replaced track still listed = %+v", got)
	}
}

func TestLowBitrateReplaceFromLibraryMergesRecords(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	root := filepath.Join(rig.data, "music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: root}}); err != nil {
		t.Fatal(err)
	}
	libs, err := rig.store.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	libID := int(libs[0].ID)
	rig.srv.libraryPath = root
	rig.srv.scanner = scanner.New(rig.store, rig.data, rig.srv.log, nil)
	rig.srv.lyrics = lyric.New(rig.store, root, rig.srv.log)
	cacheDir := filepath.Join(rig.data, "transcode")
	rig.srv.transcoder = transcode.New(cacheDir, rig.srv.log)

	if err := rig.store.UpsertArtist(ctx, store.Artist{ID: "ar-a", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.UpsertAlbum(ctx, store.Album{
		ID: "al-a", Name: "Album", ArtistID: "ar-a", ArtistName: "Artist",
	}); err != nil {
		t.Fatal(err)
	}
	oldRel := "Old/Album/01 Low.mp3"
	oldAbs := filepath.Join(root, filepath.FromSlash(oldRel))
	srcRel := "New/Album/01 High.flac"
	srcAbs := filepath.Join(root, filepath.FromSlash(srcRel))
	for _, p := range []string{oldAbs, srcAbs} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldData := []byte("old-low-audio")
	srcData := []byte("new-lossless-audio")
	if err := os.WriteFile(oldAbs, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcAbs, srcData, 0o644); err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(oldAbs)
	if err != nil {
		t.Fatal(err)
	}
	srcInfo, err := os.Stat(srcAbs)
	if err != nil {
		t.Fatal(err)
	}
	tracks := []store.Track{
		{
			ID: "so-low", LibraryID: libID, ArtistID: "ar-a", AlbumID: "al-a",
			Title: "Low", SortTitle: "Low", Duration: 180, Size: int64(len(oldData)),
			FileMTime: oldInfo.ModTime().UnixNano(), Suffix: "mp3", ContentType: "audio/mpeg",
			BitRate: 128, Codec: "mp3", FilePath: oldRel,
			OriginType: "example", OriginID: "vid-low", DownloadState: "done",
		},
		{
			ID: "so-high", LibraryID: libID, ArtistID: "ar-a", AlbumID: "al-a",
			Title: "High", SortTitle: "High", Duration: 182, Size: int64(len(srcData)),
			FileMTime: srcInfo.ModTime().UnixNano(), Suffix: "flac", ContentType: "audio/flac",
			BitRate: 900, Codec: "flac", FilePath: srcRel, DownloadState: "done",
		},
	}
	for _, tr := range tracks {
		if id, err := rig.store.UpsertTrack(ctx, tr); err != nil {
			t.Fatalf("track %s: %v", tr.ID, err)
		} else if err := rig.store.SetTrackLocked(ctx, id, true); err != nil {
			t.Fatalf("lock %s: %v", tr.ID, err)
		}
	}

	if err := rig.store.SetStar(ctx, rig.user.ID, "track", "so-low", true); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SetRating(ctx, rig.user.ID, "so-low", 4); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := rig.store.RecordPlay(ctx, rig.user.ID, "so-low", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := rig.store.RecordPlay(ctx, rig.user.ID, "so-high", time.Now()); err != nil {
		t.Fatal(err)
	}
	playlist, err := rig.store.CreatePlaylist(ctx, rig.user.ID, "mix", []string{"so-low", "so-high"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SaveQueueByIndex(ctx, rig.user.ID, []string{"so-high", "so-low"}, 1, 1200, ""); err != nil {
		t.Fatal(err)
	}
	playedAt := time.Now().UTC()
	if _, err := rig.store.RecordPlaybackEvent(ctx, rig.user.ID, "ev-old", "so-low", true, playedAt, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.store.RecordPlaybackEvent(ctx, rig.user.ID, "ev-high", "so-high", true, playedAt, 500); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.store.ReportSongIssue(ctx, "so-low", rig.user.ID, "bad audio"); err != nil {
		t.Fatal(err)
	}
	if err := rig.srv.lyrics.ApplyText(ctx, "so-low", "[00:01.00]old lyric", "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.srv.lyrics.SetUserOffset(ctx, "so-low", rig.user.ID, 250); err != nil {
		t.Fatal(err)
	}
	if err := rig.srv.lyrics.ApplyText(ctx, "so-high", "[00:02.00]new lyric", "lrclib", "2"); err != nil {
		t.Fatal(err)
	}
	oldSidecar := filepath.Join(root, "Old/Album/01 Low.lrc")
	srcSidecar := filepath.Join(root, "New/Album/01 High.lrc")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheFile := filepath.Join(cacheDir, "so-low.123.mp3.192.mp3")
	if err := os.WriteFile(cacheFile, []byte("cache"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Validation rejects unusable selections without touching either track.
	for _, body := range []string{
		`{"sourceId":""}`,
		`{"sourceId":"so-low"}`,
		`{"sourceId":"so-missing"}`,
	} {
		rec := rig.do(t, http.MethodPost, "/api/admin/library/low-bitrate/replace-from-library?id=so-low",
			bytes.NewBufferString(body), "application/json")
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("invalid merge %s = %d %s", body, rec.Code, rec.Body.String())
		}
	}

	rec := rig.do(t, http.MethodPost, "/api/admin/library/low-bitrate/replace-from-library?id=so-low",
		bytes.NewBufferString(`{"sourceId":"so-high"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("merge = %d %s", rec.Code, rec.Body.String())
	}
	var result lowBitrateMergeResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Song.ID != "so-high" || result.OldTrackID != "so-low" ||
		result.OldBitRate != 128 || result.Song.BitRate != 900 ||
		result.ClearedTranscode != 1 || result.LyricsQueued {
		t.Fatalf("merge result = %+v", result)
	}

	if _, err := rig.store.Track(ctx, "so-low"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old track still exists: %v", err)
	}
	if _, err := os.Stat(oldAbs); !os.IsNotExist(err) {
		t.Fatalf("old low-bitrate file still exists: %v", err)
	}
	if _, err := os.Stat(oldSidecar); !os.IsNotExist(err) {
		t.Fatalf("old lyric sidecar still exists: %v", err)
	}
	if _, err := os.Stat(cacheFile); !os.IsNotExist(err) {
		t.Fatalf("old transcode cache still exists: %v", err)
	}
	if data, err := os.ReadFile(srcAbs); err != nil || !bytes.Equal(data, srcData) {
		t.Fatalf("selected file changed: %q %v", data, err)
	}
	if data, err := os.ReadFile(srcSidecar); err != nil || !strings.Contains(string(data), "new lyric") ||
		strings.Contains(string(data), "old lyric") || strings.Contains(string(data), "[offset") {
		t.Fatalf("selected lyric sidecar = %q, %v", data, err)
	}
	storedLyric, err := rig.store.Lyric(ctx, "so-high")
	if err != nil || storedLyric == nil || !strings.Contains(storedLyric.Content, "new lyric") ||
		strings.Contains(storedLyric.Content, "old lyric") {
		t.Fatalf("selected lyric = %+v, %v", storedLyric, err)
	}
	if offset, err := rig.store.LyricOffsetForUser(ctx, "so-high", rig.user.ID); err != nil || offset != nil {
		t.Fatalf("old offset migrated unexpectedly: %+v, %v", offset, err)
	}

	ann, err := rig.store.Annotations(ctx, rig.user.ID, "track", []string{"so-high"})
	if err != nil || !ann["so-high"].Starred() || ann["so-high"].PlayCount != 3 || ann["so-high"].Rating != 4 {
		t.Fatalf("merged annotation = %+v, %v", ann, err)
	}
	ids, err := rig.store.PlaylistTrackIDs(ctx, playlist.ID)
	if err != nil || !slices.Equal(ids, []string{"so-high"}) {
		t.Fatalf("merged playlist = %v, %v", ids, err)
	}
	queue, err := rig.store.Queue(ctx, rig.user.ID)
	if err != nil || queue.Current != "so-high" || slices.Contains(queue.IDs, "so-low") {
		t.Fatalf("merged queue = %+v, %v", queue, err)
	}
	listened, err := rig.store.PlaybackListenedTotal(ctx, rig.user.ID, "so-high", playedAt.Add(-time.Minute), playedAt.Add(time.Minute))
	if err != nil || listened != 1500 {
		t.Fatalf("merged playback history = %d, %v", listened, err)
	}
	issues, err := rig.store.ListSongIssues(ctx, store.SongIssueOpen, 10)
	if err != nil || len(issues) != 1 || issues[0].TrackID != "so-high" {
		t.Fatalf("merged song issue = %+v, %v", issues, err)
	}
	updated, err := rig.store.Track(ctx, "so-high")
	if err != nil || updated.BitRate != 900 || updated.FilePath != srcRel {
		t.Fatalf("selected track = %+v, %v", updated, err)
	}
}

func TestLowBitrateReplaceFromLibraryDoesNotMigrateLyrics(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	root := filepath.Join(rig.data, "music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: root}}); err != nil {
		t.Fatal(err)
	}
	libs, err := rig.store.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	rig.srv.libraryPath = root
	rig.srv.scanner = scanner.New(rig.store, rig.data, rig.srv.log, nil)
	rig.srv.lyrics = lyric.New(rig.store, root, rig.srv.log)
	if err := rig.store.UpsertArtist(ctx, store.Artist{ID: "ar-a", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.UpsertAlbum(ctx, store.Album{ID: "al-a", Name: "Album", ArtistID: "ar-a", ArtistName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"Old/One.mp3", "New/One.flac"} {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := rig.store.UpsertTrack(ctx, store.Track{
		ID: "so-low", LibraryID: int(libs[0].ID), ArtistID: "ar-a", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 120, Suffix: "mp3",
		BitRate: 128, Codec: "mp3", FilePath: "Old/One.mp3", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := rig.store.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if id, err := rig.store.UpsertTrack(ctx, store.Track{
		ID: "so-high", LibraryID: int(libs[0].ID), ArtistID: "ar-a", AlbumID: "al-a",
		Title: "Song", SortTitle: "Song", Duration: 121, Suffix: "flac",
		BitRate: 900, Codec: "flac", FilePath: "New/One.flac", DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	} else if err := rig.store.SetTrackLocked(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if err := rig.srv.lyrics.ApplyText(ctx, "so-low", "[00:01.00]stale lyric", "lrclib", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.srv.lyrics.SetUserOffset(ctx, "so-low", rig.user.ID, 300); err != nil {
		t.Fatal(err)
	}

	rec := rig.do(t, http.MethodPost, "/api/admin/library/low-bitrate/replace-from-library?id=so-low",
		bytes.NewBufferString(`{"sourceId":"so-high"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("merge = %d %s", rec.Code, rec.Body.String())
	}
	var result lowBitrateMergeResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.LyricsQueued {
		t.Fatalf("merge result = %+v, want lyric re-match queued", result)
	}
	stored, err := rig.store.Lyric(ctx, "so-high")
	if err != nil || stored != nil {
		t.Fatalf("old lyric migrated to selected track: %+v, %v", stored, err)
	}
	if offset, err := rig.store.LyricOffsetForUser(ctx, "so-high", rig.user.ID); err != nil || offset != nil {
		t.Fatalf("old offset migrated to selected track: %+v, %v", offset, err)
	}
	updated, err := rig.store.Track(ctx, "so-high")
	if err != nil || updated.LyricState != store.LyricPending {
		t.Fatalf("selected track lyric state = %+v, %v", updated, err)
	}
}

func TestLowBitrateDeleteTrackClearsFileAndCache(t *testing.T) {
	ctx := context.Background()
	rig := newPlaylistTestRig(t)
	root := filepath.Join(rig.data, "music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.SyncLibraries(ctx, []store.LibrarySpec{{Name: "music", Path: root}}); err != nil {
		t.Fatal(err)
	}
	libs, err := rig.store.Libraries(ctx)
	if err != nil || len(libs) != 1 {
		t.Fatalf("libraries = %v, %v", libs, err)
	}
	rig.srv.libraryPath = root
	cacheDir := filepath.Join(rig.data, "transcode")
	rig.srv.transcoder = transcode.New(cacheDir, rig.srv.log)
	if err := rig.store.UpsertArtist(ctx, store.Artist{ID: "ar-a", Name: "Artist", SortName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	if err := rig.store.UpsertAlbum(ctx, store.Album{ID: "al-a", Name: "Album", ArtistID: "ar-a", ArtistName: "Artist"}); err != nil {
		t.Fatal(err)
	}
	rel := "Artist/Album/Delete Me.mp3"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("low"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.store.UpsertTrack(ctx, store.Track{
		ID: "so-del", LibraryID: int(libs[0].ID), ArtistID: "ar-a", AlbumID: "al-a",
		Title: "Delete Me", SortTitle: "Delete Me", Duration: 120, Suffix: "mp3",
		BitRate: 128, Codec: "mp3", FilePath: rel, DownloadState: "done",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheFile := filepath.Join(cacheDir, "so-del.1.mp3.192.mp3")
	if err := os.WriteFile(cacheFile, []byte("cache"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := rig.do(t, http.MethodDelete, "/api/admin/library/track?id=so-del", nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := rig.store.Track(ctx, "so-del"); err == nil {
		t.Fatal("deleted track is still in the library")
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("deleted audio file still exists: %v", err)
	}
	if _, err := os.Stat(cacheFile); !os.IsNotExist(err) {
		t.Fatalf("deleted track transcode cache still exists: %v", err)
	}
}

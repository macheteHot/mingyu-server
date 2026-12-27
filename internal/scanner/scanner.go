// Package scanner indexes the download folder into the database.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type Scanner struct {
	store     *store.Store
	log       *slog.Logger
	coversDir string
	lyrics    *lyric.Service
	onChange  func()

	mu        sync.Mutex
	scanning  bool
	moving    bool
	lastCount int
	lastScan  time.Time
	lastError string
}

func New(st *store.Store, dataDir string, log *slog.Logger, lyrics *lyric.Service) *Scanner {
	return &Scanner{
		store:     st,
		log:       log,
		coversDir: libraryfs.CoversDir(dataDir),
		lyrics:    lyrics,
	}
}

type Status struct {
	Scanning  bool
	Count     int
	LastScan  time.Time
	LastError string
}

// SetOnLibraryChange registers a callback used by the core to wake the
// metadata cleanup and artist portrait queues after new tracks are indexed.
func (s *Scanner) SetOnLibraryChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

func (s *Scanner) notifyChange() {
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Scanner) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Scanning: s.scanning, Count: s.lastCount, LastScan: s.lastScan, LastError: s.lastError}
}

// BeginMove prevents a scan from indexing both sides of an in-progress move.
func (s *Scanner) BeginMove() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanning || s.moving {
		return false
	}
	s.moving = true
	return true
}

func (s *Scanner) EndMove() { s.mu.Lock(); s.moving = false; s.mu.Unlock() }

// Start launches a scan in the background. It returns false when one is
// already running.
func (s *Scanner) Start(ctx context.Context) bool {
	s.mu.Lock()
	if s.scanning || s.moving {
		s.mu.Unlock()
		return false
	}
	s.scanning = true
	s.mu.Unlock()

	go func() {
		count, err := s.Run(ctx)
		s.mu.Lock()
		s.scanning = false
		s.lastCount = count
		s.lastScan = time.Now()
		if err != nil {
			s.lastError = err.Error()
		} else {
			s.lastError = ""
		}
		s.mu.Unlock()
		s.notifyChange()
	}()
	return true
}

// Run performs one scan synchronously and returns the number of visible tracks.
func (s *Scanner) Run(ctx context.Context) (int, error) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return 0, errors.New("ffprobe not found in PATH")
	}

	libs, err := s.store.Libraries(ctx)
	if err != nil {
		return 0, err
	}
	if len(libs) == 0 {
		return 0, errors.New("no library configured")
	}
	lib := libs[0]

	var scanned, unchanged, failed int
	seen := map[string]bool{}
	albumFiles := map[string]string{} // albumID -> first file, for cover lookup
	var newTracks []store.Track

	err = filepath.WalkDir(lib.RootPath, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			// Staged downloads are indexed explicitly by the downloader.
			if d.Name() == libraryfs.IncomingDir {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		ct, ok := media.AudioContentType(ext)
		if !ok || strings.HasSuffix(path, ".tmp") {
			return nil
		}

		rel, relErr := filepath.Rel(lib.RootPath, path)
		if relErr != nil {
			rel = path
		}

		// Unchanged files (same size and mtime) skip ffprobe entirely.
		info, statErr := os.Stat(path)
		if statErr != nil {
			failed++
			s.log.Warn("stat file", "file", rel, "err", statErr)
			return nil
		}
		st, stErr := s.store.TrackStateByPath(ctx, lib.ID, rel)
		if stErr == nil && st.Size == info.Size() && st.FileMTime == info.ModTime().UnixNano() &&
			!stateNeedsReprobe(st) {
			// The row is already present in the normal case. Writing the same
			// missing=0 value for every unchanged file made a no-op restart
			// scan do 14k updates and take minutes; only touch the row when a
			// previously missing file reappeared.
			if st.Missing {
				if err := s.store.MarkPresent(ctx, st.ID); err != nil {
					failed++
					s.log.Warn("mark present", "file", rel, "err", err)
					return nil
				}
			}
			s.syncLyric(ctx, st.ID, path, st.LyricSource)
			seen[st.ID] = true
			albumFiles[st.AlbumID] = path
			unchanged++
			return nil
		}

		track, embedded, err := s.buildTrack(ctx, lib, path, rel, ext, ct)
		if err != nil {
			failed++
			s.log.Warn("skipping track", "file", rel, "err", err)
			return nil
		}
		// The organizer moves files but keeps their row ids, so the id derived
		// from the new path can differ from the row that still owns this path.
		if stErr == nil {
			track.ID = st.ID
		}
		id, saveErr := s.store.UpsertTrack(ctx, track)
		if saveErr != nil {
			failed++
			s.log.Warn("saving track", "file", rel, "err", saveErr)
			return nil
		}
		// The origin unique index may have kept an older id for this source id.
		track.ID = id
		if stErr == nil {
			s.requeueLyricIfMetadataChanged(ctx, st, track, id)
		}
		s.syncLyric(ctx, id, path, "")
		s.importEmbedded(ctx, id, embedded)
		seen[id] = true
		albumFiles[track.AlbumID] = path
		newTracks = append(newTracks, track)
		scanned++
		return nil
	})
	if err != nil {
		return 0, err
	}

	candidates, err := s.store.AllCandidates(ctx, lib.ID)
	if err != nil {
		return 0, err
	}
	unseen := make([]store.TrackCandidate, 0, len(candidates))
	for _, c := range candidates {
		if !seen[c.ID] {
			unseen = append(unseen, c)
		}
	}
	moved, used := s.reconcileMoves(ctx, newTracks, unseen)
	missingIDs := make([]string, 0, len(unseen))
	for _, c := range unseen {
		if !used[c.ID] {
			missingIDs = append(missingIDs, c.ID)
		}
	}
	if err := s.store.MarkMissing(ctx, missingIDs); err != nil {
		return 0, err
	}

	if err := s.store.RefreshAlbumStats(ctx); err != nil {
		return 0, err
	}
	s.ensureCovers(ctx, albumFiles)

	count, err := s.store.TrackCount(ctx)
	if err != nil {
		return 0, err
	}
	s.log.Info("scan finished", "library", lib.Name, "scanned", scanned,
		"unchanged", unchanged, "moved", moved, "skipped", failed, "visible", count)
	s.notifyChange()
	return count, nil
}

// ---------------------------------------------------------------------------
// metadata
// ---------------------------------------------------------------------------

// BackfillCodecs records the audio codec for containers that can hold more
// than one (an m4a may be AAC or ALAC, which decides whether it can be played
// as-is). It runs once per start; afterwards no row is left without a codec.
func (s *Scanner) BackfillCodecs(ctx context.Context) {
	libs, err := s.store.Libraries(ctx)
	if err != nil || len(libs) == 0 {
		return
	}
	byID := make(map[int]store.Library, len(libs))
	for _, lib := range libs {
		byID[lib.ID] = lib
	}
	total := 0
	for {
		if ctx.Err() != nil {
			return
		}
		tracks, err := s.store.TracksWithoutCodec(ctx, 50)
		if err != nil || len(tracks) == 0 {
			break
		}
		for _, t := range tracks {
			lib, ok := byID[t.LibraryID]
			if !ok {
				continue
			}
			path := filepath.Join(lib.RootPath, filepath.FromSlash(t.FilePath))
			codec := "unknown"
			if probe, probeErr := probeFile(ctx, path); probeErr == nil {
				for _, st := range probe.Streams {
					if st.CodecType == "audio" {
						if st.CodecName != "" {
							codec = strings.ToLower(st.CodecName)
						}
						break
					}
				}
			}
			if err := s.store.SetTrackCodec(ctx, t.ID, codec); err != nil {
				return
			}
			total++
		}
	}
	if total > 0 {
		s.log.Info("codecs backfilled", "tracks", total)
	}
}

// RepairDuplicateAlbums re-indexes tracks whose album name is shared by more
// than one album row. A collaboration credit used to become the album artist,
// so "周慧敏;林隆璇" forked 起承轉結 into one album per partner; the album id now
// comes from the album_artist tag. Re-probing only these tracks keeps the pass
// short, and the same path still owns the row id.
func (s *Scanner) RepairDuplicateAlbums(ctx context.Context) {
	tracks, err := s.store.TracksInDuplicateAlbums(ctx)
	if err != nil || len(tracks) == 0 {
		return
	}
	libs, err := s.store.Libraries(ctx)
	if err != nil || len(libs) == 0 {
		return
	}
	byID := make(map[int]store.Library, len(libs))
	for _, lib := range libs {
		byID[lib.ID] = lib
	}
	repaired := 0
	for _, t := range tracks {
		if ctx.Err() != nil || t.FilePath == "" {
			return
		}
		lib, ok := byID[t.LibraryID]
		if !ok {
			continue
		}
		path := filepath.Join(lib.RootPath, filepath.FromSlash(t.FilePath))
		ext := strings.ToLower(filepath.Ext(path))
		track, _, err := s.buildTrack(ctx, lib, path, t.FilePath, ext, t.ContentType)
		if err != nil {
			continue
		}
		track.ID = t.ID
		if _, err := s.store.UpsertTrack(ctx, track); err != nil {
			continue
		}
		repaired++
	}
	if repaired == 0 {
		return
	}
	_ = s.store.RefreshAlbumStats(ctx)
	_ = s.store.PruneEmptyAlbums(ctx)
	_ = s.store.PruneOrphanArtists(ctx)
	s.log.Info("albums repaired", "tracks", repaired)
}

// requeueLyricIfMetadataChanged puts a missing/failed lookup back in the queue
// when the track was re-probed with different names: the old search used bad
// metadata.
func (s *Scanner) requeueLyricIfMetadataChanged(ctx context.Context, st *store.TrackState, track store.Track, id string) {
	if st == nil || (st.LyricState != store.LyricMissing && st.LyricState != store.LyricFailed) {
		return
	}
	if st.Title == track.Title && st.ArtistName == track.ArtistName && st.AlbumName == track.AlbumName {
		return
	}
	if err := s.store.SetLyricState(ctx, id, store.LyricNone, ""); err != nil {
		s.log.Warn("requeue lyrics after metadata repair", "id", id, "err", err)
	}
}

// importEmbedded stores lyrics carried in the file's own tags, when the track
// does not have lyrics yet.
func (s *Scanner) importEmbedded(ctx context.Context, id, text string) {
	if s.lyrics == nil || strings.TrimSpace(text) == "" {
		return
	}
	if err := s.lyrics.ImportEmbedded(ctx, id, text); err != nil {
		s.log.Warn("import embedded lyrics", "id", id, "err", err)
	}
}

// syncLyric keeps the lyric cache in step with the ".lrc" next to the audio.
// The sidecar wins: a user-edited file replaces the cached copy. A missing
// sidecar only clears the cache when the lyrics originally came from a file,
// so provider results survive the organizer moving files around.
func (s *Scanner) syncLyric(ctx context.Context, trackID, audioPath, source string) {
	if s.lyrics == nil || trackID == "" {
		return
	}
	found, err := s.lyrics.ImportSidecar(ctx, trackID, audioPath)
	if err != nil {
		s.log.Warn("lyric sidecar", "file", audioPath, "err", err)
		return
	}
	if !found && source == lyric.SourceFile {
		if err := s.lyrics.ForgetSidecar(ctx, trackID); err != nil {
			s.log.Warn("forget lyric sidecar", "file", audioPath, "err", err)
		}
	}
}

// IndexFile indexes one finished file directly. It is used for a staged
// download: the normal scan skips .incoming, but the track must be in the
// library immediately.
func (s *Scanner) IndexFile(ctx context.Context, lib store.Library, path, rel, ext, contentType string) (store.Track, error) {
	return s.IndexFileOrigin(ctx, lib, path, rel, ext, contentType, "", "")
}

// IndexFileOrigin is IndexFile with an explicit origin. A downloaded generic
// URL may use a hashed filename token, so the caller must pass the real source
// id instead of relying on OriginFromName.
func (s *Scanner) IndexFileOrigin(ctx context.Context, lib store.Library, path, rel, ext, contentType, originType, originID string) (store.Track, error) {
	t, embedded, err := s.buildTrack(ctx, lib, path, rel, ext, contentType)
	if err != nil {
		return store.Track{}, err
	}
	if originType != "" {
		t.OriginType = originType
		t.OriginID = originID
	}
	if st, err := s.store.TrackStateByPath(ctx, lib.ID, rel); err == nil {
		t.ID = st.ID
	}
	id, err := s.store.UpsertTrack(ctx, t)
	if err != nil {
		return store.Track{}, err
	}
	// Keep the id that already owned this origin, even if the path changed.
	t.ID = id
	s.syncLyric(ctx, id, path, "")
	s.importEmbedded(ctx, id, embedded)
	if err := s.store.RefreshAlbumStats(ctx); err != nil {
		s.log.Warn("refresh album stats", "err", err)
	}
	s.ensureCovers(ctx, map[string]string{t.AlbumID: path})
	if fresh, err := s.store.Track(ctx, id); err == nil {
		t = *fresh
	}
	s.notifyChange()
	return t, nil
}

// reconcileMoves keeps the old row when a local file was renamed or moved.
// Downloaded tracks already have a stable row via the origin unique index;
// local tracks are matched by size, duration and tag identity.
func (s *Scanner) reconcileMoves(ctx context.Context, newTracks []store.Track, missing []store.TrackCandidate) (int, map[string]bool) {
	used := map[string]bool{}
	if len(newTracks) == 0 || len(missing) == 0 {
		return 0, used
	}

	type exactKey struct {
		size   int64
		dur    int
		suffix string
	}
	exact := map[exactKey][]store.TrackCandidate{}
	meta := map[string][]store.TrackCandidate{}
	for _, m := range missing {
		k := exactKey{m.Size, int(math.Round(m.Duration)), m.Suffix}
		exact[k] = append(exact[k], m)
		mk := fmt.Sprintf("%d|%s|%s", int(math.Round(m.Duration)), m.Title, m.ArtistID)
		meta[mk] = append(meta[mk], m)
	}

	moved := 0
	for _, nt := range newTracks {
		ek := exactKey{nt.Size, int(math.Round(nt.Duration)), nt.Suffix}
		var candidates []store.TrackCandidate
		for _, c := range exact[ek] {
			if !used[c.ID] && originCompatible(c, nt) {
				candidates = append(candidates, c)
			}
		}
		if len(candidates) != 1 {
			mk := fmt.Sprintf("%d|%s|%s", int(math.Round(nt.Duration)), nt.Title, nt.ArtistID)
			candidates = candidates[:0]
			for _, c := range meta[mk] {
				if !used[c.ID] && originCompatible(c, nt) {
					candidates = append(candidates, c)
				}
			}
		}
		if len(candidates) != 1 {
			continue
		}
		old := candidates[0]
		if err := s.store.ReplaceMovedTrack(ctx, old.ID, nt); err != nil {
			s.log.Warn("reconcile moved track", "old", old.ID, "new", nt.ID, "err", err)
			continue
		}
		used[old.ID] = true
		moved++
		s.log.Info("track moved", "id", old.ID, "file", nt.FilePath)
	}
	return moved, used
}

func originCompatible(c store.TrackCandidate, t store.Track) bool {
	if c.OriginType == t.OriginType && c.OriginID == t.OriginID {
		return true
	}
	// The organizer's final name drops the [id] suffix, so a re-scan of an
	// already-organized download can no longer recover its origin. Keep the
	// old row in that direction; never attach a sourced file to a local row.
	return c.OriginType != "" && t.OriginType == ""
}

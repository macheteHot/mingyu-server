package scanner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/media"
)

// StartStaged indexes the download staging area only. It is used by the daily
// job: new songs are already indexed by the downloader, so scanning the whole
// formal library every night is unnecessary.
func (s *Scanner) StartStaged(ctx context.Context) bool {
	s.mu.Lock()
	if s.scanning || s.moving {
		s.mu.Unlock()
		return false
	}
	s.scanning = true
	s.mu.Unlock()

	go func() {
		count, err := s.RunStaged(ctx)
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

// RunStaged walks .incoming and indexes any file the downloader has not
// indexed yet (for example after a crash).
func (s *Scanner) RunStaged(ctx context.Context) (int, error) {
	libs, err := s.store.Libraries(ctx)
	if err != nil {
		return 0, err
	}
	if len(libs) == 0 {
		return 0, nil
	}
	lib := libs[0]
	root := filepath.Join(lib.RootPath, libraryfs.IncomingDir)
	if _, err := os.Stat(root); err != nil {
		return 0, nil
	}

	var scanned, unchanged, failed int
	albumFiles := map[string]string{}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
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
		info, statErr := os.Stat(path)
		if statErr != nil {
			failed++
			return nil
		}
		st, stErr := s.store.TrackStateByPath(ctx, lib.ID, rel)
		if stErr == nil && st.Size == info.Size() && st.FileMTime == info.ModTime().UnixNano() &&
			!stateNeedsReprobe(st) {
			_ = s.store.MarkPresent(ctx, st.ID)
			s.syncLyric(ctx, st.ID, path, st.LyricSource)
			albumFiles[st.AlbumID] = path
			unchanged++
			return nil
		}
		track, embedded, err := s.buildTrack(ctx, lib, path, rel, ext, ct)
		if err != nil {
			failed++
			s.log.Warn("staged: skipping track", "file", rel, "err", err)
			return nil
		}
		if stErr == nil {
			track.ID = st.ID
		}
		id, saveErr := s.store.UpsertTrack(ctx, track)
		if saveErr != nil {
			failed++
			s.log.Warn("staged: saving track", "file", rel, "err", saveErr)
			return nil
		}
		track.ID = id
		if stErr == nil {
			s.requeueLyricIfMetadataChanged(ctx, st, track, id)
		}
		s.syncLyric(ctx, id, path, "")
		s.importEmbedded(ctx, id, embedded)
		albumFiles[track.AlbumID] = path
		scanned++
		return nil
	})
	if err != nil {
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
	s.log.Info("staged scan finished", "scanned", scanned, "unchanged", unchanged,
		"skipped", failed, "visible", count)
	s.notifyChange()
	return count, nil
}

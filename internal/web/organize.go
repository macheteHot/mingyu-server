package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/disk"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type organizeResult struct {
	Moved   int `json:"moved"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
}

// organizeStatus is what the admin page sees while and after a run.
type organizeStatus struct {
	Running   bool   `json:"running"`
	Moved     int    `json:"moved"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
	LastRun   string `json:"lastRun,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

// organizer tracks the background library rewrite. Moving thousands of files
// outlives a browser tab, so the request only starts the job.
type organizer struct {
	mu      sync.Mutex
	running bool
	last    organizeResult
	lastAt  time.Time
	lastErr string
}

func (o *organizer) status() organizeStatus {
	o.mu.Lock()
	defer o.mu.Unlock()
	st := organizeStatus{
		Running: o.running,
		Moved:   o.last.Moved,
		Skipped: o.last.Skipped,
		Failed:  o.last.Failed,
	}
	if !o.lastAt.IsZero() {
		st.LastRun = o.lastAt.UTC().Format(time.RFC3339)
	}
	st.LastError = o.lastErr
	return st
}

// handleLibraryOrganize rewrites the library into
//
//	<Artist>/<Album>/<NN> <Title>.<ext>
//
// with a cover.jpg per album, matching the existing /data/music layout. Files
// are moved; the track id stays the same so playlists and annotations survive.
// The job runs in the background so closing the page cannot abandon it halfway.
func (s *Server) handleLibraryOrganize(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.scanner.Status().Scanning || (s.online != nil && s.online.CleanStatus(r.Context()).Running) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "扫描或刮削进行中,稍后再整理"})
		return
	}
	if !s.startOrganizeFor(false) {
		writeJSON(w, http.StatusOK, s.organizer.status())
		return
	}
	writeJSON(w, http.StatusAccepted, s.organizer.status())
}

// startOrganizeFor launches the rewrite. downloadsOnly restricts it to tracks
// that came from a plugin source, which is what the post-cleanup hook uses;
// the manual button still rewrites everything. It returns false when a run is
// already in flight.
func (s *Server) startOrganizeFor(downloadsOnly bool) bool {
	if !s.organizer.begin() {
		return false
	}

	go func() {
		started := time.Now()
		s.log.Info("organize started", "downloadsOnly", downloadsOnly)
		res, err := s.runOrganizeFiltered(context.Background(), downloadsOnly)
		s.organizer.finish(res, err)
		if err != nil {
			s.log.Warn("organize failed", "moved", res.Moved, "skipped", res.Skipped,
				"failed", res.Failed, "elapsed", time.Since(started).Round(time.Millisecond), "err", err)
			return
		}
		s.log.Info("organize finished", "moved", res.Moved, "skipped", res.Skipped,
			"failed", res.Failed, "elapsed", time.Since(started).Round(time.Millisecond))
	}()
	return true
}

func (o *organizer) begin() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.running {
		return false
	}
	o.running = true
	return true
}

func (o *organizer) finish(res organizeResult, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.running = false
	o.last = res
	o.lastAt = time.Now()
	o.lastErr = ""
	if err != nil {
		o.lastErr = err.Error()
	}
}

// RunAutoOrganize drains completed downloads, including those left by a
// restart. The staging path is the durable queue; busy passes can retry.
func (s *Server) RunAutoOrganize(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := s.organizeStaged(ctx, now); err != nil && ctx.Err() == nil {
				s.log.Warn("auto organize failed", "err", err)
			}
		}
	}
}

func (s *Server) organizeStaged(ctx context.Context, now time.Time) error {
	if s.scanner.Status().Scanning || s.organizer.status().Running {
		return nil
	}
	tracks, err := s.store.StagedDownloads(ctx, now.Add(-time.Minute).UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	ready := tracks[:0]
	var ids []string
	for _, t := range tracks {
		if s.online.DownloadActive(t) {
			continue
		}
		ready = append(ready, t)
		ids = append(ids, t.ID)
	}
	if len(ready) == 0 {
		return nil
	}
	if !s.organizer.begin() {
		return nil
	}
	var res organizeResult
	defer func() { s.organizer.finish(res, err) }()
	err = s.online.PrepareDownloads(ctx, ready, func() error {
		if !s.scanner.BeginMove() {
			return nil
		}
		defer s.scanner.EndMove()
		// Re-read cleaned names and paths, excluding new arrivals and files
		// already moved while the model was working.
		fresh, err := s.store.TracksByIDs(ctx, ids)
		if err != nil {
			return err
		}
		var batch []store.Track
		for _, old := range ready {
			if t, ok := fresh[old.ID]; ok && !t.Missing && t.FilePath == old.FilePath {
				batch = append(batch, t)
			}
		}
		res, err = s.organizeTracks(ctx, batch, true)
		s.log.Info("auto organize finished", "moved", res.Moved, "failed", res.Failed, "skipped", res.Skipped)
		return err
	})
	return err
}

// StartOrganizeDownloads is wired to the cleanup hook. Cleanup starts a
// rescan before it returns and the organize step must see the cleaned
// artist/album names, so wait for the scanner to go idle first.
func (s *Server) StartOrganizeDownloads() {
	go func() {
		for i := 0; i < 150; i++ {
			if s.scanner == nil || !s.scanner.Status().Scanning {
				if s.startOrganizeFor(true) {
					return
				}
			}
			time.Sleep(2 * time.Second)
		}
		s.log.Warn("auto organize skipped, scanner or organizer still busy")
	}()
}

func (s *Server) runOrganize(ctx context.Context) (organizeResult, error) {
	return s.runOrganizeFiltered(ctx, false)
}

func (s *Server) runOrganizeFiltered(ctx context.Context, downloadsOnly bool) (organizeResult, error) {
	if s.scanner != nil {
		if !s.scanner.BeginMove() {
			return organizeResult{}, errors.New("扫描进行中,稍后再整理")
		}
		defer s.scanner.EndMove()
	}
	query := s.store.AllTracks
	if downloadsOnly {
		query = s.store.DownloadedTracks
	}
	tracks, err := query(ctx)
	if err != nil {
		return organizeResult{}, err
	}
	return s.organizeTracks(ctx, tracks, downloadsOnly)
}

func (s *Server) organizeTracks(ctx context.Context, tracks []store.Track, downloadsOnly bool) (organizeResult, error) {
	res := organizeResult{}
	coversDir := libraryfs.CoversDir(s.cfg.AppDataPath())
	// The folder is named after the album artist, so a collaboration or a
	// compilation does not scatter one album over several folders.
	albumArtists := map[string]string{}
	for _, t := range tracks {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if (downloadsOnly && (t.OriginType == "" || t.DownloadState != "done")) || (s.online != nil && t.OriginType != "" && s.online.DownloadActive(t)) {
			res.Skipped++
			continue
		}
		artistName := t.ArtistName
		if cached, ok := albumArtists[t.AlbumID]; ok {
			artistName = cached
		} else if al, err := s.store.Album(ctx, t.AlbumID); err == nil && al.ArtistName != "" {
			artistName = al.ArtistName
			albumArtists[t.AlbumID] = artistName
		}
		targetRel := libraryfs.OrganizePath(libraryfs.TrackPath{
			Artist: artistName, Album: t.AlbumName, Title: t.Title,
			TrackNo: t.TrackNo, DiscNo: t.DiscNo, Suffix: t.Suffix, FilePath: t.FilePath,
		})
		if targetRel == "" || sameOrganizedPath(filepath.ToSlash(t.FilePath), targetRel) {
			res.Skipped++
			continue
		}

		src := filepath.Join(s.libraryPath, filepath.FromSlash(t.FilePath))
		dst := filepath.Join(s.libraryPath, filepath.FromSlash(targetRel))
		if _, err := os.Stat(src); err != nil {
			// A previous run may have moved the file and then failed to update
			// the row (for example when the process restarted). Adopt the
			// target when it holds the same file instead of leaving it staged.
			if info, statErr := os.Stat(dst); statErr == nil && t.Size > 0 && info.Size() == t.Size {
				if err := s.store.UpdateTrackPath(ctx, t.ID, targetRel, info.ModTime().UnixNano()); err != nil {
					s.log.Warn("organize: adopt moved file", "id", t.ID, "file", targetRel, "err", err)
					res.Failed++
					continue
				}
				res.Moved++
				continue
			}
			s.log.Warn("organize: source missing", "id", t.ID, "file", t.FilePath)
			res.Failed++
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			dst = libraryfs.UniquePath(dst)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			s.log.Warn("organize: mkdir", "dir", filepath.Dir(dst), "err", err)
			res.Failed++
			continue
		}
		if err := disk.MoveFile(src, dst); err != nil {
			s.log.Warn("organize: move", "from", t.FilePath, "to", dst, "err", err)
			res.Failed++
			continue
		}

		// Lyric sidecars belong to the audio file, so they move with it. LRC,
		// TTML and YAML all keep their extension.
		for _, sidecar := range libraryfs.SidecarLyricPaths(src) {
			if _, err := os.Stat(sidecar); err != nil {
				continue
			}
			target := strings.TrimSuffix(dst, filepath.Ext(dst)) + filepath.Ext(sidecar)
			if err := disk.MoveFile(sidecar, target); err != nil {
				s.log.Warn("organize: move lyrics", "from", sidecar, "err", err)
			}
		}

		libraryfs.RemoveSidecars(src)
		// A placeholder is not artwork; copying it into the album folder makes
		// the gradient look like a real cover.
		if s.store.AlbumCoverKind(ctx, t.AlbumID) != store.CoverPlaceholder {
			libraryfs.CopyCover(coversDir, t.AlbumID, filepath.Dir(dst))
		}

		rel, err := filepath.Rel(s.libraryPath, dst)
		if err != nil {
			rel = dst
		}
		mtime := int64(0)
		if info, err := os.Stat(dst); err == nil {
			mtime = info.ModTime().UnixNano()
		}
		if err := s.store.UpdateTrackPath(context.WithoutCancel(ctx), t.ID, filepath.ToSlash(rel), mtime); err != nil {
			s.log.Warn("organize: update path", "id", t.ID, "err", err)
			res.Failed++
			continue
		}
		res.Moved++
		if downloadsOnly && strings.HasPrefix(t.FilePath, libraryfs.IncomingDir+"/") {
			_ = os.Remove(filepath.Dir(src))
		}
	}

	if !downloadsOnly {
		pruneEmptyDirs(s.libraryPath)
	}
	return res, nil
}

// sameOrganizedPath reports whether rel already is target, or target with the
// " (n)" suffix UniquePath appends when several tracks share a name. Without
// this the organizer rewrites duplicates on every run ((2) -> (3) -> (2)...).
func sameOrganizedPath(rel, target string) bool {
	if rel == target {
		return true
	}
	if path.Dir(rel) != path.Dir(target) {
		return false
	}
	rbase, tbase := path.Base(rel), path.Base(target)
	rext, text := path.Ext(rbase), path.Ext(tbase)
	if rext != text {
		return false
	}
	stem := strings.TrimSuffix(tbase, text)
	rstem := strings.TrimSuffix(rbase, rext)
	if rstem == stem {
		return true
	}
	if !strings.HasPrefix(rstem, stem+" (") || !strings.HasSuffix(rstem, ")") {
		return false
	}
	n := strings.TrimSuffix(strings.TrimPrefix(rstem, stem+" ("), ")")
	if n == "" {
		return false
	}
	for _, r := range n {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func pruneEmptyDirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool {
		return strings.Count(dirs[i], string(filepath.Separator)) > strings.Count(dirs[j], string(filepath.Separator))
	})
	for _, d := range dirs {
		_ = os.Remove(d) // only removes empty directories
	}
}

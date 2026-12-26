package web

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// maxAlbumCoverFetch bounds one online cover sweep; the admin page can
// press the button again for the rest.
const maxAlbumCoverFetch = 50

// albumDirs lists the library directories that hold this album's files.
func (s *Server) albumDirs(ctx context.Context, albumID string) []string {
	tracks, err := s.store.TracksByAlbum(ctx, albumID)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var dirs []string
	for _, t := range tracks {
		if t.FilePath == "" {
			continue
		}
		dir := filepath.Dir(filepath.Join(s.libraryPath, filepath.FromSlash(t.FilePath)))
		if seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	return dirs
}

// handleAlbumCover stores an uploaded album cover (POST) or removes the current
// one (DELETE). The cache is the source of truth; the album folder is kept in
// step so a re-scan does not look at a stale image.
func (s *Server) handleAlbumCover(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	id := r.URL.Query().Get("id")
	if !browseCoverRe.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid album id"})
		return
	}
	if _, err := s.store.Album(r.Context(), id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "album not found"})
		return
	}

	coversDir := libraryfs.CoversDir(s.cfg.AppDataPath())
	path := libraryfs.CoverPath(coversDir, id)

	switch r.Method {
	case http.MethodPost:
		if status, msg := saveJPEGPart(w, r, "cover", path, "封面"); status != 0 {
			writeJSON(w, status, map[string]string{"error": msg})
			return
		}
		if err := s.store.SetAlbumCoverKind(r.Context(), id, store.CoverUpload); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot record cover"})
			return
		}
		for _, dir := range s.albumDirs(r.Context(), id) {
			libraryfs.CopyCover(coversDir, id, dir)
		}
		writeJSON(w, http.StatusOK, map[string]string{"cover": id})
	case http.MethodDelete:
		old, _ := os.ReadFile(path)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot remove cover"})
			return
		}
		// Clearing the kind makes the next scan write a fresh placeholder.
		_ = s.store.SetAlbumCoverKind(r.Context(), id, "")
		for _, dir := range s.albumDirs(r.Context(), id) {
			target := filepath.Join(dir, libraryfs.CoverName)
			data, err := os.ReadFile(target)
			if err != nil || !bytes.Equal(data, old) {
				continue
			}
			_ = os.Remove(target)
		}
		writeJSON(w, http.StatusOK, map[string]string{"cover": ""})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST or DELETE required"})
	}
}

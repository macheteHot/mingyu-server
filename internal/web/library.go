package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/disk"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/spectrogram"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type libraryStatus struct {
	Path         string          `json:"path"`
	Scanning     bool            `json:"scanning"`
	Tracks       int             `json:"tracks"`
	Albums       int             `json:"albums"`
	Artists      int             `json:"artists"`
	FreeBytes    int64           `json:"freeBytes"`
	TotalBytes   int64           `json:"totalBytes"`
	MinFreeBytes int64           `json:"minFreeBytes"`
	LastScan     string          `json:"lastScan,omitempty"`
	LastError    string          `json:"lastError,omitempty"`
	Organizing   bool            `json:"organizing"`
	LastOrganize *organizeStatus `json:"lastOrganize,omitempty"`
}

func (s *Server) libraryStatus(ctx context.Context) libraryStatus {
	st := s.scanner.Status()
	out := libraryStatus{
		Path:      s.libraryPath,
		Scanning:  st.Scanning,
		Tracks:    st.Count,
		LastError: st.LastError,
	}
	if !st.LastScan.IsZero() {
		out.LastScan = st.LastScan.UTC().Format("2006-01-02T15:04:05Z")
	}
	if n, err := s.store.TrackCount(ctx); err == nil {
		out.Tracks = n
	}
	if n, err := s.store.AlbumCount(ctx); err == nil {
		out.Albums = n
	}
	if n, err := s.store.ArtistCount(ctx); err == nil {
		out.Artists = n
	}
	out.MinFreeBytes = s.cfg.MinFreeBytes()
	if free, total, err := disk.Free(s.libraryPath); err == nil {
		out.FreeBytes, out.TotalBytes = free, total
	}
	org := s.organizer.status()
	out.Organizing = org.Running
	if org.LastRun != "" || org.LastError != "" {
		out.LastOrganize = &org
	}
	return out
}

// handleLibraryTrack deletes one song, its file and its related rows.
func (s *Server) handleLibraryTrack(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing track id"})
		return
	}

	ctx := r.Context()
	t, err := s.store.Track(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such song"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read song"})
		return
	}

	switch r.Method {
	case http.MethodPut:
		var body struct {
			Locked        *bool   `json:"locked"`
			Note          *string `json:"note"`
			Title         *string `json:"title"`
			Artist        *string `json:"artist"`
			AlbumArtist   string  `json:"albumArtist"`
			IncludeLocked bool    `json:"includeLocked"`
			Album         *string `json:"album"`
			Year          *int    `json:"year"`
		}
		if err := jsonDecode(w, r, 16<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		editing := body.Note != nil || body.Title != nil || body.Artist != nil || body.Album != nil || body.Year != nil
		if body.Locked != nil && editing {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lock and edit separately"})
			return
		}
		if !editing && body.Locked == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nothing to update"})
			return
		}
		if editing && t.Locked && (!body.IncludeLocked || body.Note != nil) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "unlock before editing"})
			return
		}
		if body.Locked != nil {
			if err := s.store.SetTrackLocked(ctx, id, *body.Locked); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such song"})
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update lock"})
				return
			}
			if *body.Locked {
				s.afterTracksIngested(ctx, []string{id})
			}
			s.log.Info("track lock updated", "id", id, "locked", *body.Locked)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if body.Note != nil {
			note := strings.TrimSpace(*body.Note)
			if len([]rune(note)) > 2000 {
				note = string([]rune(note)[:2000])
			}
			if err := s.store.SetTrackNote(ctx, id, note); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such song"})
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update note"})
				return
			}
		}

		if body.Title != nil || body.Artist != nil || body.Album != nil || body.Year != nil {
			title, artist, album, year := t.Title, t.ArtistName, t.AlbumName, t.Year
			if body.Title != nil {
				title = strings.TrimSpace(*body.Title)
			}
			if body.Artist != nil {
				artist = strings.TrimSpace(*body.Artist)
			}
			if body.Album != nil {
				album = strings.TrimSpace(*body.Album)
			}
			if body.Year != nil {
				year = *body.Year
			}
			if title == "" || artist == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title and artist are required"})
				return
			}
			if year < 0 || year > 2100 {
				year = 0
			}
			if err := s.online.UpdateMetadata(ctx, id, title, artist, album, year, online.MetadataOptions{AlbumArtist: strings.TrimSpace(body.AlbumArtist), IncludeLocked: body.IncludeLocked}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update tags"})
				return
			}
		} else {
			// A note-only edit is still a manual correction: lock it again.
			if err := s.store.SetTrackLocked(ctx, id, true); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update lock"})
				return
			}
			s.afterTracksIngested(ctx, []string{id})
		}
		s.log.Info("track metadata updated", "id", id)
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodDelete:
		// handled below
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "PUT or DELETE required"})
		return
	}

	if path := strings.TrimSpace(t.FilePath); path != "" {
		if err := s.removeLibraryFile(path); err != nil {
			s.log.Warn("delete track file", "id", id, "file", path, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot delete file"})
			return
		}
	}
	if err := s.store.DeleteTrack(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such song"})
			return
		}
		s.log.Error("delete track", "id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot delete song"})
		return
	}
	if s.transcoder != nil {
		if _, err := s.transcoder.RemoveTrackCache(id); err != nil {
			s.log.Warn("clear transcode cache after delete", "id", id, "err", err)
		}
	}
	if s.online != nil && t.OriginType != "" && t.OriginID != "" {
		s.online.PurgePlaybackCache(t.OriginType, t.OriginID)
	}
	spectrogram.RemoveTrack(s.cfg.AppDataPath(), id)
	if err := s.store.RefreshAlbumStats(ctx); err != nil {
		s.log.Warn("refresh album stats after delete", "id", id, "err", err)
	}
	s.log.Info("track deleted", "id", id, "title", t.Title, "file", t.FilePath)
	w.WriteHeader(http.StatusNoContent)
}

// removeLibraryFile deletes a track path and its sidecar images, refusing
// paths outside the library root.
func (s *Server) removeLibraryFile(rel string) error {
	root, err := filepath.Abs(s.libraryPath)
	if err != nil {
		return err
	}
	full, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	inside, err := filepath.Rel(root, full)
	if err != nil {
		return err
	}
	if inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q escapes the library", rel)
	}

	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return err
	}
	libraryfs.RemoveSidecars(full)
	for _, p := range libraryfs.SidecarLyricPaths(full) {
		_ = os.Remove(p)
	}
	if strings.HasPrefix(filepath.ToSlash(rel), libraryfs.IncomingDir+"/") {
		_ = os.Remove(filepath.Dir(full)) // only removes an empty staging dir
	}
	return nil
}

// handleLibraryEvents streams the library status as server-sent events, so the
// page does not poll /api/admin/library every two seconds while scanning.
func (s *Server) handleLibraryEvents(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	last := ""
	lastPing := time.Now()
	send := func() bool {
		data, err := json.Marshal(s.libraryStatus(r.Context()))
		if err != nil {
			return true
		}
		if string(data) == last {
			if time.Since(lastPing) < 15*time.Second {
				return true
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return false
			}
			flusher.Flush()
			lastPing = time.Now()
			return true
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		last = string(data)
		lastPing = time.Now()
		return true
	}
	if !send() {
		return
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !send() {
				return
			}
		}
	}
}

// handleLibrary reports catalog size; POST triggers a rescan.
func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.libraryStatus(r.Context()))
	case http.MethodPost:
		if s.organizer.status().Running {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "整理进行中,稍后再扫描"})
			return
		}
		started := s.scanner.Start(context.Background())
		status := s.libraryStatus(r.Context())
		status.Scanning = started || status.Scanning
		writeJSON(w, http.StatusOK, status)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

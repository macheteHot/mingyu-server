package online

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// No preview bytes ever reach the scanner. Cache only complete responses,
// allowing arbitrary Range requests on replay. Keep at most four in memory.
type previewAudio struct {
	data []byte
	mime string
	at   time.Time
}

type previewWriter struct {
	http.ResponseWriter
	status   int
	buf      bytes.Buffer
	overflow bool
}

func (w *previewWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *previewWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if w.buf.Len()+n > 12<<20 {
		w.overflow = true
	}
	if !w.overflow {
		w.buf.Write(p[:n])
	}
	return n, err
}

func (s *Service) ServeFM(w http.ResponseWriter, r *http.Request, t store.FMSong) error {
	if !s.Enabled() {
		return errors.New("sources disabled")
	}
	s.previewMu.Lock()
	cached := s.previews[t.ID]
	s.previewMu.Unlock()
	if cached != nil {
		w.Header().Set("Content-Type", cached.mime)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("ETag", media.BytesETag(t.ID, cached.data))
		http.ServeContent(w, r, t.ID, cached.at, bytes.NewReader(cached.data))
		return nil
	}
	requested := r.Header.Get("Range")
	if r.Method == http.MethodHead || (requested != "" && requested != "bytes=0-") {
		return s.serveProxy(w, r, t.Prefix, t.RemoteID)
	}
	select {
	case s.previewSlots <- struct{}{}:
		defer func() { <-s.previewSlots }()
	default:
		return s.serveProxy(w, r, t.Prefix, t.RemoteID)
	}
	pw := &previewWriter{ResponseWriter: w}
	if err := s.serveProxy(pw, r, t.Prefix, t.RemoteID); err != nil {
		return err
	}
	length := strconv.Itoa(pw.buf.Len())
	if pw.overflow || pw.buf.Len() == 0 || length != w.Header().Get("Content-Length") {
		return nil
	}
	if pw.status != http.StatusOK && (pw.status != http.StatusPartialContent || w.Header().Get("Content-Range") != "bytes 0-"+strconv.Itoa(pw.buf.Len()-1)+"/"+length) {
		return nil
	}
	audio := &previewAudio{pw.buf.Bytes(), w.Header().Get("Content-Type"), time.Now()}
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if len(s.previews) >= 4 {
		oldest := ""
		for id, a := range s.previews {
			if oldest == "" || a.at.Before(s.previews[oldest].at) {
				oldest = id
			}
		}
		delete(s.previews, oldest)
	}
	s.previews[t.ID] = audio
	at := audio.at
	time.AfterFunc(10*time.Minute, func() {
		s.previewMu.Lock()
		defer s.previewMu.Unlock()
		if a := s.previews[t.ID]; a != nil && a.at == at {
			delete(s.previews, t.ID)
		}
	})
	return nil
}

func (s *Service) FMDownloading(t store.FMSong) bool {
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	return s.jobs[t.Prefix+":"+t.RemoteID] != nil
}

func (s *Service) saveFMPreview(ctx context.Context, id string) error {
	if _, err := s.store.Track(ctx, id); err != store.ErrNotFound {
		return err
	}
	t, err := s.store.FMPreview(ctx, id)
	if err != nil {
		return store.ErrNotFound
	}
	if !s.Enabled() || s.startDownload(t.Prefix, t.RemoteID) == nil {
		return errors.New("无法开始下载，请检查音源及磁盘空间")
	}
	return nil
}

// SavePlaylistTracks runs only after a successful playlist mutation. Downloads
// share the favourite queue, but playlist membership never changes a star.
func (s *Service) SavePlaylistTracks(ctx context.Context, ids []string) {
	if s == nil || !s.Enabled() {
		return
	}
	seen := make(map[string]bool)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if strings.HasPrefix(id, store.FMPreviewPrefix) {
			if err := s.saveFMPreview(ctx, id); err != nil {
				s.log.Warn("playlist preview download skipped", "id", id, "err", err)
			}
			continue
		}
		// Only accept explicit search references, never arbitrary pasted URLs.
		prefix, remote, ok := strings.Cut(id, ":")
		if !ok {
			continue
		}
		_, known := sourcecfg.ByPrefix(prefix)
		src := s.sourceByPrefix(prefix)
		if !known || src == nil || !src.Validate(remote) {
			continue
		}
		if _, err := s.store.TrackByOrigin(ctx, src.Def().Name, remote); err == store.ErrNotFound {
			if s.startDownload(prefix, remote) == nil {
				s.log.Warn("playlist download skipped", "source", prefix, "id", remote)
			}
		}
	}
}

func (s *Service) StarTrack(ctx context.Context, uid, id string, starred bool) error {
	if starred {
		if strings.HasPrefix(id, store.FMPreviewPrefix) {
			if err := s.saveFMPreview(ctx, id); err != nil {
				return err
			}
		} else if prefix, remote, ok := s.ParseRef(id); ok && prefix != HintPrefix && s.Enabled() {
			if src := s.sourceByPrefix(prefix); src != nil {
				if t, err := s.store.TrackByOrigin(ctx, src.Def().Name, remote); err != nil || t.FilePath == "" {
					if s.startDownload(prefix, remote) == nil {
						return errors.New("无法开始下载，请检查音源及磁盘空间")
					}
				}
			}
		}
	}
	return s.store.SetStar(ctx, uid, "track", id, starred)
}

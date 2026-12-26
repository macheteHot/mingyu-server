package online

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func (s *Service) ServeFM(w http.ResponseWriter, r *http.Request, t store.FMSong) error {
	return s.Serve(w, r, t.Prefix, t.RemoteID)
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

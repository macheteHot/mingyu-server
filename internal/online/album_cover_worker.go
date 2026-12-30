package online

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const albumCoverBatch = 20

// NotifyAlbumCovers wakes the album cover backfill worker.
func (s *Service) NotifyAlbumCovers() {
	if s == nil || s.albumCoverNotify == nil {
		return
	}
	select {
	case s.albumCoverNotify <- struct{}{}:
	default:
	}
}

// RunAlbumCovers drains the placeholder album cover queue. Startup and library
// changes wake it; there is no fixed timetable.
func (s *Service) RunAlbumCovers(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.NotifyAlbumCovers()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.albumCoverNotify:
			for ctx.Err() == nil {
				processed, filled := s.backfillAlbumCoversPage(ctx, albumCoverBatch)
				if filled > 0 && s.log != nil {
					s.log.Info("album cover backfill", "filled", filled)
				}
				if processed == 0 {
					break
				}
			}
		}
	}
}

func (s *Service) backfillAlbumCoversPage(ctx context.Context, limit int) (processed, filled int) {
	if s == nil || s.store == nil {
		return 0, 0
	}
	if len(s.enabledMetadataSources(ctx)) == 0 {
		return 0, 0
	}
	if limit <= 0 || limit > 100 {
		limit = albumCoverBatch
	}
	targets, err := s.store.AlbumsNeedingCovers(ctx, limit)
	if err != nil {
		if s.log != nil {
			s.log.Warn("listing albums needing covers failed", "err", err)
		}
		return 0, 0
	}
	coversDir := libraryfs.CoversDir(s.dataDir)
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		processed++
		preview, err := s.PreviewAlbumCovers(ctx, target.AlbumID, "", "")
		if err != nil {
			if ctx.Err() == nil {
				_ = s.store.SetAlbumCoverKind(ctx, target.AlbumID, store.CoverPlaceholderMiss)
			}
			if s.log != nil && ctx.Err() == nil {
				s.log.Debug("album cover backfill lookup failed", "album", target.Album, "err", err)
			}
			continue
		}
		p, err := s.takeAlbumCoverPreview(preview.Token)
		if err != nil || len(p.candidates) == 0 {
			_ = s.store.SetAlbumCoverKind(ctx, target.AlbumID, store.CoverPlaceholderMiss)
			continue
		}
		if err := libraryfs.SaveCover(coversDir, target.AlbumID, p.candidates[0].jpeg); err != nil {
			if s.log != nil {
				s.log.Warn("album cover save failed", "album", target.AlbumID, "err", err)
			}
			continue
		}
		if err := s.store.SetAlbumCoverKind(ctx, target.AlbumID, store.CoverPlugin); err != nil {
			if s.log != nil {
				s.log.Warn("album cover kind update failed", "album", target.AlbumID, "err", err)
			}
			continue
		}
		s.copyAlbumCoverToDirs(ctx, target.AlbumID)
		filled++
	}
	return processed, filled
}

// copyAlbumCoverToDirs keeps album-folder cover.jpg in step with the core
// cache, matching the manual upload flow.
func (s *Service) copyAlbumCoverToDirs(ctx context.Context, albumID string) {
	tracks, err := s.store.TracksByAlbum(ctx, albumID)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, t := range tracks {
		if strings.TrimSpace(t.FilePath) == "" {
			continue
		}
		dir := filepath.Dir(filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath)))
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			continue
		}
		libraryfs.CopyCover(libraryfs.CoversDir(s.dataDir), albumID, dir)
	}
}

// ArtistAvatarPluginLabels reports enabled healthy artist.avatar plugin labels
// for the admin status view.
func (s *Service) ArtistAvatarPluginLabels() []string {
	plugins := s.artistAvatarPlugins()
	out := make([]string, 0, len(plugins))
	for _, p := range plugins {
		out = append(out, p.label)
	}
	return out
}

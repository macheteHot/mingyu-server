package online

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// cacheFMBatch prefetches every temporary song in the newest FM batch into the
// core temporary playback cache once per batch for users who enabled song
// caching. It does not download songs into the shared library; played plugin
// songs already fill this cache on demand.
func (s *Service) cacheFMBatch(ctx context.Context, user *store.User, m store.FMMix) {
	if s == nil || s.store == nil || !s.Enabled() || user == nil || !user.CacheSongs || len(m.Batches) == 0 {
		return
	}
	changed := m.Batches[0].Changed
	if prev, ok := s.fmCacheQueued.Load(user.ID); ok && prev == changed {
		return
	}
	s.fmCacheQueued.Store(user.ID, changed)
	for _, song := range m.Batches[0].Songs {
		if song.Source == "local" || strings.TrimSpace(song.ID) == "" {
			continue
		}
		s.prefetchFMSong(ctx, song)
	}
}

func (s *Service) prefetchFMSong(ctx context.Context, song store.FMSong) {
	prefix, remote := song.Prefix, song.RemoteID
	if prefix == "" || remote == "" {
		if pt, err := s.store.PluginTrack(ctx, song.ID); err == nil {
			prefix, remote = pt.Prefix, pt.RemoteID
		} else if p, r, ok := s.ParseRef(song.ID); ok {
			prefix, remote = p, r
		}
	}
	if prefix == "" || remote == "" || prefix == HintPrefix {
		return
	}
	s.prefetchPlaybackCache(prefix, remote)
}

// prefetchPlaybackCache starts the shared raw playback-cache job for one
// temporary source track when it is not cached already.
func (s *Service) prefetchPlaybackCache(prefix, id string) {
	src := s.sourceByPrefix(prefix)
	if src == nil || !src.Validate(id) || src.Def().LinkOnly {
		return
	}
	key := playbackCacheKey(src.Def().Name, id)
	dir := filepath.Join(s.cacheDir, "playback", key)
	if p := findCacheAudio(dir); p != "" {
		touchCacheDir(dir)
		return
	}
	s.findOrStartRawCacheJob(src, id, key, dir)
}

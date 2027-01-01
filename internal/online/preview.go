package online

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// ServePluginTrack proxies a plugin temporary song through its source.
func (s *Service) ServePluginTrack(w http.ResponseWriter, r *http.Request, pt store.PluginTrack) error {
	if pt.Prefix == "" || pt.RemoteID == "" {
		return errors.New("plugin temporary song has no source reference")
	}
	return s.Serve(w, r, pt.Prefix, pt.RemoteID)
}

// PluginDownloading reports whether a download job is active for a plugin
// temporary song.
func (s *Service) PluginDownloading(pt store.PluginTrack) bool {
	if s == nil {
		return false
	}
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	return s.jobs[pt.Prefix+":"+pt.RemoteID] != nil
}

// EnsurePluginTrackFor records (or refreshes) a metadata row for one online
// source result, returning its stable plugin temporary-song id. A song already
// downloaded to the library keeps its library track id.
func (s *Service) EnsurePluginTrackFor(ctx context.Context, t Track) (store.PluginTrack, error) {
	if s == nil || s.store == nil {
		return store.PluginTrack{}, errors.New("store unavailable")
	}
	id := strings.TrimSpace(t.ID)
	prefix := strings.TrimSpace(t.Prefix)
	if id == "" || prefix == "" || prefix == HintPrefix || t.Source == HintSource || t.Source == "local" {
		return store.PluginTrack{}, errors.New("not a plugin track")
	}
	sourceName := strings.TrimSpace(t.Source)
	if sourceName == "" || sourceName == HintSource {
		if name, ok := s.SourceName(prefix); ok {
			sourceName = name
		}
	}
	if sourceName == "" {
		sourceName = prefix
	}
	return s.store.EnsurePluginTrack(ctx, sourceName, prefix, id, CleanTitle(t.Title), t.Uploader, t.Duration)
}

// EnsurePluginTrackRef resolves an existing plugin temporary song by stable
// id or legacy "<prefix>:<remote>" reference, creating its row (with source
// metadata) when needed.
func (s *Service) EnsurePluginTrackRef(ctx context.Context, ref string) (store.PluginTrack, error) {
	if s == nil || s.store == nil {
		return store.PluginTrack{}, store.ErrNotFound
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return store.PluginTrack{}, store.ErrNotFound
	}
	if pt, err := s.store.PluginTrack(ctx, ref); err == nil {
		return pt, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.PluginTrack{}, err
	}
	prefix, remote, ok := s.ParseRef(ref)
	if !ok || prefix == HintPrefix || remote == "" {
		return store.PluginTrack{}, store.ErrNotFound
	}
	sourceName, found := s.SourceName(prefix)
	if !found {
		if def, ok := sourcecfg.ByPrefix(prefix); ok {
			sourceName = def.Name
		} else {
			return store.PluginTrack{}, store.ErrNotFound
		}
	}
	if pt, err := s.store.PluginTrackBySource(ctx, sourceName, remote); err == nil {
		return pt, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.PluginTrack{}, err
	}
	if t, err := s.store.VisibleTrackByOrigin(ctx, sourceName, remote); err == nil {
		return store.PluginTrack{
			ID: t.ID, Source: sourceName, Prefix: prefix, RemoteID: remote,
			Title: t.Title, Artist: t.ArtistName, Duration: int(t.Duration + 0.5),
			DownloadState: "done",
		}, nil
	}
	if !s.Enabled() || s.sourceByPrefix(prefix) == nil {
		return store.PluginTrack{}, store.ErrNotFound
	}
	meta, err := s.Meta(ctx, prefix, remote)
	if err != nil {
		return store.PluginTrack{}, err
	}
	return s.store.EnsurePluginTrack(ctx, sourceName, prefix, remote, CleanTitle(meta.Title), meta.Uploader, meta.Duration)
}

func (s *Service) savePluginTrack(ctx context.Context, id string, priority bool) error {
	if _, err := s.store.Track(ctx, id); err == nil {
		return nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	pt, err := s.store.PluginTrack(ctx, id)
	if err != nil {
		return store.ErrNotFound
	}
	if !s.Enabled() {
		_ = s.store.SetPluginTrackDownloadState(ctx, pt.Source, pt.RemoteID, "failed", "音源未启用")
		return errors.New("无法开始下载，请检查音源及磁盘空间")
	}
	if s.startDownload(pt.Prefix, pt.RemoteID, priority) == nil {
		_ = s.store.SetPluginTrackDownloadState(ctx, pt.Source, pt.RemoteID, "failed", "无法开始下载")
		return errors.New("无法开始下载，请检查音源及磁盘空间")
	}
	return nil
}

// SavePlaylistTracks runs only after a successful playlist mutation. Downloads
// share the favourite queue, but playlist membership never changes a star. A
// song currently playing for userID is dispatched in the priority lane.
func (s *Service) SavePlaylistTracks(ctx context.Context, userID string, ids []string) {
	if s == nil || !s.Enabled() {
		return
	}
	seen := make(map[string]bool)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if pt, err := s.store.PluginTrack(ctx, id); err == nil {
			priority := s.isPlayingForUser(ctx, userID, pt.ID)
			if err := s.savePluginTrack(ctx, pt.ID, priority); err != nil {
				s.log.Warn("playlist plugin track download skipped", "id", id, "err", err)
			}
			continue
		}
		// Legacy explicit "<prefix>:<remote>" refs from older clients/share links.
		prefix, remote, ok := strings.Cut(id, ":")
		if !ok {
			continue
		}
		_, known := sourcecfg.ByPrefix(prefix)
		src := s.sourceByPrefix(prefix)
		if !known || src == nil || !src.Validate(remote) {
			continue
		}
		if pt, err := s.EnsurePluginTrackRef(ctx, id); err == nil {
			priority := s.isPlayingForUser(ctx, userID, pt.ID)
			if err := s.savePluginTrack(ctx, pt.ID, priority); err != nil {
				s.log.Warn("playlist plugin track download skipped", "id", pt.ID, "err", err)
			}
			continue
		}
		if _, err := s.store.TrackByOrigin(ctx, src.Def().Name, remote); err == store.ErrNotFound {
			if s.startDownload(prefix, remote, false) == nil {
				s.log.Warn("playlist download skipped", "source", prefix, "id", remote)
			}
		}
	}
}

// StarTrack updates a favourite. A plugin temporary song (stable id or legacy
// source ref) is resolved to its canonical id and starred downloads are queued
// into the library.
func (s *Service) StarTrack(ctx context.Context, uid, id string, starred bool) error {
	id = strings.TrimSpace(id)
	if s != nil && s.store != nil {
		if pt, err := s.store.PluginTrack(ctx, id); err == nil {
			id = pt.ID
			if starred {
				if err := s.savePluginTrack(ctx, id, s.isPlayingForUser(ctx, uid, id)); err != nil {
					return err
				}
			}
			return s.store.SetStar(ctx, uid, "track", id, starred)
		}
		if prefix, _, ok := s.ParseRef(id); ok && prefix != HintPrefix {
			if pt, err := s.EnsurePluginTrackRef(ctx, id); err == nil {
				id = pt.ID
				if starred {
					if err := s.savePluginTrack(ctx, id, s.isPlayingForUser(ctx, uid, id)); err != nil {
						return err
					}
				}
				return s.store.SetStar(ctx, uid, "track", id, starred)
			}
		}
	}
	if s == nil || s.store == nil {
		return store.ErrNotFound
	}
	return s.store.SetStar(ctx, uid, "track", id, starred)
}

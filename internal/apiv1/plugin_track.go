package apiv1

import (
	"context"
	"errors"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// buildPluginSong maps a plugin temporary song to the shared v1 Song shape.
// The stable id is the one the downloaded library track will reuse.
func (s *Server) buildPluginSong(pt store.PluginTrack, starredAt string) Song {
	title := strings.TrimSpace(pt.Title)
	if title == "" {
		title = pt.ID
	}
	state := s.online.PluginDownloadState(pt)
	cover := ""
	if pt.Prefix != "" && pt.RemoteID != "" {
		cover = s.onlineCoverArtRef(pt.Prefix, pt.RemoteID)
	}
	song := Song{
		ID:            pt.ID,
		Title:         title,
		Artist:        pt.Artist,
		DisplayArtist: pt.Artist,
		AlbumArtist:   pt.Artist,
		Genres:        []GenreRef{},
		CoverArt:      cover,
		Duration:      float64(pt.Duration),
		Source:        pt.Source,
		Temporary:     true,
		DownloadState: state,
		Streamable:    true,
	}
	if starredAt != "" {
		song.Starred = true
		v := starredAt
		song.StarredAt = &v
	}
	return song
}

// pluginSongsForUser builds plugin temporary songs with the caller's star and
// play annotations in one annotation query.
func (s *Server) pluginSongsForUser(ctx context.Context, userID string, pts []store.PluginTrack) (map[string]Song, error) {
	out := make(map[string]Song, len(pts))
	if len(pts) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(pts))
	for _, pt := range pts {
		ids = append(ids, pt.ID)
	}
	ann := map[string]store.Annotation{}
	if userID != "" && s.store != nil {
		var err error
		ann, err = s.store.Annotations(ctx, userID, "track", ids)
		if err != nil {
			return nil, err
		}
	}
	for _, pt := range pts {
		if s.hiddenLocalTrack(ctx, pt.ID) {
			continue
		}
		a := ann[pt.ID]
		aStar := ""
		if a.Starred() {
			aStar = a.StarredAt
			if aStar == "" {
				aStar = "1"
			}
		}
		song := s.buildPluginSong(pt, aStar)
		song.PlayCount = a.PlayCount
		if a.LastPlayedAt != "" {
			v := a.LastPlayedAt
			song.LastPlayedAt = &v
		}
		out[pt.ID] = song
	}
	return out, nil
}

func (s *Server) pluginSongForUser(ctx context.Context, userID string, pt store.PluginTrack) (Song, error) {
	items, err := s.pluginSongsForUser(ctx, userID, []store.PluginTrack{pt})
	if err != nil {
		return Song{}, err
	}
	return items[pt.ID], nil
}

// lookupPluginTrack finds an existing plugin temporary song by stable id or a
// legacy "<prefix>:<remote>" reference, without hitting the network.
func (s *Server) lookupPluginTrack(ctx context.Context, id string) (store.PluginTrack, bool) {
	if s.store == nil {
		return store.PluginTrack{}, false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return store.PluginTrack{}, false
	}
	if pt, err := s.store.PluginTrack(ctx, id); err == nil {
		if s.hiddenLocalTrack(ctx, pt.ID) {
			return store.PluginTrack{}, false
		}
		return pt, true
	} else if err != nil && !errors.Is(err, store.ErrNotFound) && s.log != nil {
		s.log.Warn("lookup plugin track", "id", id, "err", err)
	}
	if s.online != nil {
		prefix, remote, ok := s.online.ParseRef(id)
		if !ok || prefix == online.HintPrefix || remote == "" {
			return store.PluginTrack{}, false
		}
		if name, found := s.online.SourceName(prefix); found {
			if s.hiddenLocalOrigin(ctx, name, remote) {
				return store.PluginTrack{}, false
			}
			if pt, err := s.store.PluginTrackBySource(ctx, name, remote); err == nil {
				if s.hiddenLocalTrack(ctx, pt.ID) {
					return store.PluginTrack{}, false
				}
				return pt, true
			}
		}
	}
	if prefix, remote, ok := strings.Cut(id, ":"); ok && strings.TrimSpace(prefix) != "" && strings.TrimSpace(remote) != "" {
		if pt, err := s.store.PluginTrackByPrefix(ctx, prefix, remote); err == nil {
			if s.hiddenLocalTrack(ctx, pt.ID) {
				return store.PluginTrack{}, false
			}
			return pt, true
		}
	}
	return store.PluginTrack{}, false
}

// ensurePluginRef resolves a stable plugin id or legacy source reference,
// creating the plugin_track row with source metadata when necessary.
func (s *Server) ensurePluginRef(ctx context.Context, id string) (store.PluginTrack, error) {
	if s.hiddenLocalTrack(ctx, id) {
		return store.PluginTrack{}, store.ErrNotFound
	}
	if s.online != nil {
		if prefix, remote, ok := s.online.ParseRef(id); ok && prefix != online.HintPrefix && remote != "" {
			if name, found := s.online.SourceName(prefix); found && s.hiddenLocalOrigin(ctx, name, remote) {
				return store.PluginTrack{}, store.ErrNotFound
			}
		}
	}
	if pt, ok := s.lookupPluginTrack(ctx, id); ok {
		return pt, nil
	}
	if s.online == nil || !s.online.Enabled() {
		return store.PluginTrack{}, store.ErrNotFound
	}
	return s.online.EnsurePluginTrackRef(ctx, id)
}

// ensureOnlineTrack records the stable temporary-song row for one online
// search/share result.
func (s *Server) ensureOnlineTrack(ctx context.Context, t online.Track) (store.PluginTrack, error) {
	if s.online != nil {
		return s.online.EnsurePluginTrackFor(ctx, t)
	}
	if s.store == nil {
		return store.PluginTrack{}, errors.New("store unavailable")
	}
	source := onlineTrackSourceName(t)
	return s.store.EnsurePluginTrack(ctx, source, t.Prefix, t.ID, online.CleanTitle(t.Title), t.Uploader, t.Duration)
}

// pluginTrackForLocal reports whether the plugin temporary song has since been
// downloaded into the library; callers then use the local track path.
func (s *Server) pluginLocalTrack(ctx context.Context, pt store.PluginTrack) (*store.Track, bool) {
	if s.store == nil {
		return nil, false
	}
	if t, err := s.store.VisibleTrack(ctx, pt.ID); err == nil {
		return t, true
	}
	if pt.Source != "" && pt.RemoteID != "" {
		if t, err := s.store.VisibleTrackByOrigin(ctx, pt.Source, pt.RemoteID); err == nil {
			return t, true
		}
	}
	return nil, false
}

// pluginProcessing returns the processing status for a plugin temporary song
// before its library track exists.
func (s *Server) pluginProcessing(pt store.PluginTrack) online.TrackProcessing {
	return s.online.PluginProcessing(pt)
}

// resolveSongID resolves a public song id to either a local track id or an
// existing plugin temporary-song id.
func (s *Server) resolveSongID(ctx context.Context, id string) (canonical string, local bool, ok bool) {
	if t, found := s.resolveTrack(ctx, id); found {
		return t.ID, true, true
	}
	if pt, found := s.lookupPluginTrack(ctx, id); found {
		return pt.ID, false, true
	}
	return "", false, false
}

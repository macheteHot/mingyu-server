package web

import (
	"context"
	"errors"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// lookupPluginTrack finds an existing plugin temporary song by stable id or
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
			if pt, err := s.store.PluginTrackBySource(ctx, name, remote); err == nil {
				return pt, true
			}
		}
	}
	if prefix, remote, ok := strings.Cut(id, ":"); ok && strings.TrimSpace(prefix) != "" && strings.TrimSpace(remote) != "" {
		if pt, err := s.store.PluginTrackByPrefix(ctx, prefix, remote); err == nil {
			return pt, true
		}
	}
	return store.PluginTrack{}, false
}

// ensurePluginRef resolves a stable plugin id or legacy source reference,
// creating the plugin_track row with source metadata when necessary.
func (s *Server) ensurePluginRef(ctx context.Context, id string) (store.PluginTrack, error) {
	if pt, ok := s.lookupPluginTrack(ctx, id); ok {
		return pt, nil
	}
	if s.online == nil || !s.online.Enabled() {
		return store.PluginTrack{}, store.ErrNotFound
	}
	return s.online.EnsurePluginTrackRef(ctx, id)
}

func (s *Server) pluginReady(pt store.PluginTrack) bool {
	return s.online != nil && s.online.Enabled() && pt.Prefix != "" && pt.RemoteID != ""
}

func (s *Server) pluginPlayerSong(pt store.PluginTrack) playerSong {
	artists := []store.ArtistRef{}
	if pt.Artist != "" {
		artists = append(artists, store.ArtistRef{Name: pt.Artist, Role: "primary"})
	}
	return playerSong{
		ID:       pt.ID,
		Title:    pt.Title,
		Artist:   pt.Artist,
		Artists:  artists,
		Cover:    s.onlineCoverRef(pt.Prefix, pt.RemoteID),
		Duration: pt.Duration,
		Source:   pt.Source,
	}
}

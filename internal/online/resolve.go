package online

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

func (s *Service) sourceByPrefix(prefix string) *Chain {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	return s.byPrefix[prefix]
}

func (s *Service) sourceByName(name string) *Chain {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	return s.sources[name]
}

// ParseRef accepts "<prefix>:<id>", a bare id for legacy sources, or a page URL.
func (s *Service) ParseRef(ref string) (prefix, id string, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", false
	}
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	if p, rest, found := strings.Cut(ref, ":"); found {
		p = strings.ToLower(p)
		if p == HintPrefix {
			return p, rest, true
		}
		if src := s.byPrefix[p]; src != nil && src.Validate(rest) {
			return src.Def().Prefix, rest, true
		}
	}
	for _, def := range sourcecfg.All() {
		if def.Plugin {
			// Plugin ids are opaque; require an explicit <prefix>:<id> so a
			// plain library id is never mistaken for a virtual reference.
			continue
		}
		src := s.sources[def.Name]
		if src == nil {
			continue
		}
		if got, found := src.ParseURL(ref); found {
			return def.Prefix, got, true
		}
		if src.Validate(ref) {
			return def.Prefix, ref, true
		}
	}
	return "", "", false
}

func (s *Service) Meta(ctx context.Context, prefix, id string) (Track, error) {
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return Track{}, fmt.Errorf("unknown source")
	}
	key := prefix + ":" + id
	s.trackMu.Lock()
	if e, ok := s.trackCache[key]; ok && time.Since(e.at) < trackTTL {
		s.trackMu.Unlock()
		return e.t, nil
	}
	s.trackMu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	t, err := src.Meta(ctx, id)
	if err != nil {
		return Track{}, err
	}
	now := time.Now()
	s.trackMu.Lock()
	s.trackCache[key] = trackEntry{at: now, t: t}
	if t.ID != "" && t.ID != id {
		s.trackCache[prefix+":"+t.ID] = trackEntry{at: now, t: t}
	}
	s.trackMu.Unlock()
	return t, nil
}

// rememberTrackMetas seeds the metadata cache from search results so a later
// favorite/download does not ask the plugin for source.meta again. Full plugin
// metadata (cover URL, page URL) is remembered separately by pluginSource.
func (s *Service) rememberTrackMetas(tracks []Track) {
	now := time.Now()
	s.trackMu.Lock()
	defer s.trackMu.Unlock()
	for _, t := range tracks {
		if t.ID == "" || t.Prefix == "" || t.Prefix == HintPrefix || t.Source == "local" || t.Source == HintSource {
			continue
		}
		s.trackCache[t.Prefix+":"+t.ID] = trackEntry{at: now, t: t}
	}
}

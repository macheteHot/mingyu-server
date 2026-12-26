package online

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

func (s *Service) sourceByPrefix(prefix string) *Chain { return s.byPrefix[prefix] }

// ParseRef accepts "<prefix>:<id>", a bare id for legacy sources, or a page URL.
func (s *Service) ParseRef(ref string) (prefix, id string, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", false
	}
	if p, rest, found := strings.Cut(ref, ":"); found {
		p = strings.ToLower(p)
		if p == HintPrefix {
			return p, rest, true
		}
		if src := s.sourceByPrefix(p); src != nil && src.Validate(rest) {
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
	s.trackMu.Lock()
	s.trackCache[key] = trackEntry{at: time.Now(), t: t}
	s.trackMu.Unlock()
	return t, nil
}

func (s *Service) Resolve(ctx context.Context, prefix, id string) (string, error) {
	return s.resolveURL(ctx, prefix, id, false)
}

// resolveURL returns a playable URL. fresh skips the cache, which is needed
// when a cached URL was rejected and we want a freshly signed one.
func (s *Service) resolveURL(ctx context.Context, prefix, id string, fresh bool) (string, error) {
	info, err := s.resolveInfo(ctx, prefix, id, fresh)
	return info.url, err
}

func (s *Service) resolveInfo(ctx context.Context, prefix, id string, fresh bool) (resolveEntry, error) {
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return resolveEntry{}, fmt.Errorf("unknown source")
	}
	key := prefix + ":" + id
	if !fresh {
		s.resolveMu.Lock()
		if e, ok := s.resolveCache[key]; ok && s.resolveEntryValid(e) {
			s.resolveMu.Unlock()
			return e, nil
		}
		s.resolveMu.Unlock()
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := src.ResolveInfo(ctx, id)
	if err != nil {
		return resolveEntry{}, err
	}
	entry := resolveEntry{at: time.Now(), url: res.URL, headers: res.Headers, expiresAt: res.ExpiresAt}
	s.resolveMu.Lock()
	s.resolveCache[key] = entry
	s.resolveMu.Unlock()
	return entry, nil
}

func (s *Service) resolveEntryValid(e resolveEntry) bool {
	ttl := resolveTTL
	if !e.expiresAt.IsZero() {
		left := time.Until(e.expiresAt)
		if left <= 0 {
			return false
		}
		if left < ttl {
			ttl = left - 5*time.Second
			if ttl < time.Second {
				ttl = time.Second
			}
		}
	}
	return time.Since(e.at) < ttl
}

// dropResolve forgets a cached URL that the upstream refused.
func (s *Service) dropResolve(prefix, id string) {
	s.resolveMu.Lock()
	delete(s.resolveCache, prefix+":"+id)
	s.resolveMu.Unlock()
}

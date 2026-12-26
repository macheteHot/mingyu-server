package online

import (
	"context"
	"encoding/json"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
)

// runRank ranks in the background and caches the result. A second search for the
// same query then returns the ordered, renamed list.
func (s *Service) runRank(cacheKey, query string, order []string, base, hints []Track, ch chan<- []Track) {
	defer close(ch)
	s.rankMu.Lock()
	if s.rankPending[cacheKey] {
		s.rankMu.Unlock()
		return
	}
	s.rankPending[cacheKey] = true
	s.rankMu.Unlock()
	defer func() {
		s.rankMu.Lock()
		delete(s.rankPending, cacheKey)
		s.rankMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	entries, err := s.ai.Rank(ctx, query, order, rankItems(base[:min(len(base), rankCap)]))
	if err != nil {
		s.log.Warn("ai ranking failed", "err", err)
		return
	}
	if len(entries) == 0 {
		return
	}
	ranked := append(applyRank(base, entries), hints...)
	s.cacheSearch(cacheKey, ranked, hints)
	ch <- ranked
	for _, e := range entries {
		if e.Title == "" && e.Artist == "" {
			continue
		}
		if b, err := json.Marshal(ai.Result{Artist: e.Artist, Title: e.Title}); err == nil {
			_ = s.store.SetAICache(context.Background(), rankCacheKey(e.Key), string(b))
		}
	}
}

// decorate improves the display name of a source result. Cached model output
// (from a previous ranking or download) wins; otherwise the rules run.
func decorate(t Track, raw string) Track {
	if t.Hint != "" || t.Source == "local" {
		return t
	}
	if raw != "" {
		var res ai.Result
		if json.Unmarshal([]byte(raw), &res) == nil && res.Title != "" {
			if res.Artist != "" {
				t.Uploader = res.Artist
			}
			t.Title = res.Title
			return t
		}
	}
	artist, title := Cleanup(t.Title, t.Uploader)
	t.Uploader = artist
	t.Title = title
	return t
}

func rankCacheKey(key string) string {
	return "rank:" + cachePrefix + key
}

func rankItems(tracks []Track) []ai.RankItem {
	items := make([]ai.RankItem, 0, len(tracks))
	for _, t := range tracks {
		items = append(items, ai.RankItem{
			Key:      t.Key(),
			Source:   t.Source,
			Title:    CleanTitle(t.Title),
			Artist:   t.Uploader,
			Duration: t.Duration,
		})
	}
	return items
}

// applyRank applies the model's order and renames. Candidates the model leaves
// out are appended afterwards, so a partial answer never loses results.
func applyRank(tracks []Track, entries []ai.RankEntry) []Track {
	byKey := make(map[string]Track, len(tracks))
	for _, t := range tracks {
		byKey[t.Key()] = t
	}

	out := make([]Track, 0, len(tracks))
	for _, e := range entries {
		t, ok := byKey[e.Key]
		if !ok {
			continue
		}
		if t.Source != "local" {
			if e.Artist != "" {
				t.Uploader = e.Artist
			}
			if e.Title != "" {
				t.Title = e.Title
			}
		}
		out = append(out, t)
		delete(byKey, e.Key)
	}
	if len(out) == 0 {
		return tracks
	}
	for _, t := range tracks {
		if _, ok := byKey[t.Key()]; ok {
			out = append(out, t)
			delete(byKey, t.Key())
		}
	}
	return out
}

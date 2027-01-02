package online

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func normalize(q string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(q))), " ")
}

// searchReady is the server-side guard for clients that search as the user
// types: any non-empty query, even one character, is a real query. The
// per-user throttle, not a length rule, bounds typing.
func searchReady(rest string) bool {
	return strings.TrimSpace(rest) != ""
}

// searchableTrack filters source results before they reach clients. Local
// library tracks and hint entries are always kept; source results just need a
// usable positive duration. There is no maximum-duration cap.
func searchableTrack(t Track) bool {
	if t.Source == "local" || t.Source == HintSource {
		return true
	}
	return t.Duration > 0
}

// SearchParams is what a search plugin receives. Local holds the rows the SQL
// search already found for the query; they are the highest priority candidates.
type SearchParams struct {
	Query string
	Local []Track
	// User identifies the caller for the online throttle. Empty disables it
	// (background jobs and tests).
	User string
}

// SearchResult is a plugin's answer. Done stops the pipeline: later plugins are
// not asked. A plugin that returns handled=false is skipped entirely.
type SearchResult struct {
	Tracks []Track
	Done   bool
}

// SearchHandler is one search plugin. It receives the parameters, returns
// handled=false when the query is not its business (the next plugin tries), or
// its result plus whether the pipeline should stop. Returning Done=false lets
// later plugins add more tracks.
type SearchHandler func(ctx context.Context, p SearchParams) (SearchResult, bool, error)

// UseSearchHandler appends a search plugin after the built-in ones.
func (s *Service) UseSearchHandler(h SearchHandler) {
	if h != nil {
		s.searchHandlers = append(s.searchHandlers, h)
	}
}

// PrependSearchHandler inserts a search plugin before the built-in ones. It is
// used by syntaxes that must intercept a query before local/online routing.
func (s *Service) PrependSearchHandler(h SearchHandler) {
	if h != nil {
		s.searchHandlers = append([]SearchHandler{h}, s.searchHandlers...)
	}
}

// Search runs the plugin pipeline and returns its tracks. Each plugin either
// declines (handled=false, try the next) or returns results plus whether to
// stop. Built-in plugins cover pasted links/ids, `all:`/`y:`/`b:`/`:`, the local
// library and the first-enabled-source fallback.
func (s *Service) Search(ctx context.Context, query string, local []Track) ([]Track, error) {
	return s.SearchAs(ctx, "", query, local)
}

// SearchAs runs the same pipeline for one user. The plugin sources are
// throttled per user: clients search on every keystroke and must not fan out
// to plugin sources for each one.
func (s *Service) SearchAs(ctx context.Context, userID, query string, local []Track) ([]Track, error) {
	return s.searchAs(ctx, userID, query, local)
}

func (s *Service) searchAs(ctx context.Context, userID, query string, local []Track) ([]Track, error) {
	p := SearchParams{Query: query, Local: local, User: userID}
	var out []Track
	for _, handler := range s.searchHandlers {
		result, handled, err := handler(ctx, p)
		if err != nil {
			return nil, err
		}
		if !handled {
			continue
		}
		out = append(out, result.Tracks...)
		if result.Done {
			return out, nil
		}
	}
	if len(out) == 0 {
		return local, nil
	}
	return out, nil
}

// SearchExplicitAs searches an explicit source with a literal query. It does
// not parse query prefixes or command syntax; source can be a configured plugin
// source name/prefix/alias or "all".
func (s *Service) SearchExplicitAs(ctx context.Context, userID, source, query string) ([]Track, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	mode := strings.ToLower(strings.TrimSpace(source))
	if mode == "all" {
		return s.searchCandidates(ctx, query, "all", userID, true)
	}
	def, ok := sourcecfg.ByNameOrAlias(mode)
	if !ok {
		return nil, nil
	}
	return s.searchCandidates(ctx, query, def.Name, userID, true)
}

// searchRefPlugin resolves a pasted URL, a bare id, or a complete source
// reference before any text search runs.
func (s *Service) searchRefPlugin(ctx context.Context, p SearchParams) (SearchResult, bool, error) {
	q := strings.TrimSpace(p.Query)
	lower := strings.ToLower(q)
	// A hint entry is not a text search; it explains why a source cannot run.
	if strings.HasPrefix(lower, "hint:") {
		return SearchResult{Tracks: p.Local, Done: true}, true, nil
	}
	if direct, ok := s.directMatch(ctx, q); ok {
		return SearchResult{Tracks: direct, Done: true}, true, nil
	}
	if direct, ok := s.directMatchURL(ctx, q); ok {
		return SearchResult{Tracks: direct, Done: true}, true, nil
	}
	// An incomplete <prefix>: reference is not a text search.
	if prefix, _, found := strings.Cut(lower, ":"); found {
		if src := s.sourceByPrefix(prefix); src != nil {
			return SearchResult{Tracks: p.Local, Done: true}, true, nil
		}
	}
	return SearchResult{}, false, nil
}

// Resolve text routing once. Ordinary searches answer from the local library
// first and fall back to the preferred or first enabled source on a miss.
// Callers that want a specific source pass it explicitly through the
// API source parameter (SearchExplicitAs); query text is never parsed.
func (s *Service) searchTextPlugin(ctx context.Context, p SearchParams) (SearchResult, bool, error) {
	rest := strings.TrimSpace(p.Query)
	if len(p.Local) > 0 || !searchReady(rest) {
		return SearchResult{Tracks: p.Local, Done: true}, true, nil
	}
	tracks, err := s.searchSources(ctx, rest, "first", p.User)
	return SearchResult{Tracks: tracks, Done: true}, true, err
}

// searchSources merges the sources selected by mode and ranks the combined
// list. rest is the literal search query.
func (s *Service) searchSources(ctx context.Context, rest string, mode, user string) ([]Track, error) {
	return s.searchCandidates(ctx, rest, mode, user, true)
}

func (s *Service) searchCandidates(ctx context.Context, rest, mode, user string, rank bool) ([]Track, error) {
	rest = strings.TrimSpace(rest)
	if !searchReady(rest) {
		return nil, nil
	}

	q := normalize(rest)
	cfg := sourcecfg.Load(ctx, s.store)
	if mode == "first" {
		if name := cfg.Preferred(ctx, s.store, user); name != "" {
			mode = name
		}
	}
	defs := orderedDefs(cfg)
	selected := selectSources(mode, defs, cfg)
	if len(selected) == 0 {
		return nil, nil
	}

	var (
		ready []*Chain
		hints []Track
	)
	for _, def := range defs {
		if !selected[def.Name] {
			continue
		}
		src := s.sourceByName(def.Name)
		if src == nil {
			continue
		}
		switch {
		case !cfg.Enabled[def.Name]:
			hints = append(hints, hintTrack(def, "已在设置中关闭"))
		case s.cooledDown(def.Name):
			hints = append(hints, notice(def, limited))
		default:
			ready = append(ready, src)
		}
	}

	keyParts := []string{mode, q, strconv.Itoa(cfg.PerSource), cfg.RankMode}
	if !rank {
		keyParts = append(keyParts, "unranked")
	}
	for _, src := range ready {
		keyParts = append(keyParts, src.Def().Name)
	}
	for _, h := range hints {
		keyParts = append(keyParts, h.Key())
	}
	cacheKey := strings.Join(keyParts, "|")

	s.searchMu.Lock()
	if e, ok := s.searchCache[cacheKey]; ok && time.Since(e.at) < searchTTL {
		out := append([]Track(nil), e.tracks...)
		s.searchMu.Unlock()
		return s.withLoginHints(out, ready), nil
	}
	s.searchMu.Unlock()

	// A cached query or an entirely disabled/cooling selection makes no requests.
	if len(ready) == 0 {
		return hints, nil
	}
	if !s.throttle.allow(user) {
		s.log.Debug("search throttled", "query", rest)
		return []Track{ThrottleHint()}, nil
	}

	searchCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()

	results := make([][]Track, len(ready))
	failures := make([]error, len(ready))
	var wg sync.WaitGroup
	for i, src := range ready {
		wg.Add(1)
		go func(i int, src *Chain) {
			defer wg.Done()
			started := time.Now()
			tracks, err := src.search(searchCtx, rest, cfg.PerSource, !rank)
			if err != nil {
				if searchCtx.Err() != nil {
					err = searchCtx.Err()
				}
				s.log.Warn("source search failed", "source", src.Def().Name, "reason", failureCode(err.Error()))
				failures[i] = err
				return
			}
			s.log.Debug("source search", "source", src.Def().Name, "count", len(tracks),
				"elapsed", time.Since(started).Round(time.Millisecond))
			results[i] = tracks
		}(i, src)
	}
	wg.Wait()

	for i, src := range ready {
		if failures[i] != nil {
			hints = append(hints, s.failureHint(src.Def(), failures[i]))
		}
	}

	online := s.localize(ctx, concat(results), rank)
	kept := online[:0]
	dropped := 0
	for _, t := range online {
		if !searchableTrack(t) {
			dropped++
			continue
		}
		kept = append(kept, t)
	}
	online = kept
	if dropped > 0 {
		s.log.Debug("online search filtered", "dropped", dropped)
	}

	// localize already deduplicated the results. Cache the initial answer
	// before launching ranking so it cannot overwrite a fast model response.
	all := append(online, hints...)
	s.rememberTrackMetas(online)
	s.cacheSearch(cacheKey, all, hints)
	if !rank || len(online) == 0 || (mode == "all" && len(online) == 1) || s.ai == nil || !s.ai.Enabled(ctx) {
		return s.withLoginHints(all, ready), nil
	}
	ch := make(chan []Track, 1)
	go s.runRank(cacheKey, rest, cfg.EnabledOrdered(), append([]Track(nil), online...), hints, ch)
	if mode == "all" {
		select {
		case ranked := <-ch:
			if len(ranked) > 0 {
				return s.withLoginHints(ranked, ready), nil
			}
		case <-ctx.Done():
		case <-time.After(6 * time.Second):
			s.log.Info("ai ranking continues in background", "query", rest)
		}
	}
	return s.withLoginHints(all, ready), nil
}

// Search-as-you-type produces many keys that are never looked up again.
const maxSearchEntries = 512

func (s *Service) cacheSearch(key string, tracks, hints []Track) {
	if !cacheableHints(hints) {
		return
	}
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	now := time.Now()
	if len(s.searchCache) >= maxSearchEntries {
		var oldest string
		var at time.Time
		for k, e := range s.searchCache {
			if now.Sub(e.at) >= searchTTL {
				delete(s.searchCache, k)
				continue
			}
			if at.IsZero() || e.at.Before(at) {
				oldest, at = k, e.at
			}
		}
		if _, exists := s.searchCache[key]; !exists && len(s.searchCache) >= maxSearchEntries {
			delete(s.searchCache, oldest)
		}
	}
	s.searchCache[key] = searchEntry{at: now, tracks: append([]Track(nil), tracks...)}
}

func selectSources(mode string, defs []sourcecfg.Definition, cfg sourcecfg.Settings) map[string]bool {
	out := map[string]bool{}
	switch mode {
	case "all":
		for _, d := range defs {
			if d.LinkOnly {
				continue
			}
			out[d.Name] = true
		}
	case "first":
		for _, d := range defs {
			if d.LinkOnly || !cfg.Enabled[d.Name] {
				continue
			}
			out[d.Name] = true
			break
		}
	default:
		for _, d := range defs {
			if d.Name == mode {
				out[mode] = true
				break
			}
		}
	}
	return out
}

func (s *Service) localize(ctx context.Context, tracks []Track, forDisplay bool) []Track {
	refs := make([]store.SearchRef, len(tracks))
	for i, t := range tracks {
		refs[i] = store.SearchRef{Source: t.Source, ID: t.ID, CacheKey: rankCacheKey(t.Key())}
	}
	meta, err := s.store.SearchMetadataFor(ctx, refs)
	if err != nil {
		s.log.Warn("search metadata", "err", err)
	}
	out := make([]Track, 0, len(tracks))
	seen := map[string]bool{}
	for i, t := range tracks {
		if lt := meta[i]; lt.ID != "" {
			t = Track{
				Source:   "local",
				ID:       lt.ID,
				Title:    lt.Title,
				Uploader: lt.Artist,
				Duration: int(lt.Duration + 0.5),
			}
		}
		if !seen[t.Key()] {
			seen[t.Key()] = true
			// Display cleanup can remove a cover credit or replace the uploader.
			// The FM version check must see the source's original metadata.
			if forDisplay {
				t = decorate(t, meta[i].Cached)
			}
			out = append(out, t)
		}
	}
	return out
}

// directMatch resolves a pasted URL or a bare id without searching. The hint
// path keeps the same "why is this unusable" behaviour as a normal search.
func (s *Service) directMatch(ctx context.Context, query string) ([]Track, bool) {
	prefix, id, ok := s.ParseRef(query)
	if !ok {
		return nil, false
	}
	return s.directMatchPrefix(ctx, prefix, id)
}

func (s *Service) directMatchPrefix(ctx context.Context, prefix, id string) ([]Track, bool) {
	if prefix == HintPrefix {
		return nil, false
	}
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return nil, false
	}
	def := src.Def()
	localResult := func(lt *store.Track) ([]Track, bool) {
		return []Track{{
			Source:   "local",
			ID:       lt.ID,
			Title:    lt.Title,
			Uploader: lt.ArtistName,
			Duration: int(lt.Duration + 0.5),
		}}, true
	}
	// Legacy rows may store the raw URL as origin_id.
	if s.store != nil {
		if lt, err := s.store.VisibleTrackByOrigin(ctx, def.Name, id); err == nil {
			return localResult(lt)
		}
	}
	id = s.canonicalSourceID(ctx, prefix, id)
	// A pasted URL may already be in the library. Reuse the local row (and its
	// cleaned metadata) without asking the source again.
	if s.store != nil {
		if lt, err := s.store.VisibleTrackByOrigin(ctx, def.Name, id); err == nil {
			return localResult(lt)
		}
	}
	cfg := sourcecfg.Load(ctx, s.store)
	switch {
	case !cfg.Enabled[def.Name]:
		return []Track{hintTrack(def, "已在设置中关闭")}, true
	case s.cooledDown(def.Name):
		return []Track{notice(def, limited)}, true
	}
	meta, err := s.Meta(ctx, prefix, id)
	if err != nil {
		return []Track{s.failureHint(def, err)}, true
	}
	return s.withLoginHints([]Track{meta}, []*Chain{src}), true
}

func orderedDefs(cfg sourcecfg.Settings) []sourcecfg.Definition {
	return cfg.Ordered()
}

func hintTrack(def sourcecfg.Definition, reason string) Track {
	return Track{
		Source: HintSource,
		Prefix: HintPrefix,
		ID:     def.Name,
		Title:  fmt.Sprintf("%s %s", def.Label, reason),
		Hint:   reason,
	}
}

// transientHintTrack is a hint caused by a temporary source failure. It must
// not be cached, so the next search after the cooldown tries the source again.
func transientHintTrack(def sourcecfg.Definition, reason string) Track {
	t := hintTrack(def, reason)
	t.Transient = true
	return t
}

func cacheableHints(hints []Track) bool {
	for _, h := range hints {
		if h.Transient {
			return false
		}
	}
	return true
}

// ShortHintID marks the placeholder entry returned when a client sent an empty
// query.
const ShortHintID = "short"

// ShortQueryHint is the placeholder "song" shown in clients for an empty
// query; clicking it explains what is missing instead of streaming anything.
func ShortQueryHint() Track {
	return Track{
		Source: HintSource,
		Prefix: HintPrefix,
		ID:     ShortHintID,
		Title:  "[提示] 请输入要搜索的关键词",
		Hint:   "请输入要搜索的关键词",
	}
}

// ThrottleHintID marks the placeholder returned when one user has searched too
// many distinct online queries in a row.
const ThrottleHintID = "throttle"

// ThrottleHint stands in for upstream results while a user is over the
// per-user limit. It is transient, so it is never cached.
func ThrottleHint() Track {
	return Track{
		Source:    HintSource,
		Prefix:    HintPrefix,
		ID:        ThrottleHintID,
		Title:     "[提示] 搜索太频繁,请稍后再试",
		Hint:      "搜索太频繁,请稍后再试",
		Transient: true,
	}
}

// QueryReady reports whether q has non-empty query text.
func QueryReady(q string) bool {
	return searchReady(q)
}

// HintText explains why a hint entry exists, using the current settings.
func (s *Service) HintText(ctx context.Context, sourceName string) string {
	if sourceName == ShortHintID {
		return ShortQueryHint().Hint
	}
	if sourceName == ThrottleHintID {
		return ThrottleHint().Hint
	}
	return s.Hint(ctx, sourceName).Title
}

// Hint rebuilds the hint entry for a source that cannot be used right now.
func (s *Service) Hint(ctx context.Context, sourceName string) Track {
	if name, code, ok := strings.Cut(sourceName, ":"); ok {
		if src := s.sourceByName(name); src != nil {
			return notice(src.Def(), code)
		}
	}
	if sourceName == ShortHintID {
		return ShortQueryHint()
	}
	if sourceName == ThrottleHintID {
		return ThrottleHint()
	}
	def, ok := sourcecfg.ByName(sourceName)
	if !ok {
		return Track{Source: HintSource, Prefix: HintPrefix, ID: sourceName, Title: "未知音源", Hint: "未知音源"}
	}
	cfg := sourcecfg.Load(ctx, s.store)
	switch {
	case !cfg.Enabled[def.Name]:
		return hintTrack(def, "已在设置中关闭")
	default:
		return hintTrack(def, "暂时不可用")
	}
}

func (s *Service) cooledDown(name string) bool {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	until, ok := s.cooldown[name]
	return ok && time.Now().Before(until)
}

func (s *Service) setCooldown(name string, d time.Duration) {
	s.cooldownMu.Lock()
	s.cooldown[name] = time.Now().Add(d)
	s.cooldownMu.Unlock()
}

// concat keeps the configured source order: all of source 1, then source 2.
func concat(results [][]Track) []Track {
	var out []Track
	for _, list := range results {
		out = append(out, list...)
	}
	return out
}

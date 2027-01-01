package lyric

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// QueryFor builds the lookup metadata from a track row.
func (s *Service) QueryFor(t store.Track) Query {
	return Query{
		SongID:   t.ID,
		Title:    t.Title,
		Artist:   t.ArtistName,
		Album:    t.AlbumName,
		Duration: int(t.Duration + 0.5),
	}
}

// Search asks every enabled provider and returns merged candidates for the
// admin page. The duration filter is reported through Exact but is not applied
// here, so a wrong-duration candidate can still be previewed and picked.
func (s *Service) Search(ctx context.Context, q Query, limit int) ([]Result, error) {
	settings, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	var out []Result
	var errs []error
	seen := map[string]bool{}
	cooling := 0
	var coolingUntil time.Time
	for _, p := range s.providers(settings) {
		if until, ok := s.coolingUntil(p.Name()); ok {
			cooling++
			if coolingUntil.IsZero() || until.Before(coolingUntil) {
				coolingUntil = until
			}
			continue
		}
		items, err := p.Search(ctx, q, limit)
		if err != nil {
			if limitErr, isLimit := absorbRateLimit(err); isLimit {
				s.noteCooldown(p.Name(), limitErr.RetryAfter)
				cooling++
				if until, ok := s.coolingUntil(p.Name()); ok && (coolingUntil.IsZero() || until.Before(coolingUntil)) {
					coolingUntil = until
				}
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", p.Name(), err))
			continue
		}
		for _, r := range items {
			if r.Content == "" {
				continue
			}
			key := r.Source + ":" + r.RemoteID
			if seen[key] {
				continue
			}
			seen[key] = true
			r.Provider = p.Name()
			r.Exact = durationMatches(q.Duration, r.Duration)
			out = append(out, r)
		}
	}
	sortResults(out, q)
	if len(out) == 0 && cooling > 0 {
		return nil, &CoolingError{Until: coolingUntil}
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// CandidateLimit bounds the candidate list returned for an online song that
// is not in the library yet.
const CandidateLimit = 5

// candidateFetchLimit asks providers for a few more results than the final
// list so duration filtering still leaves enough usable candidates.
const candidateFetchLimit = 8

// SearchCandidates searches configured lyric providers for a song that is not
// in the library yet, optionally including lyrics shipped by the owning source.
// It keeps full lyric content, drops results whose duration differs too much,
// ranks timestamped lyrics first and then by duration proximity, and returns at
// most CandidateLimit entries. Nothing is persisted.
func (s *Service) SearchCandidates(ctx context.Context, q Query, originType, originID string, limit int) ([]Result, error) {
	if limit <= 0 || limit > CandidateLimit {
		limit = CandidateLimit
	}
	var out []Result
	seen := map[string]bool{}
	appendResult := func(r Result) {
		if strings.TrimSpace(r.Content) == "" {
			return
		}
		parsed, err := ParseInput(r.Content)
		if err != nil || strings.TrimSpace(parsed.LRC) == "" {
			return
		}
		r.Content = parsed.LRC
		r.Synced = parsed.Synced
		key := r.Source + "\x00" + r.RemoteID
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, r)
	}
	if strings.TrimSpace(originType) != "" && strings.TrimSpace(originID) != "" && s.sourceLyrics != nil {
		if text, err := s.sourceLyrics(ctx, originType, originID, q.SongID); err == nil {
			appendResult(Result{
				Source: originType, RemoteID: originID,
				Title: q.Title, Artist: q.Artist, Album: q.Album, Duration: q.Duration,
				Synced: IsSynced(text), Exact: true, Content: text, Provider: originType,
			})
		}
	}
	items, err := s.Search(ctx, q, candidateFetchLimit)
	if err == nil {
		for _, r := range items {
			appendResult(r)
		}
	} else if len(out) == 0 {
		return nil, err
	}
	filtered := make([]Result, 0, len(out))
	for _, r := range out {
		if q.Duration > 0 {
			if r.Duration <= 0 || !durationMatches(q.Duration, r.Duration) {
				continue
			}
			r.Exact = true
		}
		filtered = append(filtered, r)
	}
	origin := strings.TrimSpace(originType)
	preferred := func(r Result) bool {
		if origin == "" {
			return false
		}
		return strings.EqualFold(r.Provider, origin) || strings.EqualFold(r.Source, origin)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		// Prefer lyrics from the source the song itself came from. Generic
		// provider priority only orders the fallback candidates.
		if pa, pb := preferred(a), preferred(b); pa != pb {
			return pa
		}
		if a.Synced != b.Synced {
			return a.Synced
		}
		if q.Duration > 0 {
			da, db := absInt(q.Duration-a.Duration), absInt(q.Duration-b.Duration)
			if da != db {
				return da < db
			}
		}
		ax, bx := titleExact(q, a), titleExact(q, b)
		if ax != bx {
			return ax
		}
		return false
	})
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	if filtered == nil {
		filtered = []Result{}
	}
	return filtered, nil
}

type matchScope int

const (
	matchAll matchScope = iota
	matchLocal
	matchOnline
)

// Match picks the best candidate for a track: the owning source first when it
// can ship lyrics with the track, then the providers. Every provider result
// must pass the duration check the user asked for.
func (s *Service) Match(ctx context.Context, t store.Track) (*Result, error) {
	return s.matchWith(ctx, t, matchAll, false)
}

// MatchLocal only asks the local LRCLIB dump. A miss is not a failure: the
// caller marks the track for the online lane.
func (s *Service) MatchLocal(ctx context.Context, t store.Track) (*Result, error) {
	return s.matchWith(ctx, t, matchLocal, false)
}

// MatchOnline skips the local dump; only online lyric plugins are asked.
func (s *Service) MatchOnline(ctx context.Context, t store.Track) (*Result, error) {
	return s.matchWith(ctx, t, matchOnline, false)
}

// MatchSynced looks for a candidate that carries timestamps, so a stored
// plain-text lyric can be upgraded. Providers without a synced version are
// skipped instead of being treated as a hit.
func (s *Service) MatchSynced(ctx context.Context, t store.Track) (*Result, error) {
	return s.matchWith(ctx, t, matchAll, true)
}

func (s *Service) matchWith(ctx context.Context, t store.Track, scope matchScope, syncedOnly bool) (*Result, error) {
	settings, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if scope != matchLocal && t.OriginType != "" && s.sourceLyrics != nil {
		if text, srcErr := s.sourceLyrics(ctx, t.OriginType, t.OriginID, t.ID); srcErr == nil {
			if content, synced := Normalize(text); content != "" && (!syncedOnly || synced) {
				return &Result{
					Source: t.OriginType, RemoteID: t.OriginID,
					Title: t.Title, Artist: t.ArtistName, Duration: int(t.Duration + 0.5),
					Synced: synced, Exact: true, Content: content, Provider: t.OriginType,
				}, nil
			}
		}
	}

	q := s.QueryFor(t)
	providers := s.providers(settings)
	switch scope {
	case matchLocal:
		local := make([]Provider, 0, 1)
		for _, p := range providers {
			if p.Name() == "lrclib-local" {
				local = append(local, p)
			}
		}
		providers = local
	case matchOnline:
		filtered := make([]Provider, 0, len(providers))
		for _, p := range providers {
			if p.Name() != "lrclib-local" {
				filtered = append(filtered, p)
			}
		}
		providers = filtered
	}
	// A track that originated from a plugin source should ask that plugin's
	// own lyrics provider before falling back to generic provider order.
	if origin := strings.TrimSpace(t.OriginType); origin != "" {
		for i, p := range providers {
			if strings.EqualFold(p.Name(), origin) {
				if i > 0 {
					preferred := providers[i]
					copy(providers[1:i+1], providers[0:i])
					providers[0] = preferred
				}
				break
			}
		}
	}
	var (
		errs         []error
		cooling      int
		coolingUntil time.Time
	)
	for _, p := range providers {
		// The dump files many songs under a romanised or translated artist
		// ("Teresa Teng" for 邓丽君); there an identical title and duration are
		// enough. Other providers still need the artist to agree.
		localDump := p.Name() == "lrclib-local"
		baseExact := func(r Result) bool { return localDump && sameBaseTitle(q.Title, r.Title) }
		artistOK := func(r Result) bool {
			return artistMatches(q, r) || baseExact(r)
		}
		// A dump entry is often a different master of the same recording, so a
		// few extra seconds are tolerated there once the base title is identical.
		durationOK := func(r Result) bool {
			if durationMatches(q.Duration, r.Duration) {
				return true
			}
			return baseExact(r) && absInt(q.Duration-r.Duration) <= localTolerance(q.Duration)
		}
		if until, ok := s.coolingUntil(p.Name()); ok {
			cooling++
			if coolingUntil.IsZero() || until.Before(coolingUntil) {
				coolingUntil = until
			}
			continue
		}
		items, pErr := p.Search(ctx, q, matchCandidates)
		if pErr != nil {
			if limitErr, isLimit := absorbRateLimit(pErr); isLimit {
				s.noteCooldown(p.Name(), limitErr.RetryAfter)
				cooling++
				if until, ok := s.coolingUntil(p.Name()); ok && (coolingUntil.IsZero() || until.Before(coolingUntil)) {
					coolingUntil = until
				}
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", p.Name(), pErr))
			continue
		}
		// Prefer an exact title and a compatible artist. A looser title match is
		// only accepted when its duration is within two seconds, which is what
		// keeps a same-name cover from winning. An artist that clearly differs
		// is always rejected: search returns many covers sharing the title.
		var strict, loose *Result
		strictDist, looseDist := 1<<30, 1<<30
		for _, r := range items {
			if r.Content == "" || !durationOK(r) ||
				!titleMatches(q, r) || !artistOK(r) || (syncedOnly && !r.Synced) {
				continue
			}
			dist := absInt(q.Duration - r.Duration)
			candidate := r
			if titleExact(q, r) || baseExact(r) {
				if strict == nil || dist < strictDist {
					strict, strictDist = &candidate, dist
				}
			} else if loose == nil || dist < looseDist {
				loose, looseDist = &candidate, dist
			}
		}
		chosen := strict
		if chosen == nil && loose != nil && (q.Duration <= 0 || looseDist <= 2) {
			chosen = loose
		}
		if chosen != nil {
			chosen.Exact = true
			chosen.Provider = p.Name()
			return chosen, nil
		}
	}
	if cooling > 0 {
		return nil, &CoolingError{Until: coolingUntil}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return nil, nil
}

var bracketRe = regexp.MustCompile(`[\(（\[【].*?[\)）\]】]`)

func normalizeText(s string) string {
	s = bracketRe.ReplaceAllString(s, " ")
	s = textutil.Simplify(s)
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hiragana, r),
			unicode.Is(unicode.Katakana, r), unicode.Is(unicode.Hangul, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func titleMatches(q Query, r Result) bool {
	a, b := normalizeText(q.Title), normalizeText(r.Title)
	if a == "" || b == "" {
		return true
	}
	return strings.Contains(a, b) || strings.Contains(b, a)
}

func titleExact(q Query, r Result) bool {
	a, b := normalizeText(q.Title), normalizeText(r.Title)
	return a != "" && a == b
}

// localTolerance is the dump's duration tolerance: 3% with a 5s floor and a
// 12s cap. Plugin providers keep the stricter durationMatches rule.
func localTolerance(track int) int {
	tol := track / 33
	if tol < 5 {
		tol = 5
	}
	if tol > 12 {
		tol = 12
	}
	return tol
}

// sameBaseTitle reports whether two titles are identical once bracketed
// qualifiers such as "(Album Version)" are dropped. It is the guard for the
// dump's relaxed artist check: a cover cannot win on a merely similar title.
func sameBaseTitle(a, b string) bool {
	x, y := normalizeText(stripBrackets(a)), normalizeText(stripBrackets(b))
	return x != "" && x == y
}

func artistMatches(q Query, r Result) bool {
	if q.Artist == "" || r.Artist == "" {
		return true
	}
	// Providers sometimes add a songwriter to a solo credit. Preserve the
	// existing containment fallback there, but require all named duet singers.
	if len(textutil.ArtistParts(q.Artist)) > 1 {
		return textutil.ArtistKey(q.Artist) == textutil.ArtistKey(r.Artist)
	}
	a, b := normalizeText(q.Artist), normalizeText(r.Artist)
	if a == "" || b == "" {
		return true
	}
	return strings.Contains(a, b) || strings.Contains(b, a)
}

// durationMatches is the contract the user asked for: a provider result is
// only trusted when its duration is close to the local file. The tolerance is
// 2% with a 3s floor, capped at 10s so an unrelated long track cannot slip in.
func durationMatches(track, provider int) bool {
	if track <= 0 || provider <= 0 {
		return false
	}
	diff := absInt(track - provider)
	tol := track / 50
	if tol < 3 {
		tol = 3
	}
	if tol > 10 {
		tol = 10
	}
	return diff <= tol
}

func sortResults(out []Result, q Query) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Exact != b.Exact {
			return a.Exact
		}
		// Among equally close candidates the timestamped lyric ranks first, so
		// the match dialog puts a usable (seekable) lyric on top.
		if a.Synced != b.Synced {
			return a.Synced
		}
		ax, bx := titleExact(q, a), titleExact(q, b)
		if ax != bx {
			return ax
		}
		da, db := absInt(q.Duration-a.Duration), absInt(q.Duration-b.Duration)
		return da < db
	})
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

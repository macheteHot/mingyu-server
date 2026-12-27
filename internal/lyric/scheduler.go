package lyric

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// Status reports the background matcher's current or last run.
func (s *Service) Status() Stats {
	s.mu.Lock()
	out := s.stats
	out.Running = s.running
	lastRun := s.lastRunAt
	s.mu.Unlock()
	if !lastRun.IsZero() {
		out.LastRun = lastRun.UTC().Format(time.RFC3339)
	}
	out.Cooldowns = s.cooldownSnapshot()
	return out
}

// Sweeps, timestamp upgrades and explicit requests share one provider slot.
func (s *Service) beginSweep() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	s.stats = Stats{Running: true}
	return true
}

func (s *Service) finishSweep() {
	s.mu.Lock()
	s.running = false
	s.stats.Running = false
	s.lastRunAt = time.Now()
	s.mu.Unlock()
	// A manual request may have arrived between our final checkpoint and release.
	if len(s.rematches) > 0 {
		s.signalRematch()
	}
}

// StartBackfill queues another pass. retryMissing puts previously "missing"
// tracks back in the queue. It returns false when a run is already in flight.
func (s *Service) StartBackfill(ctx context.Context, retryMissing bool) bool {
	if !s.beginSweep() {
		return false
	}
	go s.runBackfill(ctx, retryMissing, 0)
	return true
}

// runBackfill processes both background queues until they are empty, the run
// limit is hit or ctx is cancelled. Lookup comes first: only lyrics that exist
// can be translated.
func (s *Service) runBackfill(ctx context.Context, retryMissing bool, max int) {
	defer s.finishSweep()

	if retryMissing {
		if n, err := s.st.ResetMissingLyrics(ctx); err != nil {
			s.setError(err)
		} else if n > 0 {
			s.log.Info("lyrics: queued previously missing tracks", "count", n)
		}
	}

	settings, err := s.Settings(ctx)
	if err != nil {
		s.setError(err)
		return
	}
	if s.sourceLyrics != nil || len(s.providers(settings)) > 0 || (s.lrclibLocal != nil && !settings.providerDisabled["lrclib-local"]) {
		s.matchPending(ctx, max)
	}
	if !settings.Translate || s.translator == nil || !s.translator.Enabled(ctx) {
		return
	}
	quota := autoTranslateBatch
	if max == 0 {
		// A manual run may translate everything it finds.
		quota = 0
	}
	s.translatePending(ctx, quota)
}

// StartSyncedRefetch upgrades stored plain-text lyrics to timestamped ones. It
// returns false when a run is already in flight.
func (s *Service) StartSyncedRefetch(ctx context.Context) bool {
	if !s.beginSweep() {
		return false
	}

	go s.runSyncedRefetch(ctx)
	return true
}

// runSyncedRefetch walks every track whose lyric has no timestamps and asks the
// providers for a synced version. A hit replaces the text; a miss keeps the old
// lyric untouched, so a plain-text lyric is never replaced by another plain-text
// one. Local-dump hits are free, so the provider pacing only applies otherwise.
func (s *Service) runSyncedRefetch(ctx context.Context) {
	defer s.finishSweep()

	tracks, err := s.st.UnsyncedLyrics(ctx, 100000)
	if err != nil {
		s.setError(err)
		return
	}
	for _, t := range tracks {
		if ctx.Err() != nil {
			return
		}
		if s.serviceRequests(ctx, t.ID) || !s.claimTrack(t.ID) {
			continue
		}
		s.setCurrent(t, "resync")
		s.mu.Lock()
		s.stats.Scanned++
		s.mu.Unlock()

		res, matchErr := s.MatchSynced(ctx, t)
		local := false
		switch {
		case matchErr != nil:
			if _, cooling := asCooling(matchErr); cooling {
				// Retry from the same place once the provider is usable again.
				s.log.Info("lyrics: waiting for provider cooldown", "err", matchErr)
				s.releaseTrack(t.ID)
				s.clearCurrent()
				return
			}
			s.log.Debug("lyrics: timestamped lookup failed", "id", t.ID, "title", t.Title, "err", matchErr)
			s.recordMatch(t, store.LyricMatch{Result: "failed", Detail: matchErr.Error()})
			s.mu.Lock()
			s.stats.Failed++
			s.mu.Unlock()
		case res == nil:
			s.recordMatch(t, store.LyricMatch{Result: "no-synced", Detail: "no timestamped result"})
			s.mu.Lock()
			s.stats.Kept++
			s.mu.Unlock()
		default:
			local = res.Local
			if applyErr := s.Apply(ctx, t, *res); applyErr != nil {
				s.log.Warn("lyrics: applying timestamped match", "id", t.ID, "title", t.Title, "err", applyErr)
				s.recordMatch(t, store.LyricMatch{Provider: res.Provider, Local: res.Local,
					Source: res.Source, RemoteID: res.RemoteID, Result: "failed", Detail: applyErr.Error()})
				s.mu.Lock()
				s.stats.Failed++
				s.mu.Unlock()
				break
			}
			s.setCurrent(t, "share")
			s.Share(ctx, t.ID)
			s.log.Info("lyrics: upgraded to timestamps", "id", t.ID, "title", t.Title,
				"source", res.Source, "local", res.Local)
			s.recordMatch(t, store.LyricMatch{Provider: res.Provider, Local: res.Local,
				Source: res.Source, RemoteID: res.RemoteID, Result: "matched",
				DurationDiff: absInt(int(t.Duration+0.5) - res.Duration)})
			s.mu.Lock()
			s.stats.Replaced++
			s.stats.Found++
			s.mu.Unlock()
		}
		s.releaseTrack(t.ID)
		s.clearCurrent()

		if local {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(providerGap):
		}
	}
}

// matchPending runs the two lanes in order: the local dump first, then only
// the tracks it marked as misses. Online requests never delay a local lookup.
func (s *Service) matchPending(ctx context.Context, max int) {
	if s.lrclibLocal != nil && s.lrclibLocal.available() {
		s.matchLocalPending(ctx)
		if ctx.Err() != nil {
			return
		}
	} else {
		s.markLocalLaneMiss(ctx)
	}
	s.matchOnlinePending(ctx, max)
}

// markLocalLaneMiss advances pending tracks past the local lane when no
// LRCLIB dump is configured, so the plugin lane can pick them up.
func (s *Service) markLocalLaneMiss(ctx context.Context) {
	seen := map[string]bool{}
	for {
		if ctx.Err() != nil {
			return
		}
		s.serviceRequests(ctx, "")
		tracks, err := s.st.LocalPendingLyrics(ctx, localWorkers*10)
		if err != nil {
			s.setError(err)
			return
		}
		n := 0
		for _, t := range tracks {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			if err := s.st.SetLyricLocal(ctx, t.ID, "miss"); err == nil {
				n++
			}
		}
		if n == 0 {
			return
		}
	}
}

// matchLocalPending drains every unchecked track through the local dump. Misses
// are marked so the online lane can pick them; they are not marked "missing"
// here.
func (s *Service) matchLocalPending(ctx context.Context) {
	seen := map[string]bool{}
	for {
		if ctx.Err() != nil {
			return
		}
		s.serviceRequests(ctx, "")
		tracks, err := s.st.LocalPendingLyrics(ctx, localWorkers*10)
		if err != nil {
			s.setError(err)
			return
		}
		pending := make([]store.Track, 0, len(tracks))
		for _, t := range tracks {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			pending = append(pending, t)
		}
		if len(pending) == 0 {
			return
		}
		sem := make(chan struct{}, localWorkers)
		var wg sync.WaitGroup
		for _, t := range pending {
			wg.Add(1)
			sem <- struct{}{}
			go func(t store.Track) {
				defer wg.Done()
				defer func() { <-sem }()
				s.processLocalOne(ctx, t)
			}(t)
		}
		wg.Wait()
	}
}

// matchOnlinePending processes only tracks the local lane marked as misses.
// max 0 means unbounded (a manual run); otherwise the sweep stops after max.
func (s *Service) matchOnlinePending(ctx context.Context, max int) {
	seen := map[string]bool{}
	scanned := 0
	for {
		if ctx.Err() != nil {
			return
		}
		if max > 0 && scanned >= max {
			return
		}
		tracks, err := s.st.OnlinePendingLyrics(ctx, 10)
		if err != nil {
			s.setError(err)
			return
		}
		progressed := false
		for _, t := range tracks {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			progressed = true
			scanned++
			if s.serviceRequests(ctx, t.ID) {
				continue
			}
			stop, local := s.processOne(ctx, t)
			if stop {
				return
			}
			if local {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(providerGap):
			}
			if max > 0 && scanned >= max {
				return
			}
		}
		if !progressed {
			return
		}
	}
}

// setCurrent records the track the worker is working on, for the SSE progress.
func (s *Service) setCurrent(t store.Track, phase string) {
	s.mu.Lock()
	s.stats.CurrentTitle = t.Title
	s.stats.CurrentArtist = t.ArtistName
	s.stats.CurrentPhase = phase
	s.mu.Unlock()
}

func (s *Service) clearCurrent() {
	s.mu.Lock()
	s.stats.CurrentTitle = ""
	s.stats.CurrentArtist = ""
	s.stats.CurrentPhase = ""
	s.mu.Unlock()
}

func (s *Service) setError(err error) {
	s.log.Warn("lyrics backfill", "err", err)
	s.mu.Lock()
	s.stats.LastError = err.Error()
	s.mu.Unlock()
}

// Start launches the background workers. Lyrics are matched from a wake
// queue rather than a periodic timer: startup, Enqueue, playback requests and
// saved settings wake the worker immediately.
func (s *Service) Start(ctx context.Context) {
	go s.runRematches(ctx)
	go s.runTranslationQueue(ctx)
	go func() {
		s.migrateLegacyLyrics(ctx)
		s.backfillTranslationStates(ctx)
		s.signalBackfill()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.backfillWake:
			}
			for ctx.Err() == nil {
				if !s.beginSweep() {
					// Explicit rematch or another sweep owns the provider slot;
					// wait briefly and retry the queued work.
					select {
					case <-ctx.Done():
						return
					case <-time.After(100 * time.Millisecond):
					}
					continue
				}
				before := s.pendingLyricCount(ctx)
				s.runBackfill(ctx, false, s.onlineBatch())
				after := s.pendingLyricCount(ctx)
				if after == 0 || after >= before {
					break
				}
			}
		}
	}()
}

func (s *Service) pendingLyricCount(ctx context.Context) int {
	counts, err := s.st.LyricCounts(ctx)
	if err != nil {
		return 0
	}
	return counts[store.LyricPending] + counts[store.LyricNone]
}

// migrateLegacyLyrics converts pre-i18n merged bilingual rows into a
// monolingual source lyric plus a language layer. It is idempotent and runs
// once per startup before translation state backfill.
func (s *Service) migrateLegacyLyrics(ctx context.Context) {
	total := 0
	for {
		if ctx.Err() != nil {
			return
		}
		rows, err := s.st.LyricsWithoutSourceLang(ctx, 100)
		if err != nil {
			s.log.Warn("lyrics: legacy migration read", "err", err)
			return
		}
		if len(rows) == 0 {
			break
		}
		for _, l := range rows {
			if migrateErr := s.migrateLegacyLyric(ctx, l); migrateErr != nil {
				s.log.Warn("lyrics: legacy migrate", "id", l.TrackID, "err", migrateErr)
				_ = s.st.SetLyricSourceLang(ctx, l.TrackID, LangUnd)
				continue
			}
			total++
		}
	}
	if total > 0 {
		s.log.Info("lyrics: migrated legacy lyric rows", "count", total)
	}
}

func (s *Service) migrateLegacyLyric(ctx context.Context, l store.Lyric) error {
	content := l.Content
	translationContent := ""
	translationLang := ""
	sourceLang := DetectLanguage(content)
	if _, transLines, _ := SplitLayers(content); len(transLines) > 0 {
		if mainOnly := strings.TrimSpace(MainLyrics(content)); mainOnly != "" {
			content = mainOnly + "\n"
		}
		translationContent = TranslationLyrics(l.Content)
		if translationContent != "" {
			translationLang = DetectLanguage(translationContent)
			if translationLang == "" || translationLang == LangUnd {
				translationLang = LangZhHans
			}
		}
		sourceLang = DetectLanguage(content)
	}
	if sourceLang == "" {
		sourceLang = LangUnd
	}
	if content == l.Content && l.SourceLang == "" {
		// Single-language rows only need their detected language persisted;
		// avoid a full SaveLyric transaction/history check per row.
		return s.st.SetLyricSourceLang(ctx, l.TrackID, sourceLang)
	}
	if content != l.Content || l.SourceLang == "" {
		next := l
		next.Content = content
		next.SourceLang = sourceLang
		next.HistoryNote = ""
		if translationContent != "" {
			next.Translated = true
			next.TranslationState = "translated"
			if next.TranslationOrigin == "" {
				next.TranslationOrigin = l.Origin
			}
		}
		if err := s.st.SaveLyric(ctx, next); err != nil {
			return err
		}
	}
	if translationContent != "" && translationLang != "" {
		if existing, err := s.st.LyricTranslation(ctx, l.TrackID, translationLang); err != nil {
			return err
		} else if existing == nil || existing.SourceVersion != l.Version {
			saved, err := s.st.Lyric(ctx, l.TrackID)
			if err != nil || saved == nil {
				return err
			}
			origin := l.TranslationOrigin
			if origin == "" {
				origin = l.Origin
			}
			if err := s.st.SaveLyricTranslation(ctx, store.LyricTranslation{
				TrackID: l.TrackID, Lang: translationLang, Content: translationContent,
				State: store.LyricTranslationReady, Origin: origin,
				SourceVersion: saved.Version,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// backfillTranslationStates derives the stored badge for rows written before
// the column existed. It runs once per start and finds nothing afterwards.
func (s *Service) backfillTranslationStates(ctx context.Context) {
	total := 0
	for {
		if ctx.Err() != nil {
			return
		}
		rows, err := s.st.LyricsWithoutTranslationState(ctx, 200)
		if err != nil || len(rows) == 0 {
			if err != nil {
				s.log.Warn("lyrics: cannot backfill translation states", "err", err)
			}
			break
		}
		for _, l := range rows {
			if err := s.st.SetLyricTranslationState(ctx, l.TrackID, translationState(l.Content, l.Translated)); err != nil {
				s.log.Warn("lyrics: cannot backfill translation state", "id", l.TrackID, "err", err)
				return
			}
			total++
		}
	}
	if total > 0 {
		s.log.Info("lyrics: backfilled translation states", "count", total)
	}
}

// onlineBatch bounds the online lane of one automatic sweep. The local lane is
// always unbounded; the online lane is wider with a dump because the dump
// already filtered most tracks, but it still paces each request.
func (s *Service) onlineBatch() int {
	if s.lrclibLocal != nil && s.lrclibLocal.available() {
		return autoOnlineBatch
	}
	return autoBatch
}

// Uploads may trigger translation outside a sweep. Never run two jobs on the
// same track, even when local lookups are processed by multiple workers.
func (s *Service) claimTrack(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.working[id] {
		return false
	}
	s.working[id] = true
	return true
}

func (s *Service) releaseTrack(id string) {
	s.mu.Lock()
	delete(s.working, id)
	s.mu.Unlock()
}

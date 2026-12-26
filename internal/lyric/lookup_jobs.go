package lyric

import (
	"context"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func (s *Service) recordMatch(t store.Track, m store.LyricMatch) {
	m.TrackID, m.Title, m.Artist = t.ID, t.Title, t.ArtistName
	if err := s.st.RecordLyricMatch(context.Background(), m); err != nil {
		s.log.Warn("lyric match record", "id", t.ID, "err", err)
	}
}

// processLocalOne is the local lane: only the SQLite dump is asked. A miss
// writes the marker and returns; it must not touch the online providers.
func (s *Service) processLocalOne(ctx context.Context, t store.Track) {
	if !s.claimTrack(t.ID) {
		return
	}
	defer s.releaseTrack(t.ID)
	s.mu.Lock()
	s.stats.Scanned++
	s.mu.Unlock()
	s.setCurrent(t, "local")
	defer s.clearCurrent()

	if shared := s.findSiblingLyric(ctx, t); shared != nil {
		s.setCurrent(t, "share")
		if err := s.saveLyric(ctx, t.ID, shared.Content, shared.Source, shared.RemoteID, shared.Translated, DecodeWords(shared.WordTiming)); err == nil {
			_ = s.st.SetLyricLocal(ctx, t.ID, "hit")
			s.mu.Lock()
			s.stats.Shared++
			s.mu.Unlock()
			s.log.Info("lyrics: shared from duplicate", "id", t.ID, "title", t.Title)
			s.recordMatch(t, store.LyricMatch{Provider: "share", Local: true, Source: shared.Source,
				RemoteID: shared.RemoteID, Result: "shared", Detail: "copied from a duplicate"})
			return
		}
	}

	res, err := s.MatchLocal(ctx, t)
	if err != nil {
		s.log.Debug("lyrics: local lookup failed", "id", t.ID, "title", t.Title, "err", err)
		_ = s.st.SetLyricLocal(ctx, t.ID, "miss")
		s.recordMatch(t, store.LyricMatch{Provider: "lrclib-local", Result: "failed", Detail: err.Error()})
		return
	}
	if res != nil && (res.Instrumental || res.Source == SourceInstrumental) {
		// Pure-music status is community-voted now; do not store the legacy
		// fixed placeholder lyric from providers.
		res = nil
	}
	if res == nil {
		_ = s.st.SetLyricLocal(ctx, t.ID, "miss")
		s.recordMatch(t, store.LyricMatch{Provider: "lrclib-local", Result: "local-miss",
			Detail: "not in the local dump"})
		return
	}
	if applyErr := s.Apply(ctx, t, *res); applyErr != nil {
		s.log.Warn("lyrics: applying local match", "id", t.ID, "title", t.Title, "err", applyErr)
		_ = s.st.SetLyricLocal(ctx, t.ID, "miss")
		s.recordMatch(t, store.LyricMatch{Provider: res.Provider, Local: true, Source: res.Source,
			RemoteID: res.RemoteID, Result: "failed", Detail: applyErr.Error()})
		return
	}
	_ = s.st.SetLyricLocal(ctx, t.ID, "hit")
	s.setCurrent(t, "share")
	s.Share(ctx, t.ID)
	s.log.Info("lyrics: matched", "id", t.ID, "title", t.Title, "source", res.Source, "local", true)
	s.recordMatch(t, store.LyricMatch{Provider: res.Provider, Local: true, Source: res.Source,
		RemoteID: res.RemoteID, Result: "matched",
		DurationDiff: absInt(int(t.Duration+0.5) - res.Duration)})
	s.mu.Lock()
	s.stats.Found++
	s.mu.Unlock()
}

func (s *Service) processOne(ctx context.Context, t store.Track) (stop, local bool) {
	if !s.claimTrack(t.ID) {
		return false, true
	}
	defer s.releaseTrack(t.ID)
	s.mu.Lock()
	s.stats.Scanned++
	s.mu.Unlock()
	s.setCurrent(t, "match")
	defer s.clearCurrent()

	// A local duplicate that already has lyrics is cheaper and safer than a
	// provider call, and it works even while a provider is throttling us.
	if shared := s.findSiblingLyric(ctx, t); shared != nil {
		s.setCurrent(t, "share")
		if err := s.saveLyric(ctx, t.ID, shared.Content, shared.Source, shared.RemoteID, shared.Translated, DecodeWords(shared.WordTiming)); err == nil {
			s.mu.Lock()
			s.stats.Shared++
			s.mu.Unlock()
			s.log.Info("lyrics: shared from duplicate", "id", t.ID, "title", t.Title)
			s.recordMatch(t, store.LyricMatch{Provider: "share", Local: true, Source: shared.Source,
				RemoteID: shared.RemoteID, Result: "shared", Detail: "copied from a duplicate"})
			return false, true
		}
	}

	res, err := s.MatchOnline(ctx, t)
	if err == nil && res != nil && (res.Instrumental || res.Source == SourceInstrumental) {
		res = nil
	}
	switch {
	case err != nil:
		if _, cooling := asCooling(err); cooling {
			// The track keeps its state and is retried when the provider is
			// usable again; the sweep pauses instead of hammering.
			s.log.Info("lyrics: waiting for provider cooldown", "err", err)
			return true, false
		}
		s.log.Debug("lyrics: lookup failed", "id", t.ID, "title", t.Title, "err", err)
		_ = s.st.SetLyricState(ctx, t.ID, store.LyricFailed, "")
		s.recordMatch(t, store.LyricMatch{Result: "failed", Detail: err.Error()})
		s.mu.Lock()
		s.stats.Failed++
		s.mu.Unlock()
	case res == nil:
		_ = s.st.SetLyricState(ctx, t.ID, store.LyricMissing, "")
		s.recordMatch(t, store.LyricMatch{Result: "missing", Detail: "no usable result"})
		s.mu.Lock()
		s.stats.Missing++
		s.mu.Unlock()
	default:
		if applyErr := s.Apply(ctx, t, *res); applyErr != nil {
			s.log.Warn("lyrics: applying", "id", t.ID, "title", t.Title, "err", applyErr)
			_ = s.st.SetLyricState(ctx, t.ID, store.LyricFailed, "")
			s.recordMatch(t, store.LyricMatch{Provider: res.Provider, Local: res.Local,
				Source: res.Source, RemoteID: res.RemoteID, Result: "failed", Detail: applyErr.Error()})
			s.mu.Lock()
			s.stats.Failed++
			s.mu.Unlock()
			return false, res.Local
		}
		s.setCurrent(t, "share")
		s.Share(ctx, t.ID)
		s.log.Info("lyrics: matched", "id", t.ID, "title", t.Title, "source", res.Source, "local", res.Local)
		s.recordMatch(t, store.LyricMatch{Provider: res.Provider, Local: res.Local, Source: res.Source,
			RemoteID: res.RemoteID, Result: "matched",
			DurationDiff: absInt(int(t.Duration+0.5) - res.Duration)})
		s.mu.Lock()
		s.stats.Found++
		s.mu.Unlock()
		return false, res.Local
	}
	return false, false
}

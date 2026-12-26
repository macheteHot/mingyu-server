package lyric

import (
	"context"
	"errors"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// SetUserInstrumental stores userID's vote on whether the track is pure music.
// Repeated calls replace the same vote. The majority vote becomes the default
// for users who have not voted; a caller's own vote always wins for that caller.
func (s *Service) SetUserInstrumental(ctx context.Context, trackID, userID string, instrumental bool) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("缺少用户")
	}
	if _, err := s.st.Track(ctx, trackID); err != nil {
		return err
	}
	return s.st.SetLyricInstrumentalVote(ctx, trackID, userID, instrumental)
}

// ConsensusInstrumental returns the strict majority vote and whether one
// exists. An empty or tied vote has no consensus.
func ConsensusInstrumental(votes []store.LyricInstrumentalVote) (instrumental bool, decided bool) {
	yes, no := 0, 0
	for _, vote := range votes {
		if vote.Instrumental {
			yes++
		} else {
			no++
		}
	}
	switch {
	case yes > no:
		return true, true
	case no > yes:
		return false, true
	default:
		return false, false
	}
}

func effectiveInstrumental(votes []store.LyricInstrumentalVote, userID, override string, fallback bool) bool {
	if strings.TrimSpace(userID) != "" {
		for _, vote := range votes {
			if vote.UserID == userID {
				return vote.Instrumental
			}
		}
	}
	if value, decided := ConsensusInstrumental(votes); decided {
		return value
	}
	switch strings.TrimSpace(override) {
	case "instrumental":
		return true
	case "not_instrumental":
		return false
	}
	return fallback
}

// EffectiveInstrumentalFor returns the instrumental state for userID: their own
// vote when present, otherwise the majority vote, then the admin override, then
// the stored lyric's instrumental source.
func (s *Service) EffectiveInstrumentalFor(ctx context.Context, trackID, userID string) (bool, error) {
	votes, err := s.st.LyricInstrumentalVotes(ctx, trackID)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(userID) != "" {
		for _, vote := range votes {
			if vote.UserID == userID {
				return vote.Instrumental, nil
			}
		}
	}
	if value, decided := ConsensusInstrumental(votes); decided {
		return value, nil
	}
	override, err := s.st.InstrumentalOverride(ctx, trackID)
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(override) {
	case "instrumental":
		return true, nil
	case "not_instrumental":
		return false, nil
	}
	stored, err := s.st.Lyric(ctx, trackID)
	if err != nil {
		return false, err
	}
	return stored != nil && stored.Source == SourceInstrumental, nil
}

// EffectiveInstrumentalMap computes the state for many tracks in batch.
// fallback maps track id to the stored lyric fallback (source == instrumental).
func (s *Service) EffectiveInstrumentalMap(ctx context.Context, userID string, fallback map[string]bool) (map[string]bool, error) {
	out := make(map[string]bool, len(fallback))
	if len(fallback) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(fallback))
	for id := range fallback {
		ids = append(ids, id)
	}
	votes, err := s.st.LyricInstrumentalVotesForTracks(ctx, ids)
	if err != nil {
		return nil, err
	}
	overrides, err := s.st.InstrumentalOverridesForTracks(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = effectiveInstrumental(votes[id], userID, overrides[id], fallback[id])
	}
	return out, nil
}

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

func effectiveInstrumental(votes []store.LyricInstrumentalVote, userID string) bool {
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
	return false
}

// EffectiveInstrumentalFor returns the instrumental state for userID: their own
// vote when present, otherwise the strict majority vote, otherwise false.
// Stored lyrics and the high-precision override table do not participate.
func (s *Service) EffectiveInstrumentalFor(ctx context.Context, trackID, userID string) (bool, error) {
	votes, err := s.st.LyricInstrumentalVotes(ctx, trackID)
	if err != nil {
		return false, err
	}
	return effectiveInstrumental(votes, userID), nil
}

// EffectiveInstrumentalMap computes the state for many tracks in batch.
func (s *Service) EffectiveInstrumentalMap(ctx context.Context, userID string, trackIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(trackIDs))
	if len(trackIDs) == 0 {
		return out, nil
	}
	votes, err := s.st.LyricInstrumentalVotesForTracks(ctx, trackIDs)
	if err != nil {
		return nil, err
	}
	for _, id := range trackIDs {
		out[id] = effectiveInstrumental(votes[id], userID)
	}
	return out, nil
}

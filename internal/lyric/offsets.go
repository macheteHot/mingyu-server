package lyric

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const maxOffsetMs = 60000

var (
	ErrNoLyrics         = errors.New("没有歌词")
	ErrUnsyncedLyrics   = errors.New("歌词没有时间轴")
	ErrOffsetOutOfRange = errors.New("偏移超出范围")
)

// SetUserOffset stores userID's absolute target offset as their vote and
// recomputes the shared [offset:...] consensus written to the sidecar/cache.
// Users with their own vote hear it immediately; everyone else follows the
// consensus. Repeated calls update the same vote rather than accumulating.
func (s *Service) SetUserOffset(ctx context.Context, trackID, userID string, offsetMs int64) (*store.Lyric, error) {
	if offsetMs < -maxOffsetMs || offsetMs > maxOffsetMs {
		return nil, ErrOffsetOutOfRange
	}
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("缺少用户")
	}
	s.offsetMu.Lock()
	defer s.offsetMu.Unlock()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	current, err := s.getLocked(ctx, trackID)
	if err != nil {
		return nil, err
	}
	if current == nil || strings.TrimSpace(current.Content) == "" {
		return nil, ErrNoLyrics
	}
	if !current.Synced {
		return nil, ErrUnsyncedLyrics
	}
	if err := s.st.SetLyricOffset(ctx, trackID, userID, offsetMs); err != nil {
		return nil, err
	}
	votes, err := s.st.LyricOffsets(ctx, trackID)
	if err != nil {
		return nil, err
	}
	consensus := ConsensusOffset(votes)
	currentOffset := OffsetMs(current.Content)
	if consensus != currentOffset {
		updated := AddOffset(current.Content, int(consensus-currentOffset))
		words := DecodeWords(current.WordTiming)
		if err := s.saveLyricMetaLocked(ctx, trackID, updated, current.Source, current.RemoteID,
			current.Origin, current.TranslationOrigin, current.ManualBy, "",
			current.Translated, matchWords(updated, words)); err != nil {
			return nil, err
		}
	}
	return s.st.Lyric(ctx, trackID)
}

// EffectiveOffsetFor returns the offset that applies to userID for a stored
// lyric: the user's own vote when present, otherwise the shared [offset:...]
// consensus. A nil lyric has no offset.
func (s *Service) EffectiveOffsetFor(ctx context.Context, stored *store.Lyric, userID string) (int64, error) {
	if stored == nil {
		return 0, nil
	}
	if strings.TrimSpace(userID) != "" {
		vote, err := s.st.LyricOffsetForUser(ctx, stored.TrackID, userID)
		if err != nil {
			return 0, err
		}
		if vote != nil {
			return vote.OffsetMs, nil
		}
	}
	return OffsetMs(stored.Content), nil
}

// EffectiveOffset loads a track's lyric and returns the offset for userID.
func (s *Service) EffectiveOffset(ctx context.Context, trackID, userID string) (int64, error) {
	stored, err := s.st.Lyric(ctx, trackID)
	if err != nil || stored == nil {
		return 0, err
	}
	return s.EffectiveOffsetFor(ctx, stored, userID)
}

// ConsensusOffset returns the shared offset from all user votes: the median.
// Using ranks instead of means means one or two extreme votes cannot pull the
// shared offset away from the majority; even counts use the midpoint of the
// two middle votes.
func ConsensusOffset(votes []store.LyricOffset) int64 {
	if len(votes) == 0 {
		return 0
	}
	values := make([]int64, len(votes))
	for i, vote := range votes {
		values[i] = vote.OffsetMs
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return medianInt64(values)
}

func medianInt64(sorted []int64) int64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

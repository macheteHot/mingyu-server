package apiv1

import (
	"context"
	"sync"
	"time"
)

// PlaybackEventStore records idempotent scrobble/playback events. The unique
// key is (userID, eventID); a repeated event returns duplicate=true and must
// not overwrite the original record or increment play counts again.
type PlaybackEventStore interface {
	RecordPlaybackEvent(ctx context.Context, userID, eventID, songID string, completed bool, playedAt time.Time, listenedMs int64) (duplicate bool, err error)
}

type playbackEventKey struct {
	userID  string
	eventID string
}

type playbackEventRecord struct {
	songID     string
	completed  bool
	playedAt   time.Time
	listenedMs int64
}

type memoryEventStore struct {
	mu     sync.Mutex
	events map[playbackEventKey]playbackEventRecord
}

// NewMemoryEventStore returns a concurrency-safe in-memory event store for
// tests and single-process development.
func NewMemoryEventStore() PlaybackEventStore {
	return &memoryEventStore{events: map[playbackEventKey]playbackEventRecord{}}
}

func (m *memoryEventStore) RecordPlaybackEvent(_ context.Context, userID, eventID, songID string, completed bool, playedAt time.Time, listenedMs int64) (bool, error) {
	key := playbackEventKey{userID: userID, eventID: eventID}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.events[key]; exists {
		return true, nil
	}
	m.events[key] = playbackEventRecord{
		songID:     songID,
		completed:  completed,
		playedAt:   playedAt.UTC(),
		listenedMs: listenedMs,
	}
	return false, nil
}

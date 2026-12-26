package online

import (
	"sync"
	"time"
)

// Online searches are expensive: each one fans out to plugins. Clients search
// while the user types ("夜", "夜曲"), so the server allows a short burst per
// user and then paces the rest. A cached query never costs a token, so
// repeated searches for the same word stay instant.
const (
	throttleBurst  = 6
	throttleRefill = 2 * time.Second
	// Idle buckets are pruned once there are this many, so a long-running
	// server does not keep one entry per user forever.
	throttlePruneSize = 256
	throttleIdle      = 10 * time.Minute
)

type throttleBucket struct {
	tokens float64
	at     time.Time
}

// searchThrottle is a per-user token bucket. It is safe for concurrent use.
type searchThrottle struct {
	mu      sync.Mutex
	buckets map[string]*throttleBucket
	now     func() time.Time
}

func newSearchThrottle() *searchThrottle {
	return &searchThrottle{
		buckets: map[string]*throttleBucket{},
		now:     time.Now,
	}
}

// allow reports whether user may run one more upstream search. An empty user
// means no accounting (background jobs, tests).
func (t *searchThrottle) allow(user string) bool {
	if t == nil || user == "" {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	if len(t.buckets) >= throttlePruneSize {
		for key, b := range t.buckets {
			if now.Sub(b.at) > throttleIdle {
				delete(t.buckets, key)
			}
		}
	}
	b, ok := t.buckets[user]
	if !ok {
		b = &throttleBucket{tokens: throttleBurst, at: now}
		t.buckets[user] = b
	} else {
		b.tokens += now.Sub(b.at).Seconds() / throttleRefill.Seconds()
		if b.tokens > throttleBurst {
			b.tokens = throttleBurst
		}
		b.at = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

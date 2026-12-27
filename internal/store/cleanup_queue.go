package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	CleanupPriorityPlaying     = 0
	CleanupPriorityInteractive = 1
	CleanupPriorityBackground  = 20
)

// CleanupQueueItem is one queued cleanup entry paired with its current track.
type CleanupQueueItem struct {
	Track     Track
	Priority  int
	Attempts  int
	QueuedAt  string
	LastError string
	NextAt    string
}

type cleanupQueueRef struct {
	trackID   string
	priority  int
	attempts  int
	queuedAt  string
	lastError string
	nextAt    string
}

// EnqueueCleanupTrack queues a track with at least the given priority. Lower
// numbers run first. Locked/missing tracks are left untouched.
func (s *Store) EnqueueCleanupTrack(ctx context.Context, trackID string, priority int) error {
	if priority < CleanupPriorityPlaying {
		priority = CleanupPriorityPlaying
	}
	_, err := s.db.ExecContext(ctx, `
		insert into cleanup_queue (track_id, priority, queued_at, attempts, last_error, next_at)
		select id, ?, ?, 0, '', '' from track
		 where id = ? and missing = 0 and locked = 0 and file_path <> ''
		on conflict(track_id) do update set
		  priority = min(cleanup_queue.priority, excluded.priority),
		  queued_at = case when excluded.priority < cleanup_queue.priority then excluded.queued_at else cleanup_queue.queued_at end,
		  next_at = case when excluded.priority < cleanup_queue.priority then '' else cleanup_queue.next_at end`,
		priority, Now(), trackID)
	return err
}

// EnqueueAllPendingCleanup adds every visible unlocked track to the queue.
// Existing queue rows (including retry info) are preserved.
func (s *Store) EnqueueAllPendingCleanup(ctx context.Context, priority int) error {
	if priority < CleanupPriorityPlaying {
		priority = CleanupPriorityPlaying
	}
	_, err := s.db.ExecContext(ctx, `
		insert or ignore into cleanup_queue (track_id, priority, queued_at, attempts, last_error, next_at)
		select id, ?, ?, 0, '', '' from track
		 where missing = 0 and locked = 0 and file_path <> ''
		 order by created_at, id`, priority, Now())
	return err
}

// PromoteCleanupQueue gives every queued track the interactive priority and
// adds any still-pending tracks to the queue.
func (s *Store) PromoteCleanupQueue(ctx context.Context, priority int) error {
	if err := s.EnqueueAllPendingCleanup(ctx, priority); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		update cleanup_queue set priority = min(priority, ?), next_at = ''
		 where track_id in (select id from track where missing = 0 and locked = 0 and file_path <> '')`, priority)
	return err
}

// CleanupQueueTopPriority reports the highest-priority due queue entry.
func (s *Store) CleanupQueueTopPriority(ctx context.Context, now string) (int, bool, error) {
	var p int
	err := s.db.QueryRowContext(ctx, `
		select q.priority from cleanup_queue q
		join track t on t.id = q.track_id
		where t.missing = 0 and t.locked = 0 and t.file_path <> ''
		  and (q.next_at = '' or q.next_at <= ?)
		order by q.priority, q.queued_at, q.track_id
		limit 1`, now).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return p, true, nil
}

// NextCleanupQueue returns up to limit due tracks from the highest-priority
// tier, in queue order.
func (s *Store) NextCleanupQueue(ctx context.Context, now string, limit int) ([]CleanupQueueItem, error) {
	if limit <= 0 {
		limit = 1
	}
	priority, ok, err := s.CleanupQueueTopPriority(ctx, now)
	if err != nil || !ok {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		select q.track_id, q.priority, q.attempts, q.queued_at, q.last_error, q.next_at
		  from cleanup_queue q
		  join track t on t.id = q.track_id
		 where t.missing = 0 and t.locked = 0 and t.file_path <> ''
		   and q.priority = ? and (q.next_at = '' or q.next_at <= ?)
		 order by q.queued_at, q.track_id
		 limit ?`, priority, now, limit)
	if err != nil {
		return nil, err
	}
	var refs []cleanupQueueRef
	for rows.Next() {
		var r cleanupQueueRef
		if err := rows.Scan(&r.trackID, &r.priority, &r.attempts, &r.queuedAt, &r.lastError, &r.nextAt); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(refs) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(refs))
	for _, r := range refs {
		ids = append(ids, r.trackID)
	}
	byID, err := s.TracksByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]CleanupQueueItem, 0, len(refs))
	for _, r := range refs {
		track, ok := byID[r.trackID]
		if !ok {
			continue
		}
		out = append(out, CleanupQueueItem{
			Track: track, Priority: r.priority, Attempts: r.attempts,
			QueuedAt: r.queuedAt, LastError: r.lastError, NextAt: r.nextAt,
		})
	}
	return out, nil
}

// CleanupQueueState returns the queue row and number of entries ahead of it.
func (s *Store) CleanupQueueState(ctx context.Context, trackID string) (CleanupQueueItem, int, bool, error) {
	var r cleanupQueueRef
	err := s.db.QueryRowContext(ctx, `
		select q.track_id, q.priority, q.attempts, q.queued_at, q.last_error, q.next_at
		  from cleanup_queue q
		  join track t on t.id = q.track_id
		 where q.track_id = ? and t.missing = 0 and t.locked = 0 and t.file_path <> ''`,
		trackID).Scan(&r.trackID, &r.priority, &r.attempts, &r.queuedAt, &r.lastError, &r.nextAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CleanupQueueItem{}, 0, false, nil
	}
	if err != nil {
		return CleanupQueueItem{}, 0, false, err
	}
	var ahead int
	if err := s.db.QueryRowContext(ctx, `
		select count(*) from cleanup_queue q
		join track t on t.id = q.track_id
		where t.missing = 0 and t.locked = 0 and t.file_path <> ''
		  and (q.priority < ? or (q.priority = ? and (q.queued_at < ? or (q.queued_at = ? and q.track_id < ?))))`,
		r.priority, r.priority, r.queuedAt, r.queuedAt, r.trackID).Scan(&ahead); err != nil {
		return CleanupQueueItem{}, 0, false, err
	}
	t, err := s.Track(ctx, trackID)
	if err != nil {
		return CleanupQueueItem{}, 0, false, err
	}
	return CleanupQueueItem{
		Track: *t, Priority: r.priority, Attempts: r.attempts,
		QueuedAt: r.queuedAt, LastError: r.lastError, NextAt: r.nextAt,
	}, ahead, true, nil
}

// CleanupQueueCount reports the number of visible pending queue entries.
func (s *Store) CleanupQueueCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		select count(*) from cleanup_queue q
		join track t on t.id = q.track_id
		where t.missing = 0 and t.locked = 0 and t.file_path <> ''`).Scan(&n)
	return n, err
}

// CleanupQueueNextDue returns the earliest future retry timestamp, if any.
func (s *Store) CleanupQueueNextDue(ctx context.Context) (string, error) {
	var next string
	err := s.db.QueryRowContext(ctx, `
		select coalesce(min(q.next_at), '') from cleanup_queue q
		join track t on t.id = q.track_id
		where t.missing = 0 and t.locked = 0 and t.file_path <> ''
		  and q.next_at <> ''`).Scan(&next)
	return next, err
}

// DeleteCleanupQueueItem removes one queue entry.
func (s *Store) DeleteCleanupQueueItem(ctx context.Context, trackID string) error {
	_, err := s.db.ExecContext(ctx, `delete from cleanup_queue where track_id = ?`, trackID)
	return err
}

// FailCleanupQueueItem records a failed attempt and schedules a retry.
func (s *Store) FailCleanupQueueItem(ctx context.Context, trackID, lastError, nextAt string) error {
	_, err := s.db.ExecContext(ctx, `
		update cleanup_queue set attempts = attempts + 1, last_error = ?, next_at = ?
		 where track_id = ?`, lastError, nextAt, trackID)
	return err
}

// CleanupRetryDelay returns the backoff before retrying a failed queue entry.
func CleanupRetryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 4 {
		attempts = 4
	}
	return time.Duration(attempts*attempts) * time.Minute
}

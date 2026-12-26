package store

import (
	"context"
	"database/sql"
	"errors"
)

// SaveQueue keeps the legacy ID-based queue API; it derives the current index
// from the first matching id. New clients should use SaveQueueByIndex.
func (s *Store) SaveQueue(ctx context.Context, userID string, ids []string, current string, positionMs int64) error {
	currentIndex := -1
	for i, id := range ids {
		if id == current {
			currentIndex = i
			break
		}
	}
	return s.SaveQueueByIndex(ctx, userID, ids, currentIndex, positionMs, "")
}

// SaveQueueByIndex stores the queue and the current playing index. Passing no
// ids with currentIndex=-1 clears the queue.
func (s *Store) SaveQueueByIndex(ctx context.Context, userID string, ids []string, currentIndex int, positionMs int64, changedBy string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := saveQueueTx(ctx, tx, userID, ids, currentIndex, positionMs, Now(), changedBy); err != nil {
		return err
	}
	return tx.Commit()
}

func saveQueueTx(ctx context.Context, tx *sql.Tx, userID string, ids []string, currentIndex int, positionMs int64, changedAt, changedBy string) error {
	if _, err := tx.ExecContext(ctx, `delete from play_queue where user_id = ?`, userID); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`insert into play_queue (user_id, position, track_id) values (?, ?, ?)`, userID, i, id); err != nil {
			return err
		}
	}
	currentID := ""
	if currentIndex >= 0 && currentIndex < len(ids) {
		currentID = ids[currentIndex]
	} else {
		currentIndex = -1
	}
	if _, err := tx.ExecContext(ctx,
		`insert into play_queue_state (user_id, current_id, current_index, position_ms, changed_at, changed_by)
		 values (?, ?, ?, ?, ?, ?)
		 on conflict(user_id) do update set current_id = excluded.current_id,
		   current_index = excluded.current_index, position_ms = excluded.position_ms,
		   changed_at = excluded.changed_at, changed_by = excluded.changed_by`,
		userID, currentID, currentIndex, positionMs, changedAt, changedBy); err != nil {
		return err
	}
	return nil
}

func removeTrackFromQueuesTx(ctx context.Context, tx *sql.Tx, id string) error {
	rows, err := tx.QueryContext(ctx, `select user_id from play_queue where track_id = ?
		union select user_id from play_queue_state where current_id = ? order by user_id`, id, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var users []string
	for rows.Next() {
		var user string
		if err := rows.Scan(&user); err != nil {
			return err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, user := range users {
		if err := compactQueueTx(ctx, tx, user, id); err != nil {
			return err
		}
	}
	return nil
}

func compactQueueTx(ctx context.Context, tx *sql.Tx, user, removed string) error {
	var q QueueState
	err := tx.QueryRowContext(ctx, `select current_id, current_index, position_ms, changed_at, changed_by
		from play_queue_state where user_id = ?`, user).
		Scan(&q.Current, &q.CurrentIndex, &q.PositionMs, &q.ChangedAt, &q.ChangedBy)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	rows, err := tx.QueryContext(ctx, `select position, track_id from play_queue
		where user_id = ? and track_id <> ? order by position`, user, removed)
	if err != nil {
		return err
	}
	defer rows.Close()
	index := -1
	for rows.Next() {
		var pos int
		var track string
		if err := rows.Scan(&pos, &track); err != nil {
			return err
		}
		// Prefer the exact occurrence, falling back to the first match for legacy queues.
		if track == q.Current && (index == -1 || pos == q.CurrentIndex) {
			index = len(q.IDs)
		}
		q.IDs = append(q.IDs, track)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if q.Current == removed {
		q.PositionMs = 0
	}
	return saveQueueTx(ctx, tx, user, q.IDs, index, q.PositionMs, nextChanged(q.ChangedAt), q.ChangedBy)
}

type QueueState struct {
	IDs          []string
	Current      string
	CurrentIndex int
	PositionMs   int64
	ChangedAt    string
	ChangedBy    string
}

func (s *Store) Queue(ctx context.Context, userID string) (*QueueState, error) {
	q := &QueueState{CurrentIndex: -1}
	err := s.db.QueryRowContext(ctx,
		`select current_id, current_index, position_ms, changed_at, changed_by
		   from play_queue_state where user_id = ?`, userID).
		Scan(&q.Current, &q.CurrentIndex, &q.PositionMs, &q.ChangedAt, &q.ChangedBy)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`select track_id from play_queue where user_id = ? order by position`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		q.IDs = append(q.IDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Older rows have current_index=-1; recover the index from the id.
	if q.CurrentIndex < 0 && q.Current != "" {
		for i, id := range q.IDs {
			if id == q.Current {
				q.CurrentIndex = i
				break
			}
		}
	}
	return q, nil
}

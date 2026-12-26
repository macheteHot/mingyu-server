package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RecordPlayV1 increments the play count for a completed /api/v1 scrobble.
// It records timestamped last_played_at and dashboard play accounting.
func (s *Store) RecordPlayV1(ctx context.Context, userID, itemID string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recordPlayV1Tx(ctx, tx, userID, itemID, at); err != nil {
		return err
	}
	return tx.Commit()
}

func recordPlayV1Tx(ctx context.Context, tx *sql.Tx, userID, itemID string, at time.Time) error {
	res, err := tx.ExecContext(ctx,
		`insert into annotation (user_id, item_type, item_id, play_count, last_played_at)
		 values (?, 'track', ?, 1, ?)
		 on conflict(user_id, item_type, item_id) do update set
		   play_count = play_count + 1, last_played_at = max(last_played_at, excluded.last_played_at)`,
		userID, itemID, at.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 && !strings.HasPrefix(itemID, "hint:") && !at.After(time.Now().Add(time.Minute)) {
		_, err = tx.ExecContext(ctx, `insert into dashboard_plays(day,plays) values(?,1) on conflict(day) do update set plays=plays+1 where plays>=0`, BeijingDay(at))
		if err != nil {
			return err
		}
	}
	return nil
}

// ErrPlayAccounting distinguishes counter failures from event storage failures.
var ErrPlayAccounting = errors.New("store: play accounting failed")

// RecordScrobbleV1 commits the event and its completed-play counters together.
func (s *Store) RecordScrobbleV1(ctx context.Context, userID, eventID, songID string, completed bool, playedAt time.Time, listenedMs int64) (bool, error) {
	return s.recordPlaybackEvent(ctx, userID, eventID, songID, completed, playedAt, listenedMs, true)
}

// RecordPlaybackEvent stores a /api/v1 playback/scrobble event idempotently by
// (user_id, event_id). It returns duplicate=true when the event already exists.
func (s *Store) RecordPlaybackEvent(ctx context.Context, userID, eventID, songID string, completed bool, playedAt time.Time, listenedMs int64) (bool, error) {
	return s.recordPlaybackEvent(ctx, userID, eventID, songID, completed, playedAt, listenedMs, false)
}

func (s *Store) recordPlaybackEvent(ctx context.Context, userID, eventID, songID string, completed bool, playedAt time.Time, listenedMs int64, scrobble bool) (bool, error) {
	userID = strings.TrimSpace(userID)
	eventID = strings.TrimSpace(eventID)
	songID = strings.TrimSpace(songID)
	if userID == "" {
		return false, errors.New("store: userID is required")
	}
	if eventID == "" {
		return false, errors.New("store: eventID is required")
	}
	if songID == "" {
		return false, errors.New("store: songID is required")
	}
	if s == nil || s.db == nil {
		return false, errors.New("store: store is not open")
	}
	if playedAt.IsZero() {
		playedAt = time.Now().UTC()
	} else {
		playedAt = playedAt.UTC()
	}
	if listenedMs < 0 {
		listenedMs = 0
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`insert into playback_events (user_id, event_id, song_id, completed, played_at, created_at, listened_ms)
		 values (?, ?, ?, ?, ?, ?, ?)
		 on conflict (user_id, event_id) do nothing`,
		userID, eventID, songID, boolInt(completed), playedAt.Format(time.RFC3339), Now(), listenedMs)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		return true, nil
	}
	if scrobble && completed {
		if err := recordPlayV1Tx(ctx, tx, userID, songID, playedAt); err != nil {
			return false, fmt.Errorf("%w: %w", ErrPlayAccounting, err)
		}
	} else if scrobble {
		// Partial plays do not write annotation, so its user FK cannot
		// serialize them with DeleteUser. SQLite already holds the write lock.
		var id string
		if err := tx.QueryRowContext(ctx, `select id from user where id = ?`, userID).Scan(&id); err != nil {
			return false, err
		}
	}
	return false, tx.Commit()
}

// CountPlaybackEvents returns the number of stored playback events for userID.
func (s *Store) CountPlaybackEvents(ctx context.Context, userID string) (int, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return 0, errors.New("store: userID is required")
	}
	if s == nil || s.db == nil {
		return 0, errors.New("store: store is not open")
	}
	var n int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from playback_events where user_id = ?`, userID).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// PlaybackListenDay is one Beijing calendar day of playback listening stats.
type PlaybackListenDay struct {
	Day        string
	ListenedMs int64
	Plays      int
}

// Compare whole-second boundaries without the trailing Z: older events have
// no fractions, while imports may contain fractional seconds before the Z.
func playbackBound(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05")
}

// PlaybackListenedTotal returns the summed listened duration (milliseconds)
// for the user's events in [start, end), optionally filtered to one song.
func (s *Store) PlaybackListenedTotal(ctx context.Context, userID, songID string, start, end time.Time) (int64, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return 0, errors.New("store: userID is required")
	}
	if s == nil || s.db == nil {
		return 0, errors.New("store: store is not open")
	}
	query := `select coalesce(sum(listened_ms),0) from playback_events where user_id = ? and played_at >= ? and played_at < ?`
	args := []any{userID, playbackBound(start), playbackBound(end)}
	if songID = strings.TrimSpace(songID); songID != "" {
		query += ` and song_id = ?`
		args = append(args, songID)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// PlaybackListenedByDay groups the user's listened duration and completed play
// count by Beijing calendar day for events in [start, end), optionally filtered
// to one song. Days with no events are omitted.
func (s *Store) PlaybackListenedByDay(ctx context.Context, userID, songID string, start, end time.Time) ([]PlaybackListenDay, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, errors.New("store: userID is required")
	}
	if s == nil || s.db == nil {
		return nil, errors.New("store: store is not open")
	}
	query := `select date(substr(played_at,1,19), '+8 hours') as day,
 coalesce(sum(listened_ms),0), coalesce(sum(case when completed=1 then 1 else 0 end),0)
 from playback_events where user_id = ? and played_at >= ? and played_at < ?`
	args := []any{userID, playbackBound(start), playbackBound(end)}
	if songID = strings.TrimSpace(songID); songID != "" {
		query += ` and song_id = ?`
		args = append(args, songID)
	}
	query += ` group by 1 order by 1`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlaybackListenDay{}
	for rows.Next() {
		var d PlaybackListenDay
		if err := rows.Scan(&d.Day, &d.ListenedMs, &d.Plays); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

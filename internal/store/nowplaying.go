package store

import (
	"context"
	"strings"
	"time"
)

const (
	// DefaultNowPlayingSession is used when a client does not send a sessionId.
	DefaultNowPlayingSession = "default"
	nowPlayingRetentionMs    = int64(24 * time.Hour / time.Millisecond)
)

func normalizeNowPlayingSession(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return DefaultNowPlayingSession
	}
	return sessionID
}

// NowPlayingState is the last playback timeline report for one user session.
type NowPlayingState struct {
	UserID       string
	SessionID    string
	MediaID      string
	State        string
	PositionMs   int64
	PlaybackRate float64
	UpdatedMs    int64
	Client       string
}

// SetNowPlaying records (or clears, for state "stopped") one playback session
// for a user. The server estimates the current position from PositionMs, the
// playback rate and the wall clock while state is "playing".
func (s *Store) SetNowPlaying(ctx context.Context, userID, sessionID, mediaID, state string, positionMs int64, playbackRate float64, client string) error {
	sessionID = normalizeNowPlayingSession(sessionID)
	if state == "stopped" || mediaID == "" {
		_, err := s.db.ExecContext(ctx,
			`delete from now_playing where user_id = ? and session_id = ?`, userID, sessionID)
		return err
	}
	if playbackRate <= 0 {
		playbackRate = 1
	}
	now := nowMillis()
	// Opportunistically prune abandoned sessions for this user; each active
	// session is independent and otherwise could accumulate forever.
	if _, err := s.db.ExecContext(ctx,
		`delete from now_playing where user_id = ? and updated_ms < ?`, userID, now-nowPlayingRetentionMs); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`insert into now_playing (user_id, session_id, media_id, state, position_ms, playback_rate, updated_ms, client)
		 values (?, ?, ?, ?, ?, ?, ?, ?)
		 on conflict(user_id, session_id) do update set media_id = excluded.media_id, state = excluded.state,
		   position_ms = excluded.position_ms, playback_rate = excluded.playback_rate,
		   updated_ms = excluded.updated_ms, client = excluded.client`,
		userID, sessionID, mediaID, state, positionMs, playbackRate, now, client)
	return err
}

// IsPlayingMedia reports whether mediaID has an active playing session within
// the now-playing heartbeat window. An empty userID checks every user.
func (s *Store) IsPlayingMedia(ctx context.Context, userID, mediaID string) bool {
	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" {
		return false
	}
	query := `select count(*) from now_playing
		where media_id = ? and state = 'playing' and updated_ms >= ?`
	args := []any{mediaID, nowMillis() - int64(45*time.Second/time.Millisecond)}
	if userID = strings.TrimSpace(userID); userID != "" {
		query += ` and user_id = ?`
		args = append(args, userID)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

// PlaybackTarget prefers the most recently active playing timeline report,
// then any recent report, then the last scrobble.
func (s *Store) PlaybackTarget(ctx context.Context, userID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `select coalesce(
		(select media_id from now_playing where user_id=? and updated_ms>=?
		 order by case when state='playing' then 0 else 1 end, updated_ms desc, session_id asc limit 1),
		(select item_id from annotation where user_id=? and item_type='track' and last_played_at<>''
		 order by last_played_at desc, item_id desc limit 1), '')`,
		userID, nowMillis()-time.Hour.Milliseconds(), userID).Scan(&id)
	return id, err
}

// ClearNowPlaying removes one session's now-playing row (or all of its rows)
// when mediaID matches.
func (s *Store) ClearNowPlaying(ctx context.Context, userID, sessionID, mediaID string) error {
	sessionID = normalizeNowPlayingSession(sessionID)
	if mediaID == "" {
		_, err := s.db.ExecContext(ctx,
			`delete from now_playing where user_id = ? and session_id = ?`, userID, sessionID)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`delete from now_playing where user_id = ? and session_id = ? and media_id = ?`, userID, sessionID, mediaID)
	return err
}

func (s *Store) NowPlaying(ctx context.Context) ([]NowPlayingState, error) {
	rows, err := s.db.QueryContext(ctx,
		`select user_id, session_id, media_id, state, position_ms, playback_rate, updated_ms, client
		   from now_playing order by updated_ms desc, user_id, session_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NowPlayingState
	for rows.Next() {
		var n NowPlayingState
		if err := rows.Scan(&n.UserID, &n.SessionID, &n.MediaID, &n.State, &n.PositionMs,
			&n.PlaybackRate, &n.UpdatedMs, &n.Client); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// nowMillis uses the same wall clock as the rest of the database layer.
func nowMillis() int64 { return time.Now().UnixMilli() }

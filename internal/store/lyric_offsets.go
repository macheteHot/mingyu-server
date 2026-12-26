package store

import (
	"context"
	"database/sql"
	"errors"
)

// LyricOffset is one user's absolute lyric offset calibration vote for a
// track. The stored lyric's [offset:...] metadata carries the shared consensus.
type LyricOffset struct {
	TrackID   string
	UserID    string
	OffsetMs  int64
	UpdatedAt string
}

const lyricOffsetColumns = `track_id, user_id, offset_ms, updated_at`

func scanLyricOffset(row interface{ Scan(...any) error }) (LyricOffset, error) {
	var v LyricOffset
	err := row.Scan(&v.TrackID, &v.UserID, &v.OffsetMs, &v.UpdatedAt)
	return v, err
}

// SetLyricOffset upserts a user's calibration vote for a track.
func (s *Store) SetLyricOffset(ctx context.Context, trackID, userID string, offsetMs int64) error {
	now := Now()
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_offset (track_id, user_id, offset_ms, updated_at)
		 values (?, ?, ?, ?)
		 on conflict(track_id, user_id) do update set
		   offset_ms = excluded.offset_ms, updated_at = excluded.updated_at`,
		trackID, userID, offsetMs, now)
	return err
}

// LyricOffsetForUser returns one user's vote, or (nil, nil) when absent.
func (s *Store) LyricOffsetForUser(ctx context.Context, trackID, userID string) (*LyricOffset, error) {
	v, err := scanLyricOffset(s.db.QueryRowContext(ctx,
		`select `+lyricOffsetColumns+` from lyric_offset where track_id = ? and user_id = ?`,
		trackID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// LyricOffsets returns all calibration votes for a track.
func (s *Store) LyricOffsets(ctx context.Context, trackID string) ([]LyricOffset, error) {
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricOffsetColumns+` from lyric_offset where track_id = ?`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LyricOffset
	for rows.Next() {
		v, err := scanLyricOffset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ClearLyricOffsets removes every user's calibration vote for a track, used
// when the lyric text itself is replaced or cleared.
func (s *Store) ClearLyricOffsets(ctx context.Context, trackID string) error {
	_, err := s.db.ExecContext(ctx, `delete from lyric_offset where track_id = ?`, trackID)
	return err
}

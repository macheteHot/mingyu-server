package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// LyricInstrumentalVote is one user's vote on whether a track is pure music.
// The majority vote is the default for users who have not voted.
type LyricInstrumentalVote struct {
	TrackID      string
	UserID       string
	Instrumental bool
	UpdatedAt    string
}

const lyricInstrumentalVoteColumns = `track_id, user_id, instrumental, updated_at`

func scanLyricInstrumentalVote(row interface{ Scan(...any) error }) (LyricInstrumentalVote, error) {
	var v LyricInstrumentalVote
	var instrumental int
	err := row.Scan(&v.TrackID, &v.UserID, &instrumental, &v.UpdatedAt)
	v.Instrumental = instrumental != 0
	return v, err
}

// SetLyricInstrumentalVote upserts one user's instrumental vote for a track.
func (s *Store) SetLyricInstrumentalVote(ctx context.Context, trackID, userID string, instrumental bool) error {
	value := 0
	if instrumental {
		value = 1
	}
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_instrumental_vote (track_id, user_id, instrumental, updated_at)
		 values (?, ?, ?, ?)
		 on conflict(track_id, user_id) do update set
		   instrumental = excluded.instrumental, updated_at = excluded.updated_at`,
		trackID, userID, value, Now())
	return err
}

// LyricInstrumentalVoteForUser returns one user's vote, or (nil, nil) when
// absent.
func (s *Store) LyricInstrumentalVoteForUser(ctx context.Context, trackID, userID string) (*LyricInstrumentalVote, error) {
	v, err := scanLyricInstrumentalVote(s.db.QueryRowContext(ctx,
		`select `+lyricInstrumentalVoteColumns+` from lyric_instrumental_vote where track_id = ? and user_id = ?`,
		trackID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// LyricInstrumentalVotes returns all user votes for a track.
func (s *Store) LyricInstrumentalVotes(ctx context.Context, trackID string) ([]LyricInstrumentalVote, error) {
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricInstrumentalVoteColumns+` from lyric_instrumental_vote where track_id = ?`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LyricInstrumentalVote
	for rows.Next() {
		v, err := scanLyricInstrumentalVote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// LyricInstrumentalVotesForTracks returns all votes grouped by track id.
func (s *Store) LyricInstrumentalVotesForTracks(ctx context.Context, trackIDs []string) (map[string][]LyricInstrumentalVote, error) {
	out := map[string][]LyricInstrumentalVote{}
	if len(trackIDs) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(trackIDs)), ",")
	args := make([]any, len(trackIDs))
	for i, id := range trackIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricInstrumentalVoteColumns+` from lyric_instrumental_vote where track_id in (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanLyricInstrumentalVote(rows)
		if err != nil {
			return nil, err
		}
		out[v.TrackID] = append(out[v.TrackID], v)
	}
	return out, rows.Err()
}

// migrateInstrumentalVotes converts legacy fixed pure-music lyric rows into a
// single vote from the first administrator, then removes the placeholder lyrics.
// The vote table is the only source of truth for instrumental status.
func migrateInstrumentalVotes(tx *sql.Tx) error {
	if _, err := tx.Exec(`
		insert or ignore into lyric_instrumental_vote (track_id, user_id, instrumental, updated_at)
		select l.track_id,
		       (select u.id from user u where u.is_admin = 1 order by u.created_at, u.id limit 1),
		       1, ?
		  from lyric l
		 where l.source = 'instrumental'
		   and exists (select 1 from user u where u.is_admin = 1)`, Now()); err != nil {
		return err
	}
	if _, err := tx.Exec(`delete from lyric where source = 'instrumental'`); err != nil {
		return err
	}
	_, err := tx.Exec(`update track set lyric_state = 'none', lyric_source = ''
		where lyric_source = 'instrumental'
		  and not exists (select 1 from lyric where lyric.track_id = track.id)`)
	return err
}

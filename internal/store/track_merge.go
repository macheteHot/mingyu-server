package store

import (
	"context"
	"database/sql"
	"errors"
)

// MergeTrackInto folds fromID into intoID when an administrator replaces a
// low-bitrate track with an existing library track. The selected track row,
// audio file and metadata remain authoritative; every per-user reference and
// record attached to fromID is moved to intoID and merged where a primary key
// or uniqueness constraint requires it.
//
// Lyrics are deliberately not migrated: the replacement audio may be a
// different edition, duration or timing, so the selected track keeps its own
// lyrics (or is rematched by the caller) and the old track's lyric workflow
// rows are removed instead of being carried over.
func (s *Store) MergeTrackInto(ctx context.Context, fromID, intoID string) error {
	if fromID == "" || intoID == "" || fromID == intoID {
		return errors.New("store: invalid track merge")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRowContext(ctx,
		`select count(*) from track where id in (?, ?)`, fromID, intoID).Scan(&count); err != nil {
		return err
	}
	if count != 2 {
		return ErrNotFound
	}

	if err := bumpPlaylistsForTrackTx(ctx, tx, fromID); err != nil {
		return err
	}
	// If a playlist already contains the selected track, keep that occurrence
	// and drop the duplicate old occurrence instead of listing the song twice.
	if _, err := tx.ExecContext(ctx,
		`delete from playlist_item
		  where track_id = ? and playlist_id in (select playlist_id from playlist_item where track_id = ?)`,
		fromID, intoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update playlist_item set track_id = ? where track_id = ?`, intoID, fromID); err != nil {
		return err
	}

	if err := mergeAnnotationsTx(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update playback_events set song_id = ? where song_id = ?`, intoID, fromID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update play_queue set track_id = ? where track_id = ?`, intoID, fromID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update play_queue_state set current_id = ? where current_id = ?`, intoID, fromID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update now_playing set media_id = ? where media_id = ?`, intoID, fromID); err != nil {
		return err
	}
	oldQuoted, newQuoted := `"`+fromID+`"`, `"`+intoID+`"`
	if _, err := tx.ExecContext(ctx,
		`update fm_mix set batches = replace(batches, ?, ?) where instr(batches, ?) > 0`,
		oldQuoted, newQuoted, oldQuoted); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update fm_log set detail = replace(detail, ?, ?) where instr(detail, ?) > 0`,
		oldQuoted, newQuoted, oldQuoted); err != nil {
		return err
	}
	if err := mergeSongIssuesTx(ctx, tx, fromID, intoID); err != nil {
		return err
	}
	if err := discardTrackLyricsTx(ctx, tx, fromID); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `delete from track where id = ?`, fromID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

type mergeAnnotation struct {
	userID       string
	starredAt    string
	rating       int
	playCount    int
	lastPlayedAt string
}

func mergeAnnotationsTx(ctx context.Context, tx *sql.Tx, fromID, intoID string) error {
	rows, err := tx.QueryContext(ctx,
		`select user_id, starred_at, rating, play_count, last_played_at
		   from annotation where item_type = 'track' and item_id = ?`, fromID)
	if err != nil {
		return err
	}
	var list []mergeAnnotation
	for rows.Next() {
		var a mergeAnnotation
		if err := rows.Scan(&a.userID, &a.starredAt, &a.rating, &a.playCount, &a.lastPlayedAt); err != nil {
			_ = rows.Close()
			return err
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, a := range list {
		if _, err := tx.ExecContext(ctx,
			`insert into annotation (user_id, item_type, item_id, starred_at, rating, play_count, last_played_at)
			 values (?, 'track', ?, ?, ?, ?, ?)
			 on conflict(user_id, item_type, item_id) do update set
			   starred_at = case when annotation.starred_at <> '' then annotation.starred_at else excluded.starred_at end,
			   rating = case when annotation.rating <> 0 then annotation.rating else excluded.rating end,
			   play_count = annotation.play_count + excluded.play_count,
			   last_played_at = max(annotation.last_played_at, excluded.last_played_at)`,
			a.userID, intoID, a.starredAt, a.rating, a.playCount, a.lastPlayedAt); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx,
		`delete from annotation where item_type = 'track' and item_id = ?`, fromID)
	return err
}

type mergeSongIssue struct {
	id     string
	status string
}

func mergeSongIssuesTx(ctx context.Context, tx *sql.Tx, fromID, intoID string) error {
	rows, err := tx.QueryContext(ctx,
		`select id, status from song_issue where track_id = ? order by created_at, id`, fromID)
	if err != nil {
		return err
	}
	var issues []mergeSongIssue
	for rows.Next() {
		var issue mergeSongIssue
		if err := rows.Scan(&issue.id, &issue.status); err != nil {
			_ = rows.Close()
			return err
		}
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	var targetOpenID string
	err = tx.QueryRowContext(ctx,
		`select id from song_issue where track_id = ? and status = ?`, intoID, SongIssueOpen).Scan(&targetOpenID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for _, issue := range issues {
		if issue.status == SongIssueOpen && targetOpenID != "" && targetOpenID != issue.id {
			if _, err := tx.ExecContext(ctx,
				`insert or ignore into song_issue_report (issue_id, user_id, note, created_at, updated_at)
				 select ?, user_id, note, created_at, updated_at from song_issue_report where issue_id = ?`,
				targetOpenID, issue.id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`delete from song_issue_report where issue_id = ?`, issue.id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`delete from song_issue where id = ?`, issue.id); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`update song_issue set track_id = ? where id = ?`, intoID, issue.id); err != nil {
			return err
		}
		if issue.status == SongIssueOpen && targetOpenID == "" {
			targetOpenID = issue.id
		}
	}
	return nil
}

// discardTrackLyricsTx removes every lyric table entry attached to a merged
// away track. FK-backed tables are also covered by the final track cascade,
// but the remaining text-keyed workflow tables have no cascade and would
// otherwise keep pointing at a deleted track ID.
func discardTrackLyricsTx(ctx context.Context, tx *sql.Tx, trackID string) error {
	stmts := []string{
		`delete from lyric_request where track_id = ?`,
		`delete from lyric_offset where track_id = ?`,
		`delete from lyric_instrumental_vote where track_id = ?`,
		`delete from lyric_instrumental_override where track_id = ?`,
		`delete from lyric_translation where track_id = ?`,
		`delete from lyric_translation_task where track_id = ?`,
		`delete from lyric_translation_request where track_id = ?`,
		`delete from lyric_generation_request where track_id = ?`,
		`delete from lyric_generation_task where track_id = ?`,
		`delete from lyric_match where track_id = ?`,
		`delete from lyric_version_history where track_id = ?`,
		`delete from lyric_manual_report where issue_id in (select id from lyric_manual_issue where track_id = ?)`,
		`delete from lyric_manual_issue where track_id = ?`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt, trackID); err != nil {
			return err
		}
	}
	return nil
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const (
	SongIssueOpen      = "open"
	SongIssueResolved  = "resolved"
	SongIssueDismissed = "dismissed"
)

// SongIssue is a client-reported song problem with aggregated reporter notes.
type SongIssue struct {
	ID          string            `json:"id"`
	TrackID     string            `json:"trackId"`
	TrackTitle  string            `json:"trackTitle"`
	TrackArtist string            `json:"trackArtist"`
	TrackAlbum  string            `json:"trackAlbum"`
	AlbumID     string            `json:"albumId"`
	Year        int               `json:"year"`
	Duration    float64           `json:"duration"`
	FilePath    string            `json:"filePath"`
	Status      string            `json:"status"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
	ReportCount int               `json:"reportCount"`
	Reporters   string            `json:"reporters"`
	Reports     []SongIssueReport `json:"reports"`
}

// SongIssueReport is one user's report and optional note on an issue.
type SongIssueReport struct {
	UserID    string `json:"userId"`
	Username  string `json:"username"`
	Note      string `json:"note"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// ReportSongIssue records or updates a user's report for a visible local
// track. Open reports from different users merge into one track issue.
func (s *Store) ReportSongIssue(ctx context.Context, trackID, userID, note string) (string, error) {
	trackID = strings.TrimSpace(trackID)
	userID = strings.TrimSpace(userID)
	if trackID == "" || userID == "" {
		return "", ErrNotFound
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 1000 {
		note = string([]rune(note)[:1000])
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx,
		`select 1 from track where id = ? and missing = 0 and locked = 1 and file_path <> ''`, trackID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	now := Now()
	var issueID string
	err = tx.QueryRowContext(ctx,
		`select id from song_issue where track_id = ? and status = ?`, trackID, SongIssueOpen).Scan(&issueID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		issueID = NewID()
		if _, err := tx.ExecContext(ctx,
			`insert into song_issue (id, track_id, status, created_at, updated_at) values (?, ?, ?, ?, ?)`,
			issueID, trackID, SongIssueOpen, now, now); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	default:
		if _, err := tx.ExecContext(ctx,
			`update song_issue set updated_at = ? where id = ?`, now, issueID); err != nil {
			return "", err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`insert into song_issue_report (issue_id, user_id, note, created_at, updated_at)
		 values (?, ?, ?, ?, ?)
		 on conflict(issue_id, user_id) do update set note = excluded.note, updated_at = excluded.updated_at`,
		issueID, userID, note, now, now); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return issueID, nil
}

// ListSongIssues returns issues newest first, optionally filtered by status.
func (s *Store) ListSongIssues(ctx context.Context, status string, limit int) ([]SongIssue, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := `select i.id, i.track_id, coalesce(t.title,''),
		coalesce(nullif(t.artist_credit,''), ar.name, ''), coalesce(al.name,''),
		t.album_id, t.year, t.duration, coalesce(t.file_path,''), i.status, i.created_at, i.updated_at
		from song_issue i
		left join track t on t.id = i.track_id
		left join artist ar on ar.id = t.artist_id
		left join album al on al.id = t.album_id`
	args := []any{}
	if strings.TrimSpace(status) != "" {
		query += ` where i.status = ?`
		args = append(args, strings.TrimSpace(status))
	}
	query += ` order by i.updated_at desc, i.created_at desc, i.id desc limit ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []SongIssue
	for rows.Next() {
		var issue SongIssue
		if err := rows.Scan(&issue.ID, &issue.TrackID, &issue.TrackTitle, &issue.TrackArtist,
			&issue.TrackAlbum, &issue.AlbumID, &issue.Year, &issue.Duration, &issue.FilePath,
			&issue.Status, &issue.CreatedAt, &issue.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, issue)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for i := range out {
		reports, err := s.songIssueReports(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Reports = reports
		out[i].ReportCount = len(reports)
		names := make([]string, 0, len(reports))
		for _, r := range reports {
			if name := strings.TrimSpace(r.Username); name != "" {
				names = append(names, name)
			}
		}
		out[i].Reporters = strings.Join(names, ", ")
	}
	return out, nil
}

func (s *Store) songIssueReports(ctx context.Context, issueID string) ([]SongIssueReport, error) {
	rows, err := s.db.QueryContext(ctx,
		`select r.user_id, coalesce(u.username,''), r.note, r.created_at, r.updated_at
		   from song_issue_report r left join user u on u.id = r.user_id
		  where r.issue_id = ? order by r.updated_at desc, r.created_at desc`, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SongIssueReport
	for rows.Next() {
		var r SongIssueReport
		if err := rows.Scan(&r.UserID, &r.Username, &r.Note, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetSongIssueStatus updates one issue's workflow status.
func (s *Store) SetSongIssueStatus(ctx context.Context, id, status string) error {
	res, err := s.db.ExecContext(ctx,
		`update song_issue set status = ?, updated_at = ? where id = ?`, status, Now(), id)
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
	return nil
}

// ResolveTrackSongIssues closes all open issues for a replaced track.
func (s *Store) ResolveTrackSongIssues(ctx context.Context, trackID, status string) error {
	_, err := s.db.ExecContext(ctx,
		`update song_issue set status = ?, updated_at = ? where track_id = ? and status = ?`,
		status, Now(), trackID, SongIssueOpen)
	return err
}

// ResetTrackListeningHistory removes every user's playback history for one
// track while keeping favorites (starred_at) and ratings on annotation rows.
func (s *Store) ResetTrackListeningHistory(ctx context.Context, trackID string) (int64, int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	events, err := tx.ExecContext(ctx, `delete from playback_events where song_id = ?`, trackID)
	if err != nil {
		return 0, 0, err
	}
	eventCount, _ := events.RowsAffected()
	annotations, err := tx.ExecContext(ctx,
		`update annotation set play_count = 0, last_played_at = ''
		  where item_type = 'track' and item_id = ? and (play_count <> 0 or last_played_at <> '')`,
		trackID)
	if err != nil {
		return 0, 0, err
	}
	annotationCount, _ := annotations.RowsAffected()
	if _, err := tx.ExecContext(ctx,
		`delete from annotation
		  where item_type = 'track' and item_id = ? and starred_at = '' and rating = 0
		    and play_count = 0 and last_played_at = ''`, trackID); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return eventCount, annotationCount, nil
}

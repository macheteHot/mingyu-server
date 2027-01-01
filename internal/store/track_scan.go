package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

// TrackState is the cheap fingerprint used to skip unchanged files.
type TrackState struct {
	ID               string
	Size             int64
	FileMTime        int64
	AlbumID          string
	Missing          bool
	LyricState       string
	LyricSource      string
	LyricRequestedAt string
	// Names are carried so the scanner can notice metadata that was stored as
	// U+FFFD (a GBK tag that ffprobe could not decode) and re-probe the file.
	Title      string
	ArtistName string
	AlbumName  string
}

func (s *Store) TrackState(ctx context.Context, id string) (*TrackState, error) {
	var st TrackState
	var missing int
	err := s.db.QueryRowContext(ctx,
		`select t.id, t.size, t.file_mtime, t.album_id, t.missing, t.lyric_state, t.lyric_source,
		        t.lyric_requested_at, t.title, coalesce(nullif(t.artist_credit,''), ar.name, ''), coalesce(al.name, '')
		   from track t
		   left join artist ar on ar.id = t.artist_id
		   left join album al on al.id = t.album_id
		  where t.id = ?`, id).
		Scan(&st.ID, &st.Size, &st.FileMTime, &st.AlbumID, &missing, &st.LyricState, &st.LyricSource,
			&st.LyricRequestedAt, &st.Title, &st.ArtistName, &st.AlbumName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	st.Missing = missing != 0
	return &st, nil
}

// TrackStateByPath is what the scanner uses: a rename changes the path-derived
// id, but the row is still the same file.
func (s *Store) TrackStateByPath(ctx context.Context, libraryID int, filePath string) (*TrackState, error) {
	var st TrackState
	var missing int
	err := s.db.QueryRowContext(ctx,
		`select t.id, t.size, t.file_mtime, t.album_id, t.missing, t.lyric_state, t.lyric_source,
		        t.lyric_requested_at, t.title, coalesce(nullif(t.artist_credit,''), ar.name, ''), coalesce(al.name, '')
		   from track t
		   left join artist ar on ar.id = t.artist_id
		   left join album al on al.id = t.album_id
		  where t.library_id = ? and t.file_path = ? limit 1`, libraryID, filePath).
		Scan(&st.ID, &st.Size, &st.FileMTime, &st.AlbumID, &missing, &st.LyricState, &st.LyricSource,
			&st.LyricRequestedAt, &st.Title, &st.ArtistName, &st.AlbumName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	st.Missing = missing != 0
	return &st, nil
}

// MarkPresent clears the missing flag without re-reading the file.
func (s *Store) MarkPresent(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `update track set missing = 0, updated_at = ? where id = ?`, Now(), id)
	return err
}

// UpdateTrackPath records a file move performed by the organizer. The id stays
// the same, so playlists and annotations are untouched.
func (s *Store) UpdateTrackPath(ctx context.Context, id, filePath string, fileMTime int64) error {
	_, err := s.db.ExecContext(ctx,
		`update track set file_path = ?, file_mtime = ?, updated_at = ? where id = ?`,
		filePath, fileMTime, Now(), id)
	return err
}

// TrackCandidate is the fingerprint used to match a moved file to its old row.
type TrackCandidate struct {
	ID         string
	Size       int64
	Duration   float64
	Suffix     string
	Title      string
	ArtistID   string
	OriginType string
	OriginID   string
}

// AllCandidates lists file-backed tracks for move reconciliation and missing
// detection. Staged downloads are excluded because the normal scan skips them.
func (s *Store) AllCandidates(ctx context.Context, libraryID int) ([]TrackCandidate, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, size, duration, suffix, title, artist_id, origin_type, origin_id
		   from track where library_id = ? and file_path <> '' and file_path not like ?`,
		libraryID, libraryfs.IncomingDir+"/%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrackCandidate
	for rows.Next() {
		var c TrackCandidate
		if err := rows.Scan(&c.ID, &c.Size, &c.Duration, &c.Suffix, &c.Title,
			&c.ArtistID, &c.OriginType, &c.OriginID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MarkMissing flags rows that were not seen in the completed scan.
func (s *Store) MarkMissing(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := Now()
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk)+1)
		args = append(args, now)
		for _, id := range chunk {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx,
			`update track set missing = 1, updated_at = ? where id in (`+placeholders+`)`, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReplaceMovedTrack keeps oldID (and therefore playlists and annotations) and
// copies the newly scanned file information onto it.
func (s *Store) ReplaceMovedTrack(ctx context.Context, oldID string, t Track) error {
	if oldID == "" || oldID == t.ID {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	credit := strings.TrimSpace(t.ArtistCredit)
	if credit == "" {
		credit = strings.TrimSpace(t.ArtistName)
	}
	artists := t.Artists
	if len(artists) == 0 && strings.TrimSpace(t.ArtistID) != "" {
		artists = []ArtistRef{{ID: t.ArtistID, Name: firstNonEmptyStore(t.ArtistName, t.ArtistID), Role: "primary"}}
	}
	artistID := t.ArtistID
	if len(artists) > 0 && strings.TrimSpace(artists[0].ID) != "" {
		artistID = artists[0].ID
	}
	if _, err := tx.ExecContext(ctx, `delete from track where id = ?`, t.ID); err != nil {
		return err
	}
	if ok, err := refreshProtectedTrack(ctx, tx, oldID, t); err != nil {
		return err
	} else if ok {
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `update track set
		 library_id = ?, artist_id = ?, artist_credit = ?, album_id = ?, title = ?, sort_title = ?,
		 track_no = ?, disc_no = ?, year = ?, genre = ?, duration = ?, size = ?,
		 file_mtime = ?, file_md5 = ?, suffix = ?, content_type = ?, bit_rate = ?, bit_depth = ?, sample_rate = ?,
		 channels = ?, file_path = ?,
		 origin_type = case when ? <> '' then ? else origin_type end,
		 origin_id = case when ? <> '' then ? else origin_id end,
		 download_state = ?, missing = 0, updated_at = ?
		 where id = ?`,
		t.LibraryID, artistID, credit, t.AlbumID, t.Title, t.SortTitle,
		t.TrackNo, t.DiscNo, t.Year, t.Genre, t.Duration, t.Size,
		t.FileMTime, t.FileMD5, t.Suffix, t.ContentType, t.BitRate, t.BitDepth, t.SampleRate,
		t.Channels, t.FilePath, t.OriginType, t.OriginType, t.OriginID, t.OriginID,
		t.DownloadState, Now(), oldID); err != nil {
		return err
	}
	if err := syncTrackArtistsTx(ctx, tx, oldID, artists); err != nil {
		return err
	}
	return tx.Commit()
}

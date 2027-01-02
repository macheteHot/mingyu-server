package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Sentinel errors for the /api/v1 playlist store methods.
var (
	ErrPlaylistEntryNotFound = errors.New("playlist entry not found")
	ErrPlaylistOrder         = errors.New("invalid playlist order")
)

// PlaylistEntry is one stable playlist_item row in current display order.
// AddedAt is UTC Unix microseconds, or 0 for undated legacy entries
// (playlist_item.added_at IS NULL).
type PlaylistEntry struct {
	ID      int64
	TrackID string
	AddedAt int64
}

// PlaylistEntries returns every entry of a playlist in its current display
// order (newest-first: added_at desc, row id desc). Legacy undated entries
// sort last.
func (s *Store) PlaylistEntries(ctx context.Context, playlistID string) ([]PlaylistEntry, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, track_id, coalesce(added_at, 0)
		   from playlist_item
		  where playlist_id = ?
		  order by added_at desc, id desc`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PlaylistEntry
	for rows.Next() {
		var e PlaylistEntry
		if err := rows.Scan(&e.ID, &e.TrackID, &e.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// loadEditablePlaylistTx loads owner, changed_at and revision for a mutation.
// Missing or foreign-owned playlists return ErrNotFound.
func loadEditablePlaylistTx(ctx context.Context, tx *sql.Tx, userID, id string) (prevChanged string, revision int, err error) {
	var ownerID string
	err = tx.QueryRowContext(ctx,
		`select owner_id, changed_at, revision from playlist where id = ?`, id).
		Scan(&ownerID, &prevChanged, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, err
	}
	if ownerID != userID {
		return "", 0, ErrNotFound
	}
	return prevChanged, revision, nil
}

func checkPlaylistRevision(expected *int, current int) error {
	if expected != nil && *expected != current {
		return ErrPlaylistChanged
	}
	return nil
}

func bumpPlaylistTx(ctx context.Context, tx *sql.Tx, id, prevChanged string) error {
	_, err := tx.ExecContext(ctx,
		`update playlist set changed_at = ?, revision = revision + 1 where id = ?`,
		nextChanged(prevChanged), id)
	return err
}

// UpdatePlaylistV1 updates metadata fields of an owned playlist, leaving nil
// fields unchanged. If revision is non-nil it must equal the current revision
// or ErrPlaylistChanged is returned. On success revision advances by one and
// changed_at is strictly later than before. The caller is responsible for
// rejecting a non-positive/empty name.
func (s *Store) UpdatePlaylistV1(ctx context.Context, userID, id string, name *string, public *bool, revision *int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	prevChanged, currentRevision, err := loadEditablePlaylistTx(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	if err := checkPlaylistRevision(revision, currentRevision); err != nil {
		return err
	}
	if name != nil {
		if _, err := tx.ExecContext(ctx, `update playlist set name = ? where id = ?`, *name, id); err != nil {
			return err
		}
	}
	if public != nil {
		if _, err := tx.ExecContext(ctx,
			`update playlist set public = ? where id = ?`, boolInt(*public), id); err != nil {
			return err
		}
	}
	if err := bumpPlaylistTx(ctx, tx, id, prevChanged); err != nil {
		return err
	}
	return tx.Commit()
}

// CreatePlaylistV1 creates a playlist with an explicit public flag. It starts
// at revision 1 with created_at/changed_at set to the current time. Entries
// are stored with unique, descending added_at values so the requested songIds
// order is the order returned by PlaylistEntries (newest-first). Duplicate
// track ids in trackIDs return ErrPlaylistDuplicate. Revision is not checked
// on creation.
func (s *Store) CreatePlaylistV1(ctx context.Context, userID, name string, public bool, trackIDs []string) (*Playlist, error) {
	if dup, ok := firstDuplicateTrackID(trackIDs); ok {
		return nil, &PlaylistDuplicateError{SongID: dup}
	}
	id := NewID()
	now := Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`insert into playlist (id, owner_id, name, comment, public, created_at, changed_at, revision)
		 values (?, ?, ?, '', ?, ?, ?, 1)`, id, userID, name, boolInt(public), now, now); err != nil {
		return nil, err
	}
	if err := insertPlaylistItemsOrderedTx(ctx, tx, id, trackIDs, time.Now().UnixMicro()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Playlist(ctx, userID, id)
}

// rejectPlaylistDuplicatesTx returns ErrPlaylistDuplicate when trackIDs repeats
// an id or contains a track already present in the playlist.
func rejectPlaylistDuplicatesTx(ctx context.Context, tx *sql.Tx, id string, trackIDs []string) error {
	rows, err := tx.QueryContext(ctx, `select track_id from playlist_item where playlist_id = ?`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var trackID string
		if err := rows.Scan(&trackID); err != nil {
			return err
		}
		seen[trackID] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, trackID := range trackIDs {
		if seen[trackID] {
			return &PlaylistDuplicateError{SongID: trackID}
		}
		seen[trackID] = true
	}
	return nil
}

// insertPlaylistItemsOrderedTx inserts trackIDs so that the first id has the
// largest addedAt and subsequent ids decrease by one microsecond. Reading
// newest-first therefore yields exactly the requested order.
func insertPlaylistItemsOrderedTx(ctx context.Context, tx *sql.Tx, id string, trackIDs []string, base int64) error {
	for i, trackID := range trackIDs {
		if _, err := tx.ExecContext(ctx,
			`insert into playlist_item (playlist_id, track_id, added_at) values (?, ?, ?)`,
			id, trackID, base-int64(i)); err != nil {
			return err
		}
	}
	return nil
}

// AddPlaylistEntries appends entries to an owned playlist.
//
// position is "top" (default when empty, newest-first) or "bottom". In both
// cases the new entries appear in the given trackIDs order when the playlist
// is read newest-first: "top" places them before all existing entries; and
// "bottom" places them after all dated existing entries (legacy undated NULL
// rows still sort last, as everywhere else).
//
// Track ids already in the playlist and duplicates within trackIDs return
// ErrPlaylistDuplicate without changing anything. Track ids are not resolved
// or validated here; handlers may resolve/reject unknown ids before calling.
// An empty trackIDs slice is a no-op (ownership and revision are still
// checked, but the revision is not bumped). On success revision advances and
// changed_at is strictly later.
func (s *Store) AddPlaylistEntries(ctx context.Context, userID, id string, trackIDs []string, position string, revision *int) error {
	if position != "" && position != "top" && position != "bottom" {
		return ErrPlaylistOrder
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	prevChanged, currentRevision, err := loadEditablePlaylistTx(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	if err := checkPlaylistRevision(revision, currentRevision); err != nil {
		return err
	}
	if len(trackIDs) == 0 {
		return nil
	}
	if err := rejectPlaylistDuplicatesTx(ctx, tx, id, trackIDs); err != nil {
		return err
	}

	nowMicro := time.Now().UnixMicro()
	var base int64
	if position == "bottom" {
		var minAdded sql.NullInt64
		if err := tx.QueryRowContext(ctx,
			`select min(added_at) from playlist_item where playlist_id = ? and added_at is not null`,
			id).Scan(&minAdded); err != nil {
			return err
		}
		if minAdded.Valid {
			// First new entry is just below every dated existing entry, then
			// each following new entry decreases by one microsecond.
			base = minAdded.Int64 - 1
		} else {
			base = nowMicro
		}
	} else {
		var maxAdded sql.NullInt64
		if err := tx.QueryRowContext(ctx,
			`select max(added_at) from playlist_item where playlist_id = ? and added_at is not null`,
			id).Scan(&maxAdded); err != nil {
			return err
		}
		base = nowMicro
		if maxAdded.Valid && base <= maxAdded.Int64 {
			base = maxAdded.Int64
		}
		// Reserve len(trackIDs) slots above every existing timestamp so all
		// new entries remain at the top even after descending by one each.
		base += int64(len(trackIDs))
	}
	if err := insertPlaylistItemsOrderedTx(ctx, tx, id, trackIDs, base); err != nil {
		return err
	}
	if err := bumpPlaylistTx(ctx, tx, id, prevChanged); err != nil {
		return err
	}
	return tx.Commit()
}

// RemovePlaylistEntry deletes one entry by stable playlist_item.id from an
// owned playlist. A missing entry in that playlist returns
// ErrPlaylistEntryNotFound. revision is checked when non-nil; on success
// revision advances and changed_at is strictly later.
func (s *Store) RemovePlaylistEntry(ctx context.Context, userID, id string, entryID int64, revision *int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	prevChanged, currentRevision, err := loadEditablePlaylistTx(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	if err := checkPlaylistRevision(revision, currentRevision); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx,
		`delete from playlist_item where id = ? and playlist_id = ?`, entryID, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrPlaylistEntryNotFound
	}
	if err := bumpPlaylistTx(ctx, tx, id, prevChanged); err != nil {
		return err
	}
	return tx.Commit()
}

// ReorderPlaylistEntries rewrites the ordering of an owned playlist. entryIDs
// must be a full permutation of the playlist's current entry ids (no missing,
// extra or duplicate ids), otherwise ErrPlaylistOrder is returned. Row ids do
// not change; only added_at is rewritten using a current-microsecond base
// decreasing by one microsecond per position so PlaylistEntries (newest-first)
// returns exactly entryIDs order. revision is checked when non-nil; on success
// revision advances and changed_at is strictly later.
func (s *Store) ReorderPlaylistEntries(ctx context.Context, userID, id string, entryIDs []int64, revision *int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	prevChanged, currentRevision, err := loadEditablePlaylistTx(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	if err := checkPlaylistRevision(revision, currentRevision); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `select id from playlist_item where playlist_id = ?`, id)
	if err != nil {
		return err
	}
	existing := map[int64]bool{}
	for rows.Next() {
		var entryID int64
		if err := rows.Scan(&entryID); err != nil {
			_ = rows.Close()
			return err
		}
		existing[entryID] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if len(entryIDs) != len(existing) {
		return ErrPlaylistOrder
	}
	seen := make(map[int64]bool, len(entryIDs))
	for _, entryID := range entryIDs {
		if !existing[entryID] || seen[entryID] {
			return ErrPlaylistOrder
		}
		seen[entryID] = true
	}

	base := time.Now().UnixMicro()
	for i, entryID := range entryIDs {
		res, err := tx.ExecContext(ctx,
			`update playlist_item set added_at = ? where id = ? and playlist_id = ?`,
			base-int64(i), entryID, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrPlaylistEntryNotFound
		}
	}
	if err := bumpPlaylistTx(ctx, tx, id, prevChanged); err != nil {
		return err
	}
	return tx.Commit()
}

// DeletePlaylistV1 deletes an owned playlist and its entries. revision is
// checked when non-nil. Missing or foreign playlists return ErrNotFound.
func (s *Store) DeletePlaylistV1(ctx context.Context, userID, id string, revision *int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, currentRevision, err := loadEditablePlaylistTx(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	if err := checkPlaylistRevision(revision, currentRevision); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from playlist_item where playlist_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from playlist where id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

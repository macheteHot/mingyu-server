package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Playlist struct {
	ID        string
	OwnerID   string
	OwnerName string
	Name      string
	Comment   string
	Public    bool
	CreatedAt string
	ChangedAt string
	Revision  int
	SongCount int
	Duration  float64
}

// Aggregate in the same statement as the playlist so listing a collection
// never holds a cursor while borrowing a second database connection. Count
// unresolved entries too.
const playlistColumns = `id, owner_id, name, comment, public, created_at, changed_at, revision,
 (select username from user where id = playlist.owner_id),
 (select count(*) from playlist_item where playlist_id = playlist.id),
 (select coalesce(sum(coalesce(t.duration,p.duration,0)),0) from playlist_item i
    left join track t on t.id=i.track_id and t.missing=0 and t.locked=1
    left join plugin_track p on p.id=i.track_id and t.id is null
      and not exists (select 1 from track h where h.id=i.track_id and h.missing=0)
    where i.playlist_id = playlist.id)`

func scanPlaylist(row interface{ Scan(...any) error }) (*Playlist, error) {
	var p Playlist
	var public int
	err := row.Scan(&p.ID, &p.OwnerID, &p.Name, &p.Comment, &public,
		&p.CreatedAt, &p.ChangedAt, &p.Revision, &p.OwnerName, &p.SongCount, &p.Duration)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Public = public != 0
	return &p, nil
}

// nextChanged returns a timestamp strictly later than prev, so two mutations
// within the same second still produce distinct ISO 8601 values. The public
// `changed` field keeps second precision for client compatibility.
func nextChanged(prev string) string {
	now := time.Now().UTC().Truncate(time.Second)
	if prev != "" {
		if prevTime, err := time.Parse(time.RFC3339, prev); err == nil && !now.After(prevTime) {
			now = prevTime.Add(time.Second)
		}
	}
	return now.Format(time.RFC3339)
}

func (s *Store) Playlists(ctx context.Context, userID string) ([]Playlist, error) {
	return s.listPlaylists(ctx, userID, "owner_id = ? or public = 1")
}

func (s *Store) listPlaylists(ctx context.Context, userID, filter string) ([]Playlist, error) {
	rows, err := s.db.QueryContext(ctx,
		`select `+playlistColumns+` from playlist where `+filter+` order by changed_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Playlist
	for rows.Next() {
		p, err := scanPlaylist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) Playlist(ctx context.Context, userID, id string) (*Playlist, error) {
	p, err := scanPlaylist(s.db.QueryRowContext(ctx,
		`select `+playlistColumns+` from playlist where id = ?`, id))
	if err != nil {
		return nil, err
	}
	if p.OwnerID != userID && !p.Public {
		return nil, ErrNotFound
	}
	return p, nil
}

func (s *Store) PlaylistTrackIDs(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`select track_id from playlist_item where playlist_id = ? order by added_at desc,id desc`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		ids = append(ids, t)
	}
	return ids, rows.Err()
}

// ErrPlaylistDuplicate is returned when a playlist operation would store the
// same track twice in one playlist.
var ErrPlaylistDuplicate = errors.New("duplicate playlist track")

// PlaylistDuplicateError identifies the repeated track id.
type PlaylistDuplicateError struct {
	SongID string
}

func (e *PlaylistDuplicateError) Error() string {
	return "duplicate playlist track: " + e.SongID
}

func (e *PlaylistDuplicateError) Unwrap() error { return ErrPlaylistDuplicate }

// firstDuplicateTrackID reports the first repeated id in trackIDs.
func firstDuplicateTrackID(trackIDs []string) (string, bool) {
	seen := make(map[string]bool, len(trackIDs))
	for _, id := range trackIDs {
		if seen[id] {
			return id, true
		}
		seen[id] = true
	}
	return "", false
}

type playlistItem struct {
	rowID int64
	ID    string
}

func playlistItems(ctx context.Context, db *sql.Tx, id string) ([]playlistItem, error) {
	rows, err := db.QueryContext(ctx,
		`select id,track_id from playlist_item where playlist_id = ? order by added_at desc,id desc`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []playlistItem
	for rows.Next() {
		var t playlistItem
		if err := rows.Scan(&t.rowID, &t.ID); err != nil {
			return nil, err
		}
		ids = append(ids, t)
	}
	return ids, rows.Err()
}

func (s *Store) CreatePlaylist(ctx context.Context, userID, name string, trackIDs []string) (*Playlist, error) {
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
		 values (?, ?, ?, '', 0, ?, ?, 1)`, id, userID, name, now, now); err != nil {
		return nil, err
	}
	if err := insertPlaylistItemsTx(ctx, tx, id, trackIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Playlist(ctx, userID, id)
}

// UpdatePlaylist applies incremental changes (name/comment/public, remove
// indexes and appended ids) in one transaction so concurrent readers never see
// a half-applied playlist.
func (s *Store) UpdatePlaylist(ctx context.Context, userID, id, name, comment string, public *bool, add []string, remove []int) error {
	edit := PlaylistEdit{Name: name, Public: public, Add: add, Remove: remove}
	if comment != "" {
		edit.Comment = &comment
	}
	return s.EditPlaylist(ctx, userID, id, &edit)
}

var ErrPlaylistChanged = errors.New("playlist changed")

// Remove addresses occurrences in the original list, preserving virtual IDs.
// Added tracks are deduplicated against the remaining entries and each other.
type PlaylistEdit struct {
	Name     string
	Comment  *string
	Public   *bool
	Add      []string
	Remove   []int
	Revision *int
}

func (s *Store) EditPlaylist(ctx context.Context, userID, id string, edit *PlaylistEdit) error {
	name, comment, public, remove := edit.Name, edit.Comment, edit.Public, edit.Remove
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var ownerID, prevChanged string
	var revision int
	err = tx.QueryRowContext(ctx,
		`select owner_id, changed_at, revision from playlist where id = ?`, id).Scan(&ownerID, &prevChanged, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ownerID != userID {
		return ErrNotFound
	}

	if edit.Revision != nil && revision != *edit.Revision {
		return ErrPlaylistChanged
	}
	ids, err := playlistItems(ctx, tx, id)
	if err != nil {
		return err
	}
	if len(remove) > 0 {
		drop := map[int]bool{}
		for _, idx := range remove {
			if edit.Revision != nil && (idx < 0 || idx >= len(ids) || drop[idx]) {
				return ErrPlaylistChanged
			}
			if idx >= 0 && idx < len(ids) {
				drop[idx] = true
			}
		}
		kept := ids[:0]
		for i, t := range ids {
			if drop[i] {
				if _, err := tx.ExecContext(ctx, `delete from playlist_item where id=?`, t.rowID); err != nil {
					return err
				}
			} else {
				kept = append(kept, t)
			}
		}
		ids = kept
	}
	seen := make(map[string]bool, len(ids)+len(edit.Add))
	for _, item := range ids {
		seen[item.ID] = true
	}
	for _, id := range edit.Add {
		if seen[id] {
			return &PlaylistDuplicateError{SongID: id}
		}
		seen[id] = true
	}

	if name != "" {
		if _, err := tx.ExecContext(ctx, `update playlist set name = ? where id = ?`, name, id); err != nil {
			return err
		}
	}
	if comment != nil {
		if _, err := tx.ExecContext(ctx, `update playlist set comment = ? where id = ?`, *comment, id); err != nil {
			return err
		}
	}
	if public != nil {
		if _, err := tx.ExecContext(ctx,
			`update playlist set public = ? where id = ?`, boolInt(*public), id); err != nil {
			return err
		}
	}
	if err := finishPlaylistEdit(ctx, tx, id, edit.Add, prevChanged); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplacePlaylist atomically replaces every entry of an existing playlist while
// keeping its id. An empty name leaves the current name untouched.
func (s *Store) ReplacePlaylist(ctx context.Context, userID, id, name string, trackIDs []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var ownerID, prevChanged string
	err = tx.QueryRowContext(ctx,
		`select owner_id, changed_at from playlist where id = ?`, id).Scan(&ownerID, &prevChanged)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ownerID != userID {
		return ErrNotFound
	}
	if name != "" {
		if _, err := tx.ExecContext(ctx, `update playlist set name = ? where id = ?`, name, id); err != nil {
			return err
		}
	}
	// A full replacement changes membership, never the date of retained
	// tracks. Insert new songs in request order, newest last.
	if dup, ok := firstDuplicateTrackID(trackIDs); ok {
		return &PlaylistDuplicateError{SongID: dup}
	}
	old, err := playlistItems(ctx, tx, id)
	if err != nil {
		return err
	}
	needed := map[string]int{}
	for _, trackID := range trackIDs {
		needed[trackID]++
	}
	kept := map[string]int{}
	for _, item := range old {
		if kept[item.ID] < needed[item.ID] {
			kept[item.ID]++
			continue
		}
		if _, err := tx.ExecContext(ctx, `delete from playlist_item where id=?`, item.rowID); err != nil {
			return err
		}
	}
	var add []string
	for _, trackID := range trackIDs {
		if kept[trackID] > 0 {
			kept[trackID]--
			continue
		}
		add = append(add, trackID)
	}
	if err := finishPlaylistEdit(ctx, tx, id, add, prevChanged); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeletePlaylist(ctx context.Context, userID, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `delete from playlist where id = ? and owner_id = ?`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `delete from playlist_item where playlist_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func insertPlaylistItemsTx(ctx context.Context, tx *sql.Tx, id string, items []string) error {
	added := time.Now().UnixMicro()
	for _, t := range items {
		if _, err := tx.ExecContext(ctx,
			`insert into playlist_item (playlist_id, track_id, added_at) values (?, ?, ?)`, id, t, added); err != nil {
			return err
		}
	}
	return nil
}

func finishPlaylistEdit(ctx context.Context, tx *sql.Tx, id string, items []string, prevChanged string) error {
	if err := insertPlaylistItemsTx(ctx, tx, id, items); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`update playlist set changed_at = ?, revision = revision + 1 where id = ?`,
		nextChanged(prevChanged), id)
	return err
}

// bumpPlaylistsForTrackTx updates every playlist that contains trackID before
// the track is deleted. Each playlist gets its own monotonic timestamp.
func bumpPlaylistsForTrackTx(ctx context.Context, tx *sql.Tx, trackID string) error {
	rows, err := tx.QueryContext(ctx,
		`select p.id, p.changed_at from playlist p
		  where p.id in (select playlist_id from playlist_item where track_id = ?)`, trackID)
	if err != nil {
		return err
	}
	type target struct{ id, changed string }
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.changed); err != nil {
			_ = rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, t := range targets {
		if _, err := tx.ExecContext(ctx,
			`update playlist set changed_at = ?, revision = revision + 1 where id = ?`,
			nextChanged(t.changed), t.id); err != nil {
			return err
		}
	}
	return nil
}

// PlaylistAlbums returns distinct cover candidates in first appearance order.
func (s *Store) PlaylistAlbums(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `select coalesce(t.album_id,v.album_id,'') as album
	 from playlist_item i left join track t on t.id=i.track_id and t.missing=0 and t.locked=1
	 left join source_prefix spx on instr(i.track_id,':')>0 and spx.prefix=substr(i.track_id,1,instr(i.track_id,':')-1)
	 left join track v on t.id is null and v.missing=0 and v.locked=1 and v.origin_type<>'' and spx.origin_type is not null
	 and v.origin_type=spx.origin_type and v.origin_id=substr(i.track_id,instr(i.track_id,':')+1)
	 where i.playlist_id=? group by album order by max(i.added_at) desc,max(i.id) desc`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		if a != "" {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

// LatestPlaylistChanged returns the newest changed_at among the owner's
// playlists. Empty when none exist.
func (s *Store) LatestPlaylistChanged(ctx context.Context, ownerID string) (string, error) {
	var changed string
	err := s.db.QueryRowContext(ctx,
		`select coalesce(max(changed_at),'') from playlist where owner_id = ?`, ownerID).Scan(&changed)
	return changed, err
}

// OwnedPlaylists lists every playlist owned by ownerID, regardless of the
// public flag.
func (s *Store) OwnedPlaylists(ctx context.Context, ownerID string) ([]Playlist, error) {
	return s.listPlaylists(ctx, ownerID, "owner_id = ?")
}

// OwnedPlaylist loads one playlist owned by ownerID.
func (s *Store) OwnedPlaylist(ctx context.Context, ownerID, id string) (*Playlist, error) {
	p, err := scanPlaylist(s.db.QueryRowContext(ctx,
		`select `+playlistColumns+` from playlist where id = ? and owner_id = ?`, id, ownerID))
	if err != nil {
		return nil, err
	}
	return p, nil
}

// SetPlaylistPublic toggles the public flag on an owned playlist without
// rewriting its entries. The revision/changed fields still advance so clients
// notice the change.
func (s *Store) SetPlaylistPublic(ctx context.Context, userID, id string, public bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var ownerID, prevChanged string
	err = tx.QueryRowContext(ctx,
		`select owner_id, changed_at from playlist where id = ?`, id).Scan(&ownerID, &prevChanged)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ownerID != userID {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`update playlist set public = ?, changed_at = ?, revision = revision + 1 where id = ?`,
		boolInt(public), nextChanged(prevChanged), id); err != nil {
		return err
	}
	return tx.Commit()
}

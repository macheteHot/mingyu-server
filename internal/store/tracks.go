package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

type Artist struct {
	ID         string
	Name       string
	SortName   string
	CoverArtID string
	CreatedAt  string
}

type Album struct {
	ID         string
	Name       string
	ArtistID   string
	ArtistName string
	CoverArtID string
	Year       int
	SongCount  int
	Duration   float64
	CreatedAt  string
	Pending    bool
}

type Track struct {
	ID            string
	LibraryID     int
	ArtistID      string
	AlbumID       string
	Title         string
	SortTitle     string
	TrackNo       int
	DiscNo        int
	Year          int
	Genre         string
	Duration      float64
	Size          int64
	FileMTime     int64
	FileMD5       string
	Suffix        string
	ContentType   string
	BitRate       int
	BitDepth      int
	Codec         string
	SampleRate    int
	Channels      int
	FilePath      string
	OriginType    string
	OriginID      string
	DownloadState string
	Missing       bool
	Locked        bool
	Note          string
	LyricState    string
	LyricSource   string
	CreatedAt     string
	UpdatedAt     string

	ArtistName      string
	ArtistCredit    string
	Artists         []ArtistRef
	AlbumName       string
	AlbumArtistName string
	HasCover        bool
}

const trackColumns = `t.id, t.library_id, t.artist_id, t.album_id, t.title, t.sort_title,
	t.track_no, t.disc_no, t.year, t.genre, t.duration, t.size, t.file_mtime, t.file_md5, t.suffix, t.content_type,
	t.bit_rate, t.bit_depth, t.codec, t.sample_rate, t.channels, t.file_path, t.origin_type, t.origin_id,
	t.download_state, t.missing, t.created_at, t.updated_at,
	coalesce(nullif(t.artist_credit, ''), ar.name, ''), coalesce(al.name, ''), coalesce(al.cover_art_id, '') <> '', t.locked, t.note,
	t.lyric_state, t.lyric_source, coalesce(album_credit.name,'')`

const trackJoins = ` from track t
	left join artist ar on ar.id = t.artist_id
	left join album al on al.id = t.album_id
	left join artist album_credit on album_credit.id=al.artist_id`

func scanTrack(row interface{ Scan(...any) error }) (Track, error) {
	var t Track
	var missing, locked int
	var hasCover bool
	err := row.Scan(&t.ID, &t.LibraryID, &t.ArtistID, &t.AlbumID, &t.Title, &t.SortTitle,
		&t.TrackNo, &t.DiscNo, &t.Year, &t.Genre, &t.Duration, &t.Size, &t.FileMTime, &t.FileMD5, &t.Suffix, &t.ContentType,
		&t.BitRate, &t.BitDepth, &t.Codec, &t.SampleRate, &t.Channels, &t.FilePath, &t.OriginType, &t.OriginID,
		&t.DownloadState, &missing, &t.CreatedAt, &t.UpdatedAt,
		&t.ArtistName, &t.AlbumName, &hasCover, &locked, &t.Note,
		&t.LyricState, &t.LyricSource, &t.AlbumArtistName)
	t.Missing = missing != 0
	t.Locked = locked != 0
	t.HasCover = hasCover
	t.ArtistCredit = t.ArtistName
	return t, err
}

// ---------------------------------------------------------------------------
// writes
// ---------------------------------------------------------------------------

func (s *Store) UpsertArtist(ctx context.Context, a Artist) error {
	_, err := s.db.ExecContext(ctx,
		`insert into artist (id, name, alias, sort_name, cover_art_id, created_at)
		 values (?, ?, ?, ?, ?, ?)
		 on conflict(id) do update set name = excluded.name, alias = excluded.alias,
		   sort_name = excluded.sort_name`,
		a.ID, a.Name, textutil.Simplify(a.Name), a.SortName, a.CoverArtID, Now())
	return err
}

func (s *Store) UpsertAlbum(ctx context.Context, a Album) error {
	_, err := s.db.ExecContext(ctx,
		`insert into album (id, name, alias, artist_id, year, cover_art_id, song_count, duration, created_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 on conflict(id) do update set name = excluded.name, alias = excluded.alias,
		   artist_id = excluded.artist_id, year = excluded.year, cover_art_id = excluded.cover_art_id`,
		a.ID, a.Name, textutil.Simplify(a.Name), a.ArtistID, a.Year, a.CoverArtID, a.SongCount, a.Duration, Now())
	return err
}

// UpsertTrack inserts or updates a track and returns the id that actually
// owns the row. A conflict on (origin_type, origin_id) keeps the original id,
// so a re-download or re-index of the same source video never breaks the
// playlists, annotations and play queues that already point at it.
func (s *Store) UpsertTrack(ctx context.Context, t Track) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if ok, err := refreshProtectedTrack(ctx, tx, t.ID, t); err != nil {
		return "", err
	} else if ok {
		return t.ID, tx.Commit()
	}
	var id string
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
	err = tx.QueryRowContext(ctx,
		`insert into track (id, library_id, artist_id, artist_credit, album_id, title, alias, sort_title, track_no, disc_no,
		   year, genre, duration, size, file_mtime, file_md5, suffix, content_type, bit_rate, bit_depth, codec, sample_rate, channels,
		   file_path, origin_type, origin_id, download_state, missing, created_at, updated_at)
		 values (coalesce((select id from plugin_track where source=? and remote_id=?), ?), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		 on conflict(id) do update set title = excluded.title, alias = excluded.alias,
		   sort_title = excluded.sort_title,
		   artist_id = excluded.artist_id, artist_credit = excluded.artist_credit, album_id = excluded.album_id, track_no = excluded.track_no,
		   disc_no = excluded.disc_no, year = excluded.year, genre = excluded.genre,
		   duration = excluded.duration, size = excluded.size, file_mtime = excluded.file_mtime,
		   file_md5 = excluded.file_md5, suffix = excluded.suffix,
		   content_type = excluded.content_type, bit_rate = excluded.bit_rate,
		   bit_depth = excluded.bit_depth, codec = excluded.codec,
		   sample_rate = excluded.sample_rate, channels = excluded.channels,
		   file_path = excluded.file_path, missing = 0, updated_at = excluded.updated_at
		 on conflict(origin_type, origin_id) where origin_type <> '' do update set
		   title = excluded.title, alias = excluded.alias, sort_title = excluded.sort_title,
		   artist_id = excluded.artist_id, artist_credit = excluded.artist_credit, album_id = excluded.album_id, track_no = excluded.track_no,
		   disc_no = excluded.disc_no, year = excluded.year, genre = excluded.genre,
		   duration = excluded.duration, size = excluded.size, file_mtime = excluded.file_mtime,
		   file_md5 = excluded.file_md5, suffix = excluded.suffix,
		   content_type = excluded.content_type, bit_rate = excluded.bit_rate,
		   bit_depth = excluded.bit_depth, codec = excluded.codec,
		   sample_rate = excluded.sample_rate, channels = excluded.channels,
		   file_path = excluded.file_path, download_state = excluded.download_state,
		   missing = 0, updated_at = excluded.updated_at
		 on conflict(library_id, file_path) where file_path <> '' do update set
		   title = excluded.title, alias = excluded.alias, sort_title = excluded.sort_title,
		   artist_id = excluded.artist_id, artist_credit = excluded.artist_credit, album_id = excluded.album_id, track_no = excluded.track_no,
		   disc_no = excluded.disc_no, year = excluded.year, genre = excluded.genre,
		   duration = excluded.duration, size = excluded.size, file_mtime = excluded.file_mtime,
		   file_md5 = excluded.file_md5, suffix = excluded.suffix,
		   content_type = excluded.content_type, bit_rate = excluded.bit_rate,
		   bit_depth = excluded.bit_depth, codec = excluded.codec,
		   sample_rate = excluded.sample_rate, channels = excluded.channels,
		   download_state = excluded.download_state,
		   missing = 0, updated_at = excluded.updated_at,
		   origin_type = case when excluded.origin_type <> '' then excluded.origin_type else track.origin_type end,
		   origin_id = case when excluded.origin_type <> '' then excluded.origin_id else track.origin_id end
		 returning id`,
		t.OriginType, t.OriginID, t.ID, t.LibraryID, artistID, credit, t.AlbumID, t.Title, textutil.Simplify(t.Title), t.SortTitle, t.TrackNo, t.DiscNo,
		t.Year, t.Genre, t.Duration, t.Size, t.FileMTime, t.FileMD5, t.Suffix, t.ContentType, t.BitRate, t.BitDepth, t.Codec, t.SampleRate,
		t.Channels, t.FilePath, t.OriginType, t.OriginID, t.DownloadState, Now(), Now()).Scan(&id)
	if err != nil {
		return "", err
	}
	if err := syncTrackArtistsTx(ctx, tx, id, artists); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

func firstNonEmptyStore(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ResetMissing flags every file-backed track of a library as missing; the scan
// then clears the flag for files it still sees. Rows without a file (online
// results that were never downloaded) are left alone.
func (s *Store) ResetMissing(ctx context.Context, libraryID int) error {
	_, err := s.db.ExecContext(ctx,
		`update track set missing = 1 where library_id = ? and file_path <> '' and file_path not like ?`, libraryID, libraryfs.IncomingDir+"/%")
	return err
}

// SetTrackNote updates the per-track note and leaves the lock state alone.
func (s *Store) SetTrackNote(ctx context.Context, id, note string) error {
	res, err := s.db.ExecContext(ctx, `update track set note = ?, updated_at = ? where id = ?`, note, Now(), id)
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

// SetTrackNoteIfEmpty stores an automatically captured note without
// overwriting one the user already edited.
func (s *Store) SetTrackNoteIfEmpty(ctx context.Context, id, note string) error {
	_, err := s.db.ExecContext(ctx,
		`update track set note = ?, updated_at = ? where id = ? and note = ''`, note, Now(), id)
	return err
}

// SetTrackLocked prevents (or allows) AI cleanup from touching a track. A
// scraped (locked) track is part of the visible library, so album stats are
// refreshed in the same transaction.
func (s *Store) SetTrackLocked(ctx context.Context, id string, locked bool) error {
	value := 0
	if locked {
		value = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var albumID string
	if err := tx.QueryRowContext(ctx, `select album_id from track where id = ?`, id).Scan(&albumID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	res, err := tx.ExecContext(ctx, `update track set locked = ?, updated_at = ? where id = ?`, value, Now(), id)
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
	if locked {
		if _, err := tx.ExecContext(ctx, `delete from cleanup_queue where track_id = ?`, id); err != nil {
			return err
		}
	}
	if err := refreshAlbumStatsTx(ctx, tx, albumID); err != nil {
		return err
	}
	return tx.Commit()
}

// LockTracks marks file-backed pending tracks as scraped/locked in one
// transaction, removes them from the cleanup queue and refreshes affected
// album stats. Already locked tracks are left untouched.
func (s *Store) LockTracks(ctx context.Context, ids []string) (int64, error) {
	cleaned := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id != "" && !seen[id] {
			seen[id] = true
			cleaned = append(cleaned, id)
		}
	}
	if len(cleaned) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := Now()
	albums := map[string]bool{}
	var total int64
	const batch = 400
	for start := 0; start < len(cleaned); start += batch {
		end := min(start+batch, len(cleaned))
		chunk := cleaned[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		idArgs := make([]any, len(chunk))
		for i, id := range chunk {
			idArgs[i] = id
		}
		rows, err := tx.QueryContext(ctx, `select distinct album_id from track
			where id in (`+placeholders+`) and locked = 0 and missing = 0 and file_path <> ''`, idArgs...)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var albumID string
			if err := rows.Scan(&albumID); err != nil {
				_ = rows.Close()
				return 0, err
			}
			if albumID != "" {
				albums[albumID] = true
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return 0, err
		}
		_ = rows.Close()

		updateArgs := make([]any, 0, len(chunk)+1)
		updateArgs = append(updateArgs, now)
		updateArgs = append(updateArgs, idArgs...)
		res, err := tx.ExecContext(ctx, `update track set locked = 1, updated_at = ?
			where id in (`+placeholders+`) and locked = 0 and missing = 0 and file_path <> ''`, updateArgs...)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		total += n
		if _, err := tx.ExecContext(ctx, `delete from cleanup_queue where track_id in (`+placeholders+`)`, idArgs...); err != nil {
			return 0, err
		}
	}
	for albumID := range albums {
		if err := refreshAlbumStatsTx(ctx, tx, albumID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return total, nil
}

// DeleteTrack removes a track and its references, compacting affected queues.
func (s *Store) DeleteTrack(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := bumpPlaylistsForTrackTx(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from playlist_item where track_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from annotation where item_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from playback_events where song_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from song_issue where track_id = ?`, id); err != nil {
		return err
	}
	if err := removeTrackFromQueuesTx(ctx, tx, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `delete from track where id = ?`, id)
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

// RefreshAlbumStats recomputes song_count and duration from scraped tracks.
// Unscraped tracks are treated as not yet in the library.
func (s *Store) RefreshAlbumStats(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		update album set
		  song_count = (select count(*) from track t where t.album_id = album.id and t.missing = 0 and t.locked = 1),
		  duration   = (select coalesce(sum(t.duration), 0) from track t where t.album_id = album.id and t.missing = 0 and t.locked = 1)`)
	return err
}

func refreshAlbumStatsTx(ctx context.Context, tx *sql.Tx, albumIDs ...string) error {
	for _, albumID := range albumIDs {
		if albumID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `update album set
		  song_count = (select count(*) from track t where t.album_id = album.id and t.missing = 0 and t.locked = 1),
		  duration   = (select coalesce(sum(t.duration), 0) from track t where t.album_id = album.id and t.missing = 0 and t.locked = 1)
		  where id = ?`, albumID); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// reads
// ---------------------------------------------------------------------------

func (s *Store) Track(ctx context.Context, id string) (*Track, error) {
	row := s.db.QueryRowContext(ctx, `select `+trackColumns+trackJoins+` where t.id = ? and t.missing = 0`, id)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Track{t}
	if err := s.loadTrackArtists(ctx, list); err != nil {
		return nil, err
	}
	t = list[0]
	return &t, nil
}

// VisibleTrack loads a scraped track that is visible in the library.
func (s *Store) VisibleTrack(ctx context.Context, id string) (*Track, error) {
	row := s.db.QueryRowContext(ctx, `select `+trackColumns+trackJoins+
		` where t.id = ? and t.missing = 0 and t.locked = 1`, id)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Track{t}
	if err := s.loadTrackArtists(ctx, list); err != nil {
		return nil, err
	}
	t = list[0]
	return &t, nil
}

// VisibleTrackByOrigin resolves a scraped track by its external origin id.
func (s *Store) VisibleTrackByOrigin(ctx context.Context, originType, originID string) (*Track, error) {
	row := s.db.QueryRowContext(ctx, `select `+trackColumns+trackJoins+
		` where t.origin_type = ? and t.origin_id = ? and t.missing = 0 and t.locked = 1`,
		originType, originID)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Track{t}
	if err := s.loadTrackArtists(ctx, list); err != nil {
		return nil, err
	}
	t = list[0]
	return &t, nil
}

// TracksByIDs loads several tracks at once, keyed by id. Ids without a row are
// simply absent from the map; callers keep their own order. The ids are sent in
// batches because SQLite bounds the number of host parameters per statement.
func (s *Store) TracksByIDs(ctx context.Context, ids []string) (map[string]Track, error) {
	return s.tracksByIDs(ctx, ids, false)
}

// VisibleTracksByIDs is TracksByIDs restricted to scraped library tracks.
func (s *Store) VisibleTracksByIDs(ctx context.Context, ids []string) (map[string]Track, error) {
	return s.tracksByIDs(ctx, ids, true)
}

func (s *Store) tracksByIDs(ctx context.Context, ids []string, visibleOnly bool) (map[string]Track, error) {
	const batch = 400
	out := make(map[string]Track, len(ids))
	filter := ``
	if visibleOnly {
		filter = ` and t.missing = 0 and t.locked = 1`
	}
	for start := 0; start < len(ids); start += batch {
		end := min(start+batch, len(ids))
		chunk := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx,
			`select `+trackColumns+trackJoins+` where t.id in (`+placeholders+`)`+filter, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t, err := scanTrack(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[t.ID] = t
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	list := make([]Track, 0, len(out))
	for _, t := range out {
		list = append(list, t)
	}
	if err := s.loadTrackArtists(ctx, list); err != nil {
		return nil, err
	}
	for i := range list {
		out[list[i].ID] = list[i]
	}
	return out, nil
}

func (s *Store) TracksByAlbum(ctx context.Context, albumID string) ([]Track, error) {
	return s.tracks(ctx, `select `+trackColumns+trackJoins+
		` where t.album_id = ? and t.missing = 0 order by t.disc_no, t.track_no, t.sort_title`, albumID)
}

// AllTracks returns every visible (scraped) track in browse order.
func (s *Store) AllTracks(ctx context.Context) ([]Track, error) {
	return s.tracks(ctx, `select `+trackColumns+trackJoins+
		` where t.missing = 0 and t.locked = 1 order by ar.sort_name collate nocase, al.name collate nocase, t.disc_no, t.track_no, t.sort_title`)
}

// StagedDownloads returns completed downloads only. A short grace period lets
// the downloader finish saving the original metadata and embedded lyrics.
func (s *Store) StagedDownloads(ctx context.Context, before string) ([]Track, error) {
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.missing=0 and t.origin_type<>'' and t.download_state='done'
		and t.file_path glob ? and t.updated_at<=? order by t.updated_at,t.id limit 200`, libraryfs.IncomingDir+"/*", before)
}

func (s *Store) DownloadedTracks(ctx context.Context) ([]Track, error) {
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.missing=0 and t.origin_type<>'' and t.download_state='done' and t.file_path<>''
		order by ar.sort_name collate nocase,al.name collate nocase,t.disc_no,t.track_no,t.sort_title`)
}

// losslessTrackSQL matches formats whose bitrate is not a lossy quality
// ceiling, so a low-bitrate lossless file is never flagged as low quality.
const losslessTrackSQL = `(lower(coalesce(t.codec,'')) in ('flac','alac','ape','wavpack')
	or lower(coalesce(t.codec,'')) like 'pcm_%'
	or lower(coalesce(t.codec,'')) like 'dsd_%'
	or lower(t.suffix) in ('flac','wav','aiff','aif','ape','dsf','dff'))`

func lowBitrateWhere(threshold int, query string) (string, []any) {
	if threshold <= 0 {
		threshold = 320
	}
	where := `t.missing = 0 and t.locked = 1 and t.file_path <> '' and t.bit_rate > 0 and t.bit_rate < ? and not ` + losslessTrackSQL
	args := []any{threshold}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + q + "%"
		where += ` and (t.title like ? or t.alias like ? or t.id like ?
			or t.file_path like ? or coalesce(nullif(t.artist_credit,''),ar.name,'') like ?
			or exists (select 1 from track_artist ta join artist a on a.id=ta.artist_id
				where ta.track_id=t.id and (a.name like ? or a.alias like ?))
			or coalesce(ar.alias,'') like ? or coalesce(al.name,'') like ?
			or coalesce(al.alias,'') like ? or coalesce(nullif(t.origin_type,''),'local') like ?
			or t.origin_id like ?)`
		for range 12 {
			args = append(args, like)
		}
	}
	return where, args
}

// LowBitrateTracks lists visible lossy tracks whose bitrate is below threshold
// kbps, lowest bitrate first.
func (s *Store) LowBitrateTracks(ctx context.Context, threshold int, query string, limit, offset int) ([]Track, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	where, args := lowBitrateWhere(threshold, query)
	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*)`+trackJoins+` where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	list, err := s.tracks(ctx, `select `+trackColumns+trackJoins+` where `+where+`
		order by t.bit_rate asc, ar.sort_name collate nocase, al.name collate nocase,
			t.disc_no, t.track_no, t.sort_title, t.id
		limit ? offset ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// LowBitrateTracksExport returns every visible lossy track below threshold so
// administrators can export the complete list without pagination.
func (s *Store) LowBitrateTracksExport(ctx context.Context, threshold int, query string) ([]Track, error) {
	where, args := lowBitrateWhere(threshold, query)
	return s.tracks(ctx, `select `+trackColumns+trackJoins+` where `+where+`
		order by t.bit_rate asc, ar.sort_name collate nocase, al.name collate nocase,
			t.disc_no, t.track_no, t.sort_title, t.id`, args...)
}

// TrackByOrigin finds a downloaded track by its external video id.
func (s *Store) TrackByOrigin(ctx context.Context, originType, originID string) (*Track, error) {
	row := s.db.QueryRowContext(ctx, `select `+trackColumns+trackJoins+
		` where t.origin_type = ? and t.origin_id = ? and t.missing = 0`, originType, originID)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Track{t}
	if err := s.loadTrackArtists(ctx, list); err != nil {
		return nil, err
	}
	t = list[0]
	return &t, nil
}

// OriginIDs returns which of the given external ids are already in the library.
func (s *Store) OriginIDs(ctx context.Context, originType string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`select origin_id from track where origin_type = ? and origin_id <> '' and missing = 0 and locked = 1`, originType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if wanted[id] {
			out[id] = true
		}
	}
	return out, rows.Err()
}

func (s *Store) tracks(ctx context.Context, query string, args ...any) ([]Track, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if err := s.loadTrackArtists(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// UncleanedTracks returns downloaded tracks that have no cached model result
// yet. cachePrefix is the AI cache key prefix ("v2:"), so the check stays in
// sync with the code that writes the cache. Locked tracks are never selected.
func (s *Store) UncleanedTracks(ctx context.Context, cachePrefix string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 200
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.origin_type <> '' and t.missing = 0 and t.file_path <> ''
		  and t.locked = 0
		  and not exists (
		    select 1 from ai_cache c
		     where c.video_id = ? || t.origin_type || ':' || t.origin_id)
		order by t.updated_at limit ?`, cachePrefix, limit)
}

func (s *Store) CountUncleaned(ctx context.Context, cachePrefix string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from track t
		where t.origin_type <> '' and t.missing = 0 and t.file_path <> ''
		  and t.locked = 0
		  and not exists (
		    select 1 from ai_cache c
		     where c.video_id = ? || t.origin_type || ':' || t.origin_id)`, cachePrefix).Scan(&n)
	return n, err
}

// UncleanedTracksSince returns pending online tracks created at or after since.
// Auto cleanup uses it so tracks that existed before the cleanup baseline are
// treated as backlog instead of being sent to the model on startup.
func (s *Store) UncleanedTracksSince(ctx context.Context, cachePrefix, since string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 200
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.origin_type <> '' and t.missing = 0 and t.file_path <> ''
		  and t.locked = 0 and t.created_at >= ?
		  and not exists (
		    select 1 from ai_cache c
		     where c.video_id = ? || t.origin_type || ':' || t.origin_id)
		order by t.updated_at limit ?`, since, cachePrefix, limit)
}

// CountUncleanedSince counts pending online tracks created at or after since.
func (s *Store) CountUncleanedSince(ctx context.Context, cachePrefix, since string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from track t
		where t.origin_type <> '' and t.missing = 0 and t.file_path <> ''
		  and t.locked = 0 and t.created_at >= ?
		  and not exists (
		    select 1 from ai_cache c
		     where c.video_id = ? || t.origin_type || ':' || t.origin_id)`, since, cachePrefix).Scan(&n)
	return n, err
}

// UncleanedTracksBefore returns pending online tracks created before before.
func (s *Store) UncleanedTracksBefore(ctx context.Context, cachePrefix, before string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 200
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.origin_type <> '' and t.missing = 0 and t.file_path <> ''
		  and t.locked = 0 and t.created_at < ?
		  and not exists (
		    select 1 from ai_cache c
		     where c.video_id = ? || t.origin_type || ':' || t.origin_id)
		order by t.updated_at limit ?`, before, cachePrefix, limit)
}

// CountUncleanedBefore counts pending online tracks created before before.
func (s *Store) CountUncleanedBefore(ctx context.Context, cachePrefix, before string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from track t
		where t.origin_type <> '' and t.missing = 0 and t.file_path <> ''
		  and t.locked = 0 and t.created_at < ?
		  and not exists (
		    select 1 from ai_cache c
		     where c.video_id = ? || t.origin_type || ':' || t.origin_id)`, before, cachePrefix).Scan(&n)
	return n, err
}

func (s *Store) TrackCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from track where missing = 0 and locked = 1`).Scan(&n)
	return n, err
}

func (s *Store) AlbumCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from album al
		where al.song_count > 0
		  and exists (select 1 from track t
		               where t.album_id = al.id and t.missing = 0 and t.locked = 1)`).Scan(&n)
	return n, err
}

func (s *Store) ArtistCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`select count(*) from artist a where `+artistVisibleWhere).Scan(&n)
	return n, err
}

// TracksWithoutCodec lists rows whose codec is still unknown, for containers
// that can hold more than one codec.
func (s *Store) TracksWithoutCodec(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.codec = '' and t.missing = 0 and t.file_path <> ''
		  and lower(t.suffix) in ('m4a', 'mp4', 'mp3', 'ogg', 'oga', 'opus', 'webm')
		order by t.id limit ?`, limit)
}

// SetTrackCodec records the probed audio codec.
func (s *Store) SetTrackCodec(ctx context.Context, id, codec string) error {
	_, err := s.db.ExecContext(ctx, `update track set codec = ? where id = ?`, codec, id)
	return err
}

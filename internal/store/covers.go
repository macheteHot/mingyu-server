package store

import "context"

func (s *Store) SetArtistCover(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `update artist set cover_art_id=? where id=?`, id, id)
	return err
}

// ArtistsNeedingCovers returns artists with playable tracks and no portrait,
// excluding artists that still have unscraped tracks and recent misses so a
// sweep always uses finished metadata and makes progress. More-used artists
// come first.
func (s *Store) ArtistsNeedingCovers(ctx context.Context, retryBefore string) ([]Artist, error) {
	rows, err := s.db.QueryContext(ctx, `
		with stats as (
		  select ta.artist_id as artist_id, count(*) as n
		    from track_artist ta join track t on t.id = ta.track_id
		   where t.missing = 0
		   group by ta.artist_id
		)
		select a.id, a.name, a.sort_name, a.cover_art_id, a.created_at
		  from artist a join stats s on s.artist_id = a.id
		 where a.cover_art_id = ''
		   and not exists (
		     select 1 from track_artist ta join track t on t.id = ta.track_id
		      where ta.artist_id = a.id and t.missing = 0 and t.locked = 0)
		   and not exists (
		     select 1 from artist_cover_attempt c
		      where c.artist_id = a.id and c.checked_at > ?)
		 order by s.n desc, a.sort_name collate nocase, a.id`, retryBefore)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Artist
	for rows.Next() {
		var a Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.SortName, &a.CoverArtID, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) MarkArtistCoverAttempt(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `
		insert into artist_cover_attempt (artist_id, checked_at) values (?, ?)
		on conflict(artist_id) do update set checked_at = excluded.checked_at`,
		id, Now())
	return err
}

func (s *Store) ClearArtistCoverAttempt(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `delete from artist_cover_attempt where artist_id = ?`, id)
	return err
}

// Cover kinds recorded on album.cover_kind. "placeholder" is the generated
// gradient the scanner writes when an album has no artwork: it is the only
// kind a later scan may replace, so a real cover fetched by hand or from an
// online lookup is never overwritten by a directory image.
const (
	CoverPlaceholder = "placeholder"
	CoverUpload      = "upload"
	CoverPlugin      = "plugin"
	CoverFile        = "file"
	CoverDir         = "dir"
	CoverEmbedded    = "embedded"
	CoverReal        = "real"
	// CoverPlaceholderMiss marks a placeholder that could not be filled; it is
	// skipped by later sweeps so a run always makes progress.
	CoverPlaceholderMiss = "placeholder-miss"
)

// AlbumCoverKind returns the recorded kind, or "" when the album was never
// classified.
func (s *Store) AlbumCoverKind(ctx context.Context, albumID string) string {
	var kind string
	if err := s.db.QueryRowContext(ctx,
		`select cover_kind from album where id = ?`, albumID).Scan(&kind); err != nil {
		return ""
	}
	return kind
}

// SetAlbumCoverKind records how the album cover was obtained.
func (s *Store) SetAlbumCoverKind(ctx context.Context, albumID, kind string) error {
	_, err := s.db.ExecContext(ctx,
		`update album set cover_kind = ? where id = ?`, kind, albumID)
	return err
}

// CoverTarget is the minimum an online cover lookup needs.
type CoverTarget struct {
	AlbumID string
	Artist  string
	Album   string
}

// AlbumsNeedingCovers lists albums whose cover is still the generated
// placeholder and whose visible tracks are all scraped, so an online lookup
// uses finished metadata.
func (s *Store) AlbumsNeedingCovers(ctx context.Context, limit int) ([]CoverTarget, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`select al.id, coalesce(ar.name, ''), al.name
		   from album al left join artist ar on ar.id = al.artist_id
		  where al.cover_kind = ? and al.song_count > 0
		    and exists (select 1 from track t
		                 where t.album_id = al.id and t.missing = 0 and t.locked = 1)
		    and not exists (select 1 from track t
		                     where t.album_id = al.id and t.missing = 0 and t.locked = 0)
		  order by ar.sort_name collate nocase, al.name collate nocase
		  limit ?`, CoverPlaceholder, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CoverTarget
	for rows.Next() {
		var t CoverTarget
		if err := rows.Scan(&t.AlbumID, &t.Artist, &t.Album); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AlbumsWithUnknownCoverKind lists albums whose cover file exists but was
// never classified (rows written before cover_kind existed).
func (s *Store) AlbumsWithUnknownCoverKind(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`select id from album where cover_kind = '' and cover_art_id <> '' order by id limit ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AlbumsWithPlaceholderCoverKinds lists albums currently marked as placeholder
// or missed so startup can repair rows whose cached JPEG is actually real
// (for example after a cover file was restored out of band).
func (s *Store) AlbumsWithPlaceholderCoverKinds(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id from album where cover_kind in (?, ?) and cover_art_id <> '' order by id`,
		CoverPlaceholder, CoverPlaceholderMiss)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CountAlbumsNeedingCovers counts albums showing the placeholder whose visible
// tracks are all scraped and can enter the cover queue.
func (s *Store) CountAlbumsNeedingCovers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`select count(*) from album al
		  where al.cover_kind = ? and al.song_count > 0
		    and exists (select 1 from track t
		                 where t.album_id = al.id and t.missing = 0 and t.locked = 1)
		    and not exists (select 1 from track t
		                     where t.album_id = al.id and t.missing = 0 and t.locked = 0)`,
		CoverPlaceholder).Scan(&n)
	return n, err
}

// AlbumMetadataPending reports whether an album still has unscraped visible
// tracks, in which case clients should not cache its metadata or cover.
func (s *Store) AlbumMetadataPending(ctx context.Context, albumID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select exists(
		select 1 from track where album_id = ? and missing = 0 and locked = 0)`, albumID).Scan(&n)
	return n != 0, err
}

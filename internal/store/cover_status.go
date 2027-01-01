package store

import "context"

// ArtistCoverRow is one artist and its portrait backfill state.
type ArtistCoverRow struct {
	ID           string
	Name         string
	CoverArtID   string
	SongCount    int
	AlbumCount   int
	PendingCount int
	LastAttempt  string
}

// AlbumCoverRow is one album whose cover is still missing or previously failed.
type AlbumCoverRow struct {
	ID           string
	Name         string
	Artist       string
	CoverArtID   string
	CoverKind    string
	SongCount    int
	PendingCount int
	Year         int
}

// ArtistCoverRows lists all visible artists with their cover state, ordered
// with missing covers first and most-used artists before the rest.
func (s *Store) ArtistCoverRows(ctx context.Context) ([]ArtistCoverRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		select a.id, a.name, a.cover_art_id,
		  (select count(*) from track_artist ta join track t on t.id = ta.track_id
		    where ta.artist_id = a.id and t.missing = 0),
		  (select count(*) from album al where al.artist_id = a.id and al.song_count > 0),
		  (select count(*) from track_artist ta join track t on t.id = ta.track_id
		    where ta.artist_id = a.id and t.missing = 0 and t.locked = 0),
		  coalesce(c.checked_at, '')
		from artist a
		left join artist_cover_attempt c on c.artist_id = a.id
		where `+artistVisibleWhere+`
		order by case when a.cover_art_id = '' then 0 else 1 end,
		  (select count(*) from track_artist ta join track t on t.id = ta.track_id
		    where ta.artist_id = a.id and t.missing = 0) desc,
		  a.sort_name collate nocase, a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArtistCoverRow
	for rows.Next() {
		var r ArtistCoverRow
		if err := rows.Scan(&r.ID, &r.Name, &r.CoverArtID, &r.SongCount, &r.AlbumCount, &r.PendingCount, &r.LastAttempt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ClearAllArtistCoverAttempts removes every artist portrait cooldown marker so
// the next automatic sweep retries previously failed lookups immediately.
func (s *Store) ClearAllArtistCoverAttempts(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `delete from artist_cover_attempt`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AlbumCoverRows lists visible albums whose cover is still a generated
// placeholder or a recorded miss, ordered by artist then album name.
func (s *Store) AlbumCoverRows(ctx context.Context) ([]AlbumCoverRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		select al.id, al.name, coalesce(ar.name, ''),
		  coalesce(nullif(al.cover_art_id, ''), al.id), al.cover_kind,
		  al.song_count,
		  (select count(*) from track t
		    where t.album_id = al.id and t.missing = 0 and t.locked = 0),
		  al.year
		from album al left join artist ar on ar.id = al.artist_id
		where al.song_count > 0 and al.cover_kind in (?, ?)
		order by ar.sort_name collate nocase, al.name collate nocase, al.id`,
		CoverPlaceholder, CoverPlaceholderMiss)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlbumCoverRow
	for rows.Next() {
		var r AlbumCoverRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Artist, &r.CoverArtID, &r.CoverKind, &r.SongCount, &r.PendingCount, &r.Year); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ResetAlbumCoverMisses returns placeholder-miss albums to the normal
// placeholder state so the next sweep retries them.
func (s *Store) ResetAlbumCoverMisses(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`update album set cover_kind = ? where cover_kind = ?`,
		CoverPlaceholder, CoverPlaceholderMiss)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

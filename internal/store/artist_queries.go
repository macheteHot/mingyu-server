package store

import "context"

// TopSongs orders an artist's tracks by the accumulated play count, then by
// album/track order for ties.
func (s *Store) TopSongs(ctx context.Context, artistID string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		left join (select item_id, sum(play_count) as plays from annotation
		            where item_type = 'track' group by item_id) p on p.item_id = t.id
		where t.missing = 0 and t.artist_id = ?
		order by coalesce(p.plays, 0) desc, t.disc_no, t.track_no, t.sort_title
		limit ?`, artistID, limit)
}

// SimilarArtists returns local artists that share at least one genre with the
// target artist. It is a local substitute for an external similarity service.
func (s *Store) SimilarArtists(ctx context.Context, artistID string, limit int) ([]Artist, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`select a.id, a.name, a.sort_name, a.cover_art_id, a.created_at
		   from artist a
		  where a.id <> ?
		    and exists (
		      select 1 from track t1 join track t2 on t1.genre = t2.genre
		       where t1.artist_id = ? and t2.artist_id = a.id
		         and t1.missing = 0 and t2.missing = 0 and t1.genre <> '')
		  order by a.sort_name collate nocase limit ?`, artistID, artistID, limit)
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

// SimilarTracks returns random tracks by the artist plus tracks sharing one of
// its genres, with same-artist songs ordered first.
func (s *Store) SimilarTracks(ctx context.Context, artistID string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.missing = 0 and (
		  t.artist_id = ?
		  or (t.genre <> '' and t.genre in (
		        select distinct genre from track
		         where artist_id = ? and missing = 0 and genre <> '')))
		order by case when t.artist_id = ? then 0 else 1 end, random()
		limit ?`, artistID, artistID, artistID, limit)
}

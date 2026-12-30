package store

import "context"

// trackByArtist matches a track credited to an artist through track_artist,
// keeping the primary track.artist_id as a fallback for legacy rows. It binds
// the artist id twice.
const trackByArtist = `(t.artist_id = ? or exists (select 1 from track_artist ta where ta.track_id = t.id and ta.artist_id = ?))`

// albumByArtist matches an album owned by an artist or holding a visible track
// credited to them. It binds the artist id three times.
const albumByArtist = `(al.artist_id = ? or exists (select 1 from track t where t.album_id = al.id and t.missing = 0 and (t.artist_id = ? or exists (select 1 from track_artist ta where ta.track_id = t.id and ta.artist_id = ?))))`

// artistTrackCondition is trackByArtist correlated with the outer artist alias
// "a" (no bind parameters).
const artistTrackCondition = `(t.artist_id = a.id or exists (select 1 from track_artist ta where ta.track_id = t.id and ta.artist_id = a.id))`

// artistAlbumCondition is albumByArtist correlated with the outer artist alias
// "a" (no bind parameters).
const artistAlbumCondition = `(al.artist_id = a.id or exists (select 1 from track t where t.album_id = al.id and t.missing = 0 and (t.artist_id = a.id or exists (select 1 from track_artist ta where ta.track_id = t.id and ta.artist_id = a.id))))`

// artistVisibleWhere matches an artist that has at least one visible credited
// track or owns a visible album. Each branch is indexed separately; combining
// them as an OR inside one correlated track subquery forces a full track scan
// per artist.
const artistVisibleWhere = `(exists (select 1 from track_artist ta join track t on t.id = ta.track_id where ta.artist_id = a.id and t.missing = 0) or exists (select 1 from track t where t.artist_id = a.id and t.missing = 0 and not exists (select 1 from track_artist ta2 where ta2.track_id = t.id)) or exists (select 1 from album al where al.artist_id = a.id and al.song_count > 0))`

// TopSongs orders an artist's tracks by the accumulated play count, then by
// album/track order for ties.
func (s *Store) TopSongs(ctx context.Context, artistID string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		left join (select item_id, sum(play_count) as plays from annotation
		            where item_type = 'track' group by item_id) p on p.item_id = t.id
		where t.missing = 0 and `+trackByArtist+`
		order by coalesce(p.plays, 0) desc, t.disc_no, t.track_no, t.sort_title
		limit ?`, artistID, artistID, limit)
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
		       where t1.missing = 0 and t2.missing = 0 and t1.genre <> ''
		         and (t1.artist_id = ? or exists (select 1 from track_artist ta1 where ta1.track_id = t1.id and ta1.artist_id = ?))
		         and (t2.artist_id = a.id or exists (select 1 from track_artist ta2 where ta2.track_id = t2.id and ta2.artist_id = a.id)))
		  order by a.sort_name collate nocase limit ?`, artistID, artistID, artistID, limit)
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
		  `+trackByArtist+`
		  or (t.genre <> '' and t.genre in (
		        select distinct x.genre from track x
		         where x.missing = 0 and x.genre <> ''
		           and (x.artist_id = ? or exists (select 1 from track_artist ta2 where ta2.track_id = x.id and ta2.artist_id = ?)))))
		order by case when `+trackByArtist+` then 0 else 1 end, random()
		limit ?`, artistID, artistID, artistID, artistID, artistID, artistID, limit)
}

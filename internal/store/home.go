package store

import (
	"context"
	"database/sql"
	"errors"
)

// StateRevision returns the monotonic revision of catalog, library and
// per-user state. It is cheap (a single row lookup) and suitable for cache
// keys and ETags.
func (s *Store) StateRevision(ctx context.Context) (int64, error) {
	var rev int64
	err := s.db.QueryRowContext(ctx, `select revision from state_revision where id = 1`).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return rev, err
}

// HomeGenreStat is one genre row with counts and an optional album cover id
// chosen from a visible track in that genre.
type HomeGenreStat struct {
	Name       string
	SongCount  int
	AlbumCount int
	CoverArtID string
}

// HomeGenresV1 returns non-empty genres ordered by visible song count
// descending, then case-insensitive name, including a representative album
// cover id when one exists. Both counts and covers are computed in a single
// query without per-genre round trips.
func (s *Store) HomeGenresV1(ctx context.Context) ([]HomeGenreStat, error) {
	rows, err := s.db.QueryContext(ctx, `
		with genre_stats as (
			select genre,
			       count(*) as song_count,
			       count(distinct case when album_id <> '' then album_id end) as album_count
			  from track
			 where missing = 0 and locked = 1 and genre <> ''
			 group by genre
		),
		genre_covers as (
			select t.genre, min(al.cover_art_id) as cover_art_id
			  from track t
			  join album al on al.id = t.album_id
			 where t.missing = 0 and t.locked = 1 and t.genre <> '' and al.cover_art_id <> ''
			 group by t.genre
		)
		select gs.genre, gs.song_count, gs.album_count, coalesce(gc.cover_art_id, '')
		  from genre_stats gs
		  left join genre_covers gc on gc.genre = gs.genre
		 order by gs.song_count desc, gs.genre collate nocase, gs.genre`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HomeGenreStat, 0)
	for rows.Next() {
		var g HomeGenreStat
		if err := rows.Scan(&g.Name, &g.SongCount, &g.AlbumCount, &g.CoverArtID); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

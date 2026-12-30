package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

func (s *Store) Artists(ctx context.Context) ([]Artist, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, name, sort_name, cover_art_id, created_at from artist
		 where exists (select 1 from track t where t.missing = 0
		   and (t.artist_id = artist.id or exists (select 1 from track_artist ta where ta.track_id = t.id and ta.artist_id = artist.id)))
		 order by sort_name`)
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

func (s *Store) Artist(ctx context.Context, id string) (*Artist, error) {
	var a Artist
	err := s.db.QueryRowContext(ctx,
		`select id, name, sort_name, cover_art_id, created_at from artist where id = ?`, id).
		Scan(&a.ID, &a.Name, &a.SortName, &a.CoverArtID, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) AlbumsByArtist(ctx context.Context, artistID string) ([]Album, error) {
	rows, err := s.db.QueryContext(ctx, `select `+albumColumns+albumJoins+
		` where `+albumByArtist+` and al.song_count > 0 order by al.year, al.name`, artistID, artistID, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlbums(rows)
}

const albumColumns = `al.id, al.name, al.artist_id, coalesce(ar.name, ''), al.cover_art_id,
	al.year, al.song_count, al.duration, al.created_at,
	exists (select 1 from track tp where tp.album_id = al.id and tp.missing = 0 and tp.locked = 0)`

const albumJoins = ` from album al left join artist ar on ar.id = al.artist_id`

// Albums returns every album that has visible tracks, grouped by artist.
func (s *Store) Albums(ctx context.Context) ([]Album, error) {
	rows, err := s.db.QueryContext(ctx,
		`select `+albumColumns+albumJoins+
			` where al.song_count > 0 order by ar.sort_name collate nocase, al.year, al.name collate nocase`)
	if err != nil {
		return nil, err
	}
	return scanAlbums(rows)
}

func scanAlbums(rows *sql.Rows) ([]Album, error) {
	defer rows.Close()
	var out []Album
	for rows.Next() {
		var a Album
		if err := rows.Scan(&a.ID, &a.Name, &a.ArtistID, &a.ArtistName, &a.CoverArtID,
			&a.Year, &a.SongCount, &a.Duration, &a.CreatedAt, &a.Pending); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) Album(ctx context.Context, id string) (*Album, error) {
	row := s.db.QueryRowContext(ctx, `select `+albumColumns+albumJoins+` where al.id = ?`, id)
	var a Album
	err := row.Scan(&a.ID, &a.Name, &a.ArtistID, &a.ArtistName, &a.CoverArtID,
		&a.Year, &a.SongCount, &a.Duration, &a.CreatedAt, &a.Pending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// AlbumList implements the getAlbumList2 types we support. recent, frequent and
// starred are per-user: they come from the annotation table, not from when the
// album first entered the library.
func (s *Store) AlbumList(ctx context.Context, userID, typ string, size, offset, fromYear, toYear int, genre string) ([]Album, error) {
	order := "al.created_at desc"
	where := "al.song_count > 0"
	joins := ""
	args := []any{}

	switch typ {
	case "newest":
		order = "al.created_at desc"
	case "random":
		order = "random()"
	case "alphabeticalByName":
		order = "al.name collate nocase"
	case "alphabeticalByArtist":
		order = "ar.sort_name collate nocase, al.year desc"
	case "recent", "frequent":
		// Only albums this user actually played, most recent (or most played)
		// first. An album that was never played does not belong in either list.
		joins = ` join (select t.album_id as album_id,
		                     max(an.last_played_at) as last_played,
		                     sum(an.play_count) as plays
		               from annotation an
		               join track t on t.id = an.item_id
		              where an.user_id = ? and an.item_type = 'track' and t.missing = 0
		              group by t.album_id) p on p.album_id = al.id`
		args = append(args, userID)
		if typ == "recent" {
			order = "p.last_played desc"
		} else {
			order = "p.plays desc, p.last_played desc"
		}
	case "starred":
		joins = ` join annotation sa on sa.item_type = 'album' and sa.item_id = al.id
		           and sa.user_id = ? and sa.starred_at <> ''`
		args = append(args, userID)
		order = "sa.starred_at desc"
	case "byYear":
		where += " and al.year between ? and ?"
		args = append(args, fromYear, toYear)
		order = "al.year desc"
	case "byGenre":
		where += " and exists (select 1 from track t where t.album_id = al.id and t.genre = ? and t.missing = 0)"
		args = append(args, genre)
		order = "al.name collate nocase"
	default:
		return nil, fmt.Errorf("unsupported album list type %q", typ)
	}

	if size <= 0 {
		size = 20
	}
	args = append(args, size, offset)
	rows, err := s.db.QueryContext(ctx,
		`select `+albumColumns+albumJoins+joins+` where `+where+` order by `+order+` limit ? offset ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanAlbums(rows)
}

func (s *Store) RandomTracks(ctx context.Context, n int) ([]Track, error) {
	if n <= 0 {
		n = 20
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+
		` where t.missing = 0 order by random() limit ?`, n)
}

func (s *Store) TracksByGenre(ctx context.Context, genre string, n int) ([]Track, error) {
	if n <= 0 {
		n = 20
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+
		` where t.missing = 0 and t.genre = ? order by t.sort_title limit ?`, genre, n)
}

type GenreCount struct {
	Name  string
	Songs int
}

func (s *Store) Genres(ctx context.Context) ([]GenreCount, error) {
	rows, err := s.db.QueryContext(ctx,
		`select genre, count(*) from track
		  where missing = 0 and genre <> '' group by genre order by genre collate nocase`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GenreCount
	for rows.Next() {
		var g GenreCount
		if err := rows.Scan(&g.Name, &g.Songs); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

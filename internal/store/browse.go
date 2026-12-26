package store

import (
	"context"
	"strings"
)

// ArtistStat is one artist plus the aggregates the browse page renders.
type ArtistStat struct {
	Bio     string
	Aliases string
	Artist
	AlbumCount int
	SongCount  int
}

const artistStatsSQL = `select a.id, a.name, a.sort_name, a.created_at,
  coalesce(nullif(a.cover_art_id,''),(select al.cover_art_id from album al
    where al.artist_id = a.id and al.song_count > 0 and al.cover_art_id <> ''
    order by al.year, al.name collate nocase limit 1), ''),
  (select count(*) from album al where al.artist_id = a.id and al.song_count > 0),
  (select count(*) from track t where t.artist_id = a.id and t.missing = 0),
  coalesce(ap.bio,''),coalesce(ap.aliases,'')
 from artist a left join artist_profile ap on ap.artist_id=a.id where `

func (s *Store) ArtistStats(ctx context.Context, id string) (ArtistStat, error) {
	var a ArtistStat
	err := s.db.QueryRowContext(ctx, artistStatsSQL+`a.id = ?`, id).Scan(&a.ID, &a.Name, &a.SortName, &a.CreatedAt, &a.CoverArtID, &a.AlbumCount, &a.SongCount, &a.Bio, &a.Aliases)
	return a, err
}

// ArtistPage returns a page of artists that have visible tracks, optionally
// filtered by a case-insensitive substring of the name.
func (s *Store) ArtistPage(ctx context.Context, query, sortBy string, limit, offset int) ([]ArtistStat, int, error) {
	where := `exists (select 1 from track t where t.artist_id = a.id and t.missing = 0)`
	args := []any{}
	if query != "" {
		where += ` and (instr(lower(a.name), ?) > 0 or instr(lower(a.alias), ?) > 0 or exists(select 1 from artist_profile p where p.artist_id=a.id and instr(lower(p.aliases),?)>0))`
		q := strings.ToLower(query)
		args = append(args, q, q, q)
	}

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from artist a where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx,
		artistStatsSQL+where+`
		 order by `+artistOrder(sortBy)+`
		 limit ? offset ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]ArtistStat, 0)
	for rows.Next() {
		var a ArtistStat
		if err := rows.Scan(&a.ID, &a.Name, &a.SortName, &a.CreatedAt,
			&a.CoverArtID, &a.AlbumCount, &a.SongCount, &a.Bio, &a.Aliases); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// artistOrder sorts artists by name, or by the newest track they were added
// with when the admin asks for "recently added".
func artistOrder(sortBy string) string {
	if sortBy == "added" {
		return `(select max(t.created_at) from track t where t.artist_id = a.id and t.missing = 0) desc,
			a.name collate nocase`
	}
	return `a.sort_name collate nocase, a.name collate nocase`
}

// AlbumPage returns a page of albums with visible tracks.
func (s *Store) AlbumPage(ctx context.Context, query, artistID, sortBy string, limit, offset int) ([]Album, int, error) {
	where := `al.song_count > 0`
	args := []any{}
	if artistID != "" {
		where += ` and al.artist_id = ?`
		args = append(args, artistID)
	}
	if query != "" {
		where += ` and (instr(lower(al.name), ?) > 0 or instr(lower(al.alias), ?) > 0)`
		q := strings.ToLower(query)
		args = append(args, q, q)
	}

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from album al left join artist ar on ar.id = al.artist_id where `+where,
		args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	order := `al.name collate nocase, al.id`
	if sortBy == "release" {
		order = `al.year desc,al.name collate nocase,al.id`
	}
	if sortBy == "added" {
		order = `(select max(t.created_at) from track t where t.album_id = al.id and t.missing = 0) desc,
			al.name collate nocase`
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+albumColumns+albumJoins+` where `+where+`
		 order by `+order+`
		 limit ? offset ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := scanAlbums(rows)
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// SongPage returns a page of visible tracks for the library table. sortBy is
// one of the sortable columns ("title", "artist", "album", "year", "duration",
// "format") or "added"; sortOrder is "asc" or "desc".
type SongFilter struct{ Source, Format, Quality, UserID string }

func (s *Store) SongPage(ctx context.Context, query, artistID, albumID, sortBy, sortOrder string, limit, offset int, filters ...SongFilter) ([]Track, int, error) {
	where := `t.missing = 0`
	args := []any{}
	var f SongFilter
	if len(filters) > 0 {
		f = filters[0]
	}
	if f.Source != "" {
		where += ` and coalesce(nullif(t.origin_type,''),'local')=?`
		args = append(args, f.Source)
	}
	if f.Format != "" {
		where += ` and lower(t.suffix)=?`
		args = append(args, f.Format)
	}
	switch f.Quality {
	case "lossless":
		where += ` and (lower(t.codec) in ('flac','alac','ape','wavpack') or lower(t.codec) like 'pcm_%' or lower(t.suffix) in ('flac','ape'))`
	case "high":
		where += ` and t.bit_rate>=320`
	case "hires":
		where += ` and t.bit_depth>=24 and t.sample_rate>=48000`
	}
	if f.Quality == "duplicates" {
		where += ` and exists(select 1 from track d where d.artist_id=t.artist_id and d.missing=0 and d.id<>t.id and lower(d.sort_title)=lower(t.sort_title) and abs(d.duration-t.duration)<=3)`
	}
	if artistID != "" {
		where += ` and t.artist_id = ?`
		args = append(args, artistID)
	}
	if albumID != "" {
		where += ` and t.album_id = ?`
		args = append(args, albumID)
	}
	if query != "" {
		where += ` and (instr(lower(t.title), ?) > 0 or instr(lower(t.alias), ?) > 0 or t.id = ?)`
		q := strings.ToLower(query)
		args = append(args, q, q, query)
	}

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*)`+trackJoins+` where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	order := `ar.sort_name collate nocase, al.name collate nocase,
		t.disc_no, t.track_no, t.sort_title`
	if albumID != "" {
		order = `t.disc_no, t.track_no, t.sort_title, t.id`
	}
	direction := " asc"
	if sortOrder == "desc" {
		direction = " desc"
	}
	switch sortBy {
	case "popular", "recent":
		field := "play_count"
		if sortBy == "recent" {
			field = "last_played_at"
		}
		order = `(select ` + field + ` from annotation where user_id=? and item_type='track' and item_id=t.id) desc nulls last,t.title,t.id`
		args = append(args, f.UserID)
	case "added":
		order = `t.created_at` + direction + `, t.id` + direction
	case "title":
		order = `t.sort_title collate nocase` + direction + `, t.id`
	case "artist":
		order = `ar.sort_name collate nocase` + direction + `, al.name collate nocase, t.disc_no, t.track_no`
	case "album":
		order = `al.name collate nocase` + direction + `, t.disc_no, t.track_no, t.id`
	case "year":
		order = `t.year` + direction + `, ar.sort_name collate nocase, t.id`
	case "duration":
		order = `t.duration` + direction + `, t.id`
	case "format":
		order = `t.suffix collate nocase` + direction + `, t.id`
	}
	if f.Quality == "duplicates" {
		order = `t.artist_id,lower(t.sort_title),t.duration,t.bit_rate desc,t.id`
	}
	list, err := s.tracks(ctx,
		`select `+trackColumns+trackJoins+` where `+where+`
		 order by `+order+`
		 limit ? offset ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

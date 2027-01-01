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

const artistStatsSelect = `select a.id, a.name, a.sort_name, a.created_at,
  a.cover_art_id,
  (select count(*) from (
     select al.id from album al where al.artist_id = a.id and al.song_count > 0
     union
     select t.album_id from track_artist ta join track t on t.id = ta.track_id
       join album al on al.id = t.album_id and al.song_count > 0
      where ta.artist_id = a.id and t.missing = 0 and t.locked = 1
  )) as album_count,
  (select count(*) from (
     select t.id from track_artist ta join track t on t.id = ta.track_id
      where ta.artist_id = a.id and t.missing = 0 and t.locked = 1
     union
     select t.id from track t where t.artist_id = a.id and t.missing = 0 and t.locked = 1
       and not exists (select 1 from track_artist ta2 where ta2.track_id = t.id)
  )) as song_count,
  coalesce(ap.bio,''),coalesce(ap.aliases,'')`

const artistStatsFrom = ` from artist a left join artist_profile ap on ap.artist_id=a.id`

const artistStatsSQL = artistStatsSelect + artistStatsFrom + ` where `

func (s *Store) ArtistStats(ctx context.Context, id string) (ArtistStat, error) {
	var a ArtistStat
	err := s.db.QueryRowContext(ctx, artistStatsSQL+`a.id = ?`, id).Scan(&a.ID, &a.Name, &a.SortName, &a.CreatedAt, &a.CoverArtID, &a.AlbumCount, &a.SongCount, &a.Bio, &a.Aliases)
	return a, err
}

// ArtistPage returns a page of artists that have visible tracks, optionally
// filtered by a case-insensitive substring of the name.
func (s *Store) ArtistPage(ctx context.Context, query, sortBy string, limit, offset int) ([]ArtistStat, int, error) {
	return s.ArtistPageOrdered(ctx, query, sortBy, "", limit, offset)
}

func browseDirection(order string) string {
	if order == "desc" {
		return " desc"
	}
	return " asc"
}

func (s *Store) ArtistPageOrdered(ctx context.Context, query, sortBy, order string, limit, offset int) ([]ArtistStat, int, error) {
	where := artistVisibleWhere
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

	// Select the page ids first, then compute the correlated stats only for
	// those rows. A plain OFFSET over artistStatsSQL evaluated every per-artist
	// subquery for all skipped rows, making later pages progressively slower.
	dir := browseDirection(order)
	pageSelect := `select a.id, a.name`
	switch sortBy {
	case "created":
		pageSelect += `, a.created_at as sort_key`
	case "added":
		dir = " desc"
		pageSelect += `, coalesce(
		  (select max(t.created_at) from track_artist ta join track t on t.id = ta.track_id where ta.artist_id = a.id and t.missing = 0 and t.locked = 1),
		  (select max(t.created_at) from track t where t.artist_id = a.id and t.missing = 0 and t.locked = 1 and not exists (select 1 from track_artist ta2 where ta2.track_id = t.id))
        ) as sort_key`
	default:
		pageSelect += `, a.sort_name collate nocase as sort_key`
	}
	pageOrder := `sort_key` + dir + `, a.name collate nocase, a.id`
	stmt := `with page as (` + pageSelect + ` from artist a where ` + where + `
   order by ` + pageOrder + ` limit ? offset ?)
   ` + artistStatsSelect + artistStatsFrom + ` join page p on p.id = a.id
   order by p.` + pageOrder
	if sortBy == "albumCount" || sortBy == "songCount" {
		field := "album_count"
		if sortBy == "songCount" {
			field = "song_count"
		}
		stmt = artistStatsSQL + where + ` order by ` + field + dir + `, a.name collate nocase, a.id limit ? offset ?`
	}
	rows, err := s.db.QueryContext(ctx, stmt, append(args, limit, offset)...)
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

// AlbumPage returns a page of albums with visible tracks.
func (s *Store) AlbumPage(ctx context.Context, query, artistID, sortBy string, limit, offset int) ([]Album, int, error) {
	return s.AlbumPageOrdered(ctx, query, artistID, sortBy, "", limit, offset)
}

func (s *Store) AlbumPageOrdered(ctx context.Context, query, artistID, sortBy, order string, limit, offset int) ([]Album, int, error) {
	where := `al.song_count > 0`
	args := []any{}
	if artistID != "" {
		where += ` and ` + albumByArtist
		args = append(args, artistID, artistID, artistID)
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

	// Limit the ordered album ids first and join the artist only for the page
	// rows; deep OFFSET then avoids repeating work for every skipped album.
	dir := browseDirection(order)
	field := `al.name collate nocase`
	switch sortBy {
	case "release":
		field, dir = "al.year", " desc"
	case "added":
		field, dir = `(select max(t.created_at) from track t where t.album_id = al.id and t.missing = 0 and t.locked = 1)`, " desc"
	case "created":
		field = "al.created_at"
	case "year":
		field = "al.year"
	case "duration":
		field = "al.duration"
	case "songCount":
		field = "al.song_count"
	case "artist":
		field = `(select ar.name from artist ar where ar.id=al.artist_id) collate nocase`
	}
	pageSelect := `select al.id, ` + field + ` as sort_key`
	pageOrder := `sort_key` + dir + `, al.name collate nocase, al.id`
	rows, err := s.db.QueryContext(ctx,
		`with page as (`+pageSelect+` from album al where `+where+`
		 order by `+pageOrder+` limit ? offset ?)
		 select `+albumColumns+` from page p join album al on al.id = p.id
		 left join artist ar on ar.id = al.artist_id
   order by p.`+pageOrder, append(args, limit, offset)...)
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
type SongFilter struct{ Source, Format, Quality, AudioQuality, UserID string }

func (s *Store) SongPage(ctx context.Context, query, artistID, albumID, sortBy, sortOrder string, limit, offset int, filters ...SongFilter) ([]Track, int, error) {
	where := `t.missing = 0 and t.locked = 1`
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
		where += ` and exists(select 1 from track d where d.missing=0 and d.locked=1 and d.id<>t.id and lower(d.sort_title)=lower(t.sort_title) and abs(d.duration-t.duration)<=3 and (d.artist_id=t.artist_id or exists(select 1 from track_artist ta join track_artist tb on tb.artist_id=ta.artist_id where ta.track_id=t.id and tb.track_id=d.id)))`
	}
	switch strings.TrimSpace(f.AudioQuality) {
	case "":
	case "pending":
		where += ` and exists(select 1 from audio_quality q where q.track_id=t.id and q.status in ('queued','running'))`
	case "failed":
		where += ` and exists(select 1 from audio_quality q where q.track_id=t.id and q.status='failed')`
	default:
		where += ` and exists(select 1 from audio_quality q where q.track_id=t.id and q.status='done' and q.verdict=?)`
		args = append(args, strings.TrimSpace(f.AudioQuality))
	}
	if artistID != "" {
		where += ` and ` + trackByArtist
		args = append(args, artistID, artistID)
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
	direction := browseDirection(sortOrder)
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
		order = `ar.sort_name collate nocase` + direction + `, al.name collate nocase, t.disc_no, t.track_no, t.id`
	case "album":
		order = `al.name collate nocase` + direction + `, t.disc_no, t.track_no, t.id`
	case "year":
		order = `t.year` + direction + `, ar.sort_name collate nocase, t.id`
	case "duration":
		order = `t.duration` + direction + `, t.id`
	case "bitRate":
		order = `t.bit_rate` + direction + `, t.id`
	case "size":
		order = `t.size` + direction + `, t.id`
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

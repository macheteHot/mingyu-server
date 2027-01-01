package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// v1 catalog query helpers (/api/v1 library endpoints)
// ---------------------------------------------------------------------------

// InitialCount is one bucket of the A-Z / # fast-scroll index.
type InitialCount struct {
	Initial string
	Count   int
}

// ArtistInitial returns the grouping key for an artist: the first ASCII letter
// of sortName (falling back to name) uppercased, or "#" for anything else
// (numbers, CJK, empty).
func ArtistInitial(sortName, name string) string {
	s := strings.TrimSpace(sortName)
	if s == "" {
		s = strings.TrimSpace(name)
	}
	if s == "" {
		return "#"
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r >= 'a' && r <= 'z' {
		r -= 'a' - 'A'
	}
	if r >= 'A' && r <= 'Z' {
		return string(r)
	}
	return "#"
}

// v1Page normalizes pagination arguments for /api/v1 lists.
func v1Page(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func v1NonNilTracks(in []Track) []Track {
	if in == nil {
		return []Track{}
	}
	return in
}

func v1NonNilAlbums(in []Album) []Album {
	if in == nil {
		return []Album{}
	}
	return in
}

// artistVisibleWhere is shared with browse/search and includes direct album
// artists so linked album credits never resolve to a 404 artist page.

// ArtistPageV1 returns a page of artists that have visible tracks and the total
// matching count. sortBy is "sortName" (default, empty sort_name falls back to
// name), "name", "recent" (newest visible track created_at) or "frequent" (sum
// of play_count across all users, falling back to sortName for ties/unknown
// values).
func (s *Store) ArtistPageV1(ctx context.Context, sortBy string, limit, offset int) ([]ArtistStat, int, error) {
	limit, offset = v1Page(limit, offset)
	where := artistVisibleWhere

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from artist a where `+where).Scan(&total); err != nil {
		return nil, 0, err
	}

	var order string
	switch sortBy {
	case "name":
		order = `a.name collate nocase, coalesce(nullif(trim(a.sort_name),''), a.name) collate nocase, a.id`
	case "recent":
		order = `coalesce(
		  (select max(t.created_at) from track_artist ta join track t on t.id = ta.track_id where ta.artist_id = a.id and t.missing = 0 and t.locked = 1),
		  (select max(t.created_at) from track t where t.artist_id = a.id and t.missing = 0 and t.locked = 1 and not exists (select 1 from track_artist ta2 where ta2.track_id = t.id))
		) desc,
			coalesce(nullif(trim(a.sort_name),''), a.name) collate nocase, a.name collate nocase, a.id`
	case "frequent":
		order = `coalesce((select sum(an.play_count) from annotation an
			where an.item_type = 'track' and an.item_id in (
			  select ta.track_id from track_artist ta join track t on t.id = ta.track_id where ta.artist_id = a.id and t.missing = 0 and t.locked = 1
			  union
			  select t.id from track t where t.artist_id = a.id and t.missing = 0 and t.locked = 1 and not exists (select 1 from track_artist ta2 where ta2.track_id = t.id)
			)), 0) desc,
			coalesce(nullif(trim(a.sort_name),''), a.name) collate nocase, a.name collate nocase, a.id`
	case "", "sortName":
		order = `coalesce(nullif(trim(a.sort_name),''), a.name) collate nocase, a.name collate nocase, a.id`
	default:
		order = `coalesce(nullif(trim(a.sort_name),''), a.name) collate nocase, a.name collate nocase, a.id`
	}

	rows, err := s.db.QueryContext(ctx, artistStatsSQL+where+`
		 order by `+order+`
		 limit ? offset ?`, limit, offset)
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

// ArtistInitialCounts counts all visible artists by their A-Z/# initial.
// Results are ordered A-Z and then "#"; initials with a zero count are omitted.
func (s *Store) ArtistInitialCounts(ctx context.Context) ([]InitialCount, error) {
	rows, err := s.db.QueryContext(ctx,
		`select a.name, a.sort_name from artist a where `+artistVisibleWhere)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := map[string]int{}
	for rows.Next() {
		var name, sortName string
		if err := rows.Scan(&name, &sortName); err != nil {
			return nil, err
		}
		counts[ArtistInitial(sortName, name)]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]InitialCount, 0, len(counts))
	for ch := byte('A'); ch <= 'Z'; ch++ {
		key := string(ch)
		if n := counts[key]; n > 0 {
			out = append(out, InitialCount{Initial: key, Count: n})
		}
	}
	if n := counts["#"]; n > 0 {
		out = append(out, InitialCount{Initial: "#", Count: n})
	}
	return out, nil
}

// ArtistDetailV1 loads an artist's stats when the artist has at least one
// visible track, returning ErrNotFound otherwise (Artists list visibility).
func (s *Store) ArtistDetailV1(ctx context.Context, id string) (ArtistStat, error) {
	var a ArtistStat
	err := s.db.QueryRowContext(ctx, artistStatsSQL+`a.id = ? and `+artistVisibleWhere, id).
		Scan(&a.ID, &a.Name, &a.SortName, &a.CreatedAt, &a.CoverArtID,
			&a.AlbumCount, &a.SongCount, &a.Bio, &a.Aliases)
	if errors.Is(err, sql.ErrNoRows) {
		return ArtistStat{}, ErrNotFound
	}
	if err != nil {
		return ArtistStat{}, err
	}
	return a, nil
}

// AlbumFilterV1 carries the filters/sort for GET /api/v1/albums.
// Sort is one of "newest" (default, album.created_at desc), "recent" and
// "frequent" (per-UserID plays; when UserID is empty they aggregate all users;
// only albums with a recorded play are listed), "random", "title", "year"
// (year desc) or "artist" (artist sort_name). FromYear/ToYear are inclusive;
// when either bound is set, albums with year 0 (unknown) are excluded.
type AlbumFilterV1 struct {
	FromYear int
	ToYear   int
	Genre    string
	ArtistID string
	Sort     string
	UserID   string
}

// AlbumPageV1 returns a page of visible albums matching f and the total count.
// Albums require song_count > 0 and at least one non-missing track.
func (s *Store) AlbumPageV1(ctx context.Context, f AlbumFilterV1, limit, offset int) ([]Album, int, error) {
	return s.albumPageV1(ctx, f, limit, offset, true)
}

// AlbumsV1 returns up to limit visible albums matching f without computing the
// total count. It is used by aggregate endpoints such as /api/v1/home that do
// not expose pagination totals.
func (s *Store) AlbumsV1(ctx context.Context, f AlbumFilterV1, limit int) ([]Album, error) {
	list, _, err := s.albumPageV1(ctx, f, limit, 0, false)
	return list, err
}

func (s *Store) albumPageV1(ctx context.Context, f AlbumFilterV1, limit, offset int, withTotal bool) ([]Album, int, error) {
	limit, offset = v1Page(limit, offset)
	where := `al.song_count > 0 and exists (select 1 from track tv where tv.album_id = al.id and tv.missing = 0 and tv.locked = 1)`
	whereArgs := []any{}

	if f.ArtistID != "" {
		where += ` and ` + albumByArtist
		whereArgs = append(whereArgs, f.ArtistID, f.ArtistID, f.ArtistID)
	}
	if f.Genre != "" {
		where += ` and exists (select 1 from track g where g.album_id = al.id and g.missing = 0 and g.locked = 1 and g.genre = ?)`
		whereArgs = append(whereArgs, f.Genre)
	}
	if f.FromYear > 0 || f.ToYear > 0 {
		where += ` and al.year > 0`
		if f.FromYear > 0 {
			where += ` and al.year >= ?`
			whereArgs = append(whereArgs, f.FromYear)
		}
		if f.ToYear > 0 {
			where += ` and al.year <= ?`
			whereArgs = append(whereArgs, f.ToYear)
		}
	}

	join := ""
	joinArgs := []any{}
	order := `al.created_at desc, al.name collate nocase, al.id`
	switch f.Sort {
	case "", "newest":
		// order already set
	case "recent", "frequent":
		join = ` join (select t.album_id as album_id,
		                     max(an.last_played_at) as last_played,
		                     sum(an.play_count) as plays
		               from annotation an
		               join track t on t.id = an.item_id
		              where an.item_type = 'track' and t.missing = 0 and t.locked = 1`
		if f.UserID != "" {
			join += ` and an.user_id = ?`
			joinArgs = append(joinArgs, f.UserID)
		}
		join += ` group by t.album_id
		           having sum(an.play_count) > 0 or max(an.last_played_at) <> '') p on p.album_id = al.id`
		if f.Sort == "recent" {
			order = `p.last_played desc, p.plays desc, al.name collate nocase, al.id`
		} else {
			order = `p.plays desc, p.last_played desc, al.name collate nocase, al.id`
		}
	case "random":
		order = `random()`
	case "title":
		order = `al.name collate nocase, al.id`
	case "year":
		order = `al.year desc, al.name collate nocase, al.id`
	case "artist":
		order = `ar.sort_name collate nocase, al.year desc, al.name collate nocase, al.id`
	}

	from := ` from album al left join artist ar on ar.id = al.artist_id` + join
	baseArgs := make([]any, 0, len(joinArgs)+len(whereArgs))
	baseArgs = append(baseArgs, joinArgs...)
	baseArgs = append(baseArgs, whereArgs...)

	var total int
	if withTotal {
		if err := s.db.QueryRowContext(ctx,
			`select count(*)`+from+` where `+where, baseArgs...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}

	pageArgs := make([]any, 0, len(baseArgs)+2)
	pageArgs = append(pageArgs, baseArgs...)
	pageArgs = append(pageArgs, limit, offset)
	rows, err := s.db.QueryContext(ctx,
		`select `+albumColumns+from+` where `+where+` order by `+order+` limit ? offset ?`, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	list, err := scanAlbums(rows)
	if err != nil {
		return nil, 0, err
	}
	return v1NonNilAlbums(list), total, nil
}

// SongFilterV1 carries the filters/sort for GET /api/v1/songs.
// Sort is "title" (default, sort_title asc), "artist" (artist sort_name asc),
// "album" (album name asc), "added" (created_at desc), "year" (year desc) or
// "duration" (duration asc).
type SongFilterV1 struct {
	Genre    string
	ArtistID string
	AlbumID  string
	FromYear int
	ToYear   int
	Sort     string
}

// SongPageV1 returns a page of visible songs matching f and the total count.
func (s *Store) SongPageV1(ctx context.Context, f SongFilterV1, limit, offset int) ([]Track, int, error) {
	limit, offset = v1Page(limit, offset)
	where := `t.missing = 0 and t.locked = 1`
	args := []any{}

	if f.Genre != "" {
		where += ` and t.genre = ?`
		args = append(args, f.Genre)
	}
	if f.ArtistID != "" {
		where += ` and ` + trackByArtist
		args = append(args, f.ArtistID, f.ArtistID)
	}
	if f.AlbumID != "" {
		where += ` and t.album_id = ?`
		args = append(args, f.AlbumID)
	}
	if f.FromYear > 0 || f.ToYear > 0 {
		where += ` and t.year > 0`
		if f.FromYear > 0 {
			where += ` and t.year >= ?`
			args = append(args, f.FromYear)
		}
		if f.ToYear > 0 {
			where += ` and t.year <= ?`
			args = append(args, f.ToYear)
		}
	}

	order := `t.sort_title collate nocase, t.id`
	switch f.Sort {
	case "", "title":
		// order already set
	case "artist":
		order = `ar.sort_name collate nocase, al.name collate nocase, t.disc_no, t.track_no, t.id`
	case "album":
		order = `al.name collate nocase, t.disc_no, t.track_no, t.id`
	case "added":
		order = `t.created_at desc, t.id`
	case "year":
		order = `t.year desc, t.sort_title collate nocase, t.id`
	case "duration":
		order = `t.duration asc, t.sort_title collate nocase, t.id`
	}

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*)`+trackJoins+` where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	pageArgs := make([]any, 0, len(args)+2)
	pageArgs = append(pageArgs, args...)
	pageArgs = append(pageArgs, limit, offset)
	list, err := s.tracks(ctx,
		`select `+trackColumns+trackJoins+` where `+where+` order by `+order+` limit ? offset ?`, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	return v1NonNilTracks(list), total, nil
}

// RandomTracksV1 returns up to size random visible tracks, optionally filtered
// by an exact genre and inclusive year bounds (year 0 excluded if a bound is set).
func (s *Store) RandomTracksV1(ctx context.Context, size int, genre string, fromYear, toYear int) ([]Track, error) {
	if size <= 0 {
		size = 20
	}
	where := `t.missing = 0 and t.locked = 1`
	args := []any{}
	if genre != "" {
		where += ` and t.genre = ?`
		args = append(args, genre)
	}
	if fromYear > 0 || toYear > 0 {
		where += ` and t.year > 0`
		if fromYear > 0 {
			where += ` and t.year >= ?`
			args = append(args, fromYear)
		}
		if toYear > 0 {
			where += ` and t.year <= ?`
			args = append(args, toYear)
		}
	}
	args = append(args, size)
	list, err := s.tracks(ctx,
		`select `+trackColumns+trackJoins+` where `+where+` order by random() limit ?`, args...)
	if err != nil {
		return nil, err
	}
	return v1NonNilTracks(list), nil
}

// AlbumTracksV1 lists a visible album's tracks ordered by disc number, then
// track number, then title (sort title) with an id tiebreak.
func (s *Store) AlbumTracksV1(ctx context.Context, albumID string) ([]Track, error) {
	list, err := s.tracks(ctx, `select `+trackColumns+trackJoins+
		` where t.album_id = ? and t.missing = 0 and t.locked = 1
		  order by t.disc_no, t.track_no, t.sort_title collate nocase, t.id`, albumID)
	if err != nil {
		return nil, err
	}
	return v1NonNilTracks(list), nil
}

// GenreStat is one genre with its visible song and distinct-album counts.
type GenreStat struct {
	Name       string
	SongCount  int
	AlbumCount int
}

// GenresV1 returns genres with visible song and distinct album counts, ordered
// case-insensitively by name.
func (s *Store) GenresV1(ctx context.Context) ([]GenreStat, error) {
	rows, err := s.db.QueryContext(ctx,
		`select genre, count(*), count(distinct case when album_id <> '' then album_id end)
		   from track
		  where missing = 0 and locked = 1 and genre <> ''
		  group by genre order by genre collate nocase`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GenreStat, 0)
	for rows.Next() {
		var g GenreStat
		if err := rows.Scan(&g.Name, &g.SongCount, &g.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RadioTrackIDsV1 returns visible playable track ids optionally filtered by
// exact genre and artist id, ordered by id for deterministic station shuffles.
func (s *Store) RadioTrackIDsV1(ctx context.Context, genre, artistID string) ([]string, error) {
	query := `select t.id from track t where t.missing = 0 and t.locked = 1 and t.file_path <> ''`
	args := make([]any, 0, 2)
	if genre != "" {
		query += ` and t.genre = ?`
		args = append(args, genre)
	}
	if artistID != "" {
		query += ` and ` + trackByArtist
		args = append(args, artistID, artistID)
	}
	query += ` order by t.id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

package store

import (
	"context"
	"strings"
)

// Search matches title, artist and album case-insensitively. Multi-word
// queries are split, but every token must match ("夜曲 周杰伦" still finds a
// track whose title only contains 夜曲 because the artist holds 周杰伦). The
// old OR between tokens made "The Long Run" return every song containing
// "The". Exact and phrase title matches sort first.
func (s *Store) Search(ctx context.Context, q string, artistLimit, albumLimit, songLimit int) ([]Artist, []Album, []Track, error) {
	return s.SearchPage(ctx, q, artistLimit, albumLimit, songLimit, 0)
}

// SearchLiteralPage is SearchPage without syntax shortcuts: a pasted so-… id
// is searched as ordinary text instead of being resolved directly.
func (s *Store) SearchLiteralPage(ctx context.Context, q string, artistLimit, albumLimit, songLimit, songOffset int) ([]Artist, []Album, []Track, error) {
	return s.searchPage(ctx, q, artistLimit, albumLimit, songLimit, songOffset, true)
}

// SearchPage is Search with an offset for songs. An empty query returns no
// artists or albums, but paginates the whole local library ordered by sort
// title and title so clients can build a complete "songs" view.
func (s *Store) SearchPage(ctx context.Context, q string, artistLimit, albumLimit, songLimit, songOffset int) ([]Artist, []Album, []Track, error) {
	return s.searchPage(ctx, q, artistLimit, albumLimit, songLimit, songOffset, false)
}

const searchArtistIDs = `(select id from artist where name like ? or alias like ? union select artist_id from artist_profile where aliases like ?)`
const searchAlbumIDs = `(select id from album where name like ? or alias like ?)`
const likeTokenCondition = `(t.title like ? or t.alias like ?
	or t.artist_id in ` + searchArtistIDs + `
	or exists (select 1 from track_artist ta where ta.track_id = t.id and ta.artist_id in ` + searchArtistIDs + `)
	or t.album_id in ` + searchAlbumIDs + `)`

func (s *Store) searchPage(ctx context.Context, q string, artistLimit, albumLimit, songLimit, songOffset int, literal bool) ([]Artist, []Album, []Track, error) {
	if songOffset < 0 {
		songOffset = 0
	}
	if strings.TrimSpace(q) == "" {
		if songLimit <= 0 {
			return nil, nil, nil, nil
		}
		tracks, err := s.tracks(ctx, `select `+trackColumns+trackJoins+
			` where t.missing = 0 and t.locked = 1
			   order by lower(coalesce(nullif(t.sort_title, ''), t.title)), lower(t.title), t.id
			   limit ? offset ?`, songLimit, songOffset)
		return nil, nil, tracks, err
	}
	// A pasted internal id (the admin pages copy one when a title is clicked)
	// resolves directly, so a client's search box can jump to the song. Plain
	// search clients opt out and search it literally instead.
	if !literal && strings.HasPrefix(q, "so-") {
		if t, err := s.VisibleTrack(ctx, q); err == nil {
			return nil, nil, []Track{*t}, nil
		}
	}
	like := "%" + q + "%"

	artists, err := s.artistsLike(ctx, like, artistLimit)
	if err != nil {
		return nil, nil, nil, err
	}
	albums, err := s.albumsLike(ctx, like, albumLimit)
	if err != nil {
		return nil, nil, nil, err
	}

	tokens := strings.Fields(q)
	if len(tokens) == 0 {
		tokens = []string{q}
	}
	conds := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens)*10+4)
	for _, tok := range tokens {
		tokLike := "%" + tok + "%"
		cond := likeTokenCondition
		if hasTrigram(tok) {
			cond = ftsTokenCondition
		}
		conds = append(conds, cond)
		args = append(args, tokLike, tokLike, tokLike, tokLike, tokLike, tokLike, tokLike, tokLike, tokLike, tokLike)
	}
	args = append(args, q, like, songLimit, songOffset)

	tracks, err := s.tracks(ctx, `select `+trackColumns+trackJoins+
		` where t.missing = 0 and t.locked = 1 and (`+strings.Join(conds, " and ")+`)
		   order by case when lower(t.title) = lower(?) then 0 when t.title like ? then 1 else 2 end,
		            t.sort_title, t.id
		   limit ? offset ?`, args...)
	return artists, albums, tracks, err
}

func (s *Store) artistsLike(ctx context.Context, like string, limit int) ([]Artist, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`select a.id, a.name, a.sort_name, a.cover_art_id, a.created_at from artist a
		  where (a.name like ? or a.alias like ?) and `+artistVisibleWhere+`
		  order by a.sort_name limit ?`, like, like, limit)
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

func (s *Store) albumsLike(ctx context.Context, like string, limit int) ([]Album, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+albumColumns+albumJoins+` where al.song_count > 0
		  and (al.name like ? or al.alias like ?)
		  order by al.name collate nocase limit ?`, like, like, limit)
	if err != nil {
		return nil, err
	}
	return scanAlbums(rows)
}

// ArtistNameLike returns an existing artist with the same name (case-
// insensitive). It reuses case variants without letting a long uploader-style
// name override a clean model result.
func (s *Store) ArtistNameLike(ctx context.Context, candidate string) (string, bool) {
	candidate = strings.TrimSpace(candidate)
	if len([]rune(candidate)) < 2 {
		return "", false
	}
	var name string
	err := s.db.QueryRowContext(ctx,
		`select name from artist where name = ? collate nocase limit 1`,
		candidate).Scan(&name)
	if err != nil || strings.TrimSpace(name) == "" {
		return "", false
	}
	return name, true
}

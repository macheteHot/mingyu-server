package store

import (
	"context"
	"strings"
)

// CleanupFilter narrows the downloaded-track list shown on the manual cleanup
// page. Query is a free-text search across title, ids, source, path, genre and
// artist/album names; the other fields are explicit filters.
type CleanupFilter struct {
	Query       string
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Sources     []string
	Genre       string
	Year        int
	Status      string
}

// CleanupTracks lists downloaded tracks for the manual cleanup page. status is
// one of "", "pending", "cleaned" or "locked"; cachePrefix matches the keys
// written by the cleaner.
func (s *Store) CleanupTracks(ctx context.Context, cachePrefix string, filter CleanupFilter, limit, offset int) ([]Track, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}

	conds := []string{"t.file_path <> ''", "t.missing = 0"}
	args := []any{}
	likeArg := func(v string) string { return "%" + strings.TrimSpace(v) + "%" }
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := likeArg(q)
		conds = append(conds, `(t.title like ? or t.alias like ? or t.id like ?
			or t.origin_type like ? or t.origin_id like ? or t.file_path like ?
			or t.genre like ? or cast(t.year as text) like ?
			or coalesce(ar.name,'') like ? or coalesce(ar.alias,'') like ?
			or exists (select 1 from track_artist ta join artist ca on ca.id=ta.artist_id
			            where ta.track_id=t.id and (coalesce(ca.name,'') like ? or coalesce(ca.alias,'') like ?))
			or coalesce(al.name,'') like ? or coalesce(al.alias,'') like ?
			or coalesce(album_credit.name,'') like ? or coalesce(album_credit.alias,'') like ?)`)
		for i := 0; i < 16; i++ {
			args = append(args, like)
		}
	}
	if v := strings.TrimSpace(filter.Title); v != "" {
		conds = append(conds, "(t.title like ? or t.alias like ?)")
		like := likeArg(v)
		args = append(args, like, like)
	}
	if v := strings.TrimSpace(filter.Artist); v != "" {
		conds = append(conds, `(coalesce(ar.name,'') like ? or coalesce(ar.alias,'') like ?
			or exists (select 1 from track_artist ta join artist ca on ca.id=ta.artist_id
			            where ta.track_id=t.id and (coalesce(ca.name,'') like ? or coalesce(ca.alias,'') like ?)))`)
		like := likeArg(v)
		args = append(args, like, like, like, like)
	}
	if v := strings.TrimSpace(filter.Album); v != "" {
		conds = append(conds, "(coalesce(al.name,'') like ? or coalesce(al.alias,'') like ?)")
		like := likeArg(v)
		args = append(args, like, like)
	}
	if v := strings.TrimSpace(filter.AlbumArtist); v != "" {
		conds = append(conds, "(coalesce(album_credit.name,'') like ? or coalesce(album_credit.alias,'') like ?)")
		like := likeArg(v)
		args = append(args, like, like)
	}
	var sources []string
	for _, src := range filter.Sources {
		if src = strings.TrimSpace(src); src != "" {
			sources = append(sources, src)
		}
	}
	if len(sources) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(sources)), ",")
		conds = append(conds, "t.origin_type in ("+placeholders+")")
		for _, src := range sources {
			args = append(args, src)
		}
	}
	if v := strings.TrimSpace(filter.Genre); v != "" {
		conds = append(conds, "coalesce(t.genre,'') like ?")
		args = append(args, likeArg(v))
	}
	if filter.Year > 0 {
		conds = append(conds, "t.year = ?")
		args = append(args, filter.Year)
	}
	keyExpr := `case when t.origin_type <> '' or t.origin_id <> '' then t.origin_type || ':' || t.origin_id else 'track:' || t.id end`
	switch filter.Status {
	case "pending":
		conds = append(conds,
			"t.locked = 0",
			"not exists (select 1 from ai_cache c where c.video_id = ? || "+keyExpr+")")
		args = append(args, cachePrefix)
	case "cleaned":
		conds = append(conds,
			"exists (select 1 from ai_cache c where c.video_id = ? || "+keyExpr+")")
		args = append(args, cachePrefix)
	case "locked":
		conds = append(conds, "t.locked = 1")
	}
	where := strings.Join(conds, " and ")

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*)`+trackJoins+` where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	tracks, err := s.tracks(ctx, `select `+trackColumns+trackJoins+` where `+where+
		` order by t.updated_at desc, t.id limit ? offset ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	return tracks, total, nil
}

// AICacheKeys reports which of the given cache keys are already stored.
func (s *Store) AICacheKeys(ctx context.Context, keys []string) (map[string]bool, error) {
	out := make(map[string]bool, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	rows, err := s.db.QueryContext(ctx,
		`select video_id from ai_cache where video_id in (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out[key] = true
	}
	return out, rows.Err()
}

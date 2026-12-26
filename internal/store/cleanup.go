package store

import (
	"context"
	"strings"
)

// CleanupTracks lists downloaded tracks for the manual cleanup page. status is
// one of "", "pending", "cleaned" or "locked"; cachePrefix matches the keys
// written by the cleaner.
func (s *Store) CleanupTracks(ctx context.Context, cachePrefix, query, status string, limit, offset int) ([]Track, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}

	conds := []string{"t.origin_type <> ''", "t.file_path <> ''", "t.missing = 0"}
	args := []any{}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, `(t.title like ? or t.alias like ?
			or ar.name like ? or ar.alias like ?
			or al.name like ? or al.alias like ?)`)
		args = append(args, like, like, like, like, like, like)
	}
	switch status {
	case "pending":
		conds = append(conds,
			"t.locked = 0",
			"not exists (select 1 from ai_cache c where c.video_id = ? || t.origin_type || ':' || t.origin_id)")
		args = append(args, cachePrefix)
	case "cleaned":
		conds = append(conds,
			"exists (select 1 from ai_cache c where c.video_id = ? || t.origin_type || ':' || t.origin_id)")
		args = append(args, cachePrefix)
	case "locked":
		conds = append(conds, "t.locked = 1")
	}
	where := strings.Join(conds, " and ")

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from track t
		 left join artist ar on ar.id = t.artist_id
		 left join album al on al.id = t.album_id
		 where `+where, args...).Scan(&total); err != nil {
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

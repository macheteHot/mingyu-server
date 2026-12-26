package store

import (
	"context"
	"strings"
	"time"
)

type Annotation struct {
	ItemType     string
	ItemID       string
	StarredAt    string
	Rating       int
	PlayCount    int
	LastPlayedAt string
}

func (a Annotation) Starred() bool { return a.StarredAt != "" }

func (s *Store) Annotations(ctx context.Context, userID, itemType string, ids []string) (map[string]Annotation, error) {
	out := map[string]Annotation{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{userID, itemType}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx,
		`select item_id, starred_at, rating, play_count, last_played_at from annotation
		  where user_id = ? and item_type = ? and item_id in (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Annotation
		a.ItemType = itemType
		if err := rows.Scan(&a.ItemID, &a.StarredAt, &a.Rating, &a.PlayCount, &a.LastPlayedAt); err != nil {
			return nil, err
		}
		out[a.ItemID] = a
	}
	return out, rows.Err()
}

func (s *Store) SetStar(ctx context.Context, userID, itemType, itemID string, starred bool) error {
	// A client may have liked the virtual ID before the download finished.
	// Clear both names without touching play counts or ratings.
	if !starred && itemType == "track" {
		_, err := s.db.ExecContext(ctx, `update annotation set starred_at='' where user_id=? and item_type='track'
		 and (item_id=? or item_id in (
		 select sp.prefix || ':' || t.origin_id from track t join source_prefix sp on sp.origin_type=t.origin_type and sp.is_primary=1 where t.id=?))`, userID, itemID, itemID)
		return err
	}
	at := ""
	if starred {
		at = Now()
	}
	_, err := s.db.ExecContext(ctx,
		`insert into annotation (user_id, item_type, item_id, starred_at)
		 values (?, ?, ?, ?)
		 on conflict(user_id, item_type, item_id) do update set starred_at = excluded.starred_at`,
		userID, itemType, itemID, at)
	return err
}

func (s *Store) SetRating(ctx context.Context, userID, itemID string, rating int) error {
	_, err := s.db.ExecContext(ctx,
		`insert into annotation (user_id, item_type, item_id, rating)
		 values (?, 'track', ?, ?)
		 on conflict(user_id, item_type, item_id) do update set rating = excluded.rating`,
		userID, itemID, rating)
	return err
}

// RecordPlay increments the play count for a submitted scrobble.
func (s *Store) RecordPlay(ctx context.Context, userID, itemID string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`insert into annotation (user_id, item_type, item_id, play_count, last_played_at)
		 values (?, 'track', ?, 1, ?)
		 on conflict(user_id, item_type, item_id) do update set
		   play_count = play_count + 1, last_played_at = max(last_played_at, excluded.last_played_at)`,
		userID, itemID, at.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 && !strings.HasPrefix(itemID, "hint:") && !at.After(time.Now().Add(time.Minute)) {
		_, err = tx.ExecContext(ctx, `insert into dashboard_plays(day,plays) values(?,1) on conflict(day) do update set plays=plays+1 where plays>=0`, BeijingDay(at))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StarredIDs lists starred item ids, most recently starred first.
func (s *Store) StarredIDs(ctx context.Context, userID, itemType string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`select item_id from annotation
		  where user_id = ? and item_type = ? and starred_at <> ''
		  order by starred_at desc`, userID, itemType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

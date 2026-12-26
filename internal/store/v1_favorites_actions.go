package store

import "context"

// SetStarV1 sets or clears a user's starred state for an item with the same
// annotation semantics as SetStar.
func (s *Store) SetStarV1(ctx context.Context, userID, itemType, itemID string, starred bool) error {
	// A client may have liked a virtual online id before the download finished.
	// Clear both the canonical id and the virtual-origin annotation names
	// without touching play counts or ratings.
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

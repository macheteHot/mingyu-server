package store

import "context"

// SourcePrefix maps a virtual reference prefix to the track origin_type used
// in the library. Primary marks the canonical prefix shown to clients.
type SourcePrefix struct {
	Prefix     string
	OriginType string
	Primary    bool
}

// SyncSourcePrefixes replaces the prefix mapping used to resolve virtual
// online references (favorites, playlists, listening history, now-playing).
func (s *Store) SyncSourcePrefixes(ctx context.Context, entries []SourcePrefix) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `delete from source_prefix`); err != nil {
		return err
	}
	for _, e := range entries {
		if e.Prefix == "" || e.OriginType == "" {
			continue
		}
		primary := 0
		if e.Primary {
			primary = 1
		}
		if _, err := tx.ExecContext(ctx,
			`insert into source_prefix (prefix, origin_type, is_primary) values (?, ?, ?)
			 on conflict(prefix) do update set origin_type=excluded.origin_type, is_primary=excluded.is_primary`,
			e.Prefix, e.OriginType, primary); err != nil {
			return err
		}
	}
	return tx.Commit()
}

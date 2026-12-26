package store

import (
	"context"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// BackfillAliases fills the alias column for rows created before aliases were
// added to the schema. New rows get their alias in the upsert methods.
func (s *Store) BackfillAliases(ctx context.Context) error {
	if err := s.backfillAlias(ctx, "artist", "name"); err != nil {
		return err
	}
	if err := s.backfillAlias(ctx, "album", "name"); err != nil {
		return err
	}
	return s.backfillAlias(ctx, "track", "title")
}

func (s *Store) backfillAlias(ctx context.Context, table, nameColumn string) error {
	rows, err := s.db.QueryContext(ctx,
		`select id, `+nameColumn+` from `+table+` where alias = ''`)
	if err != nil {
		return err
	}
	type row struct {
		id, name string
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.name); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(pending) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range pending {
		alias := textutil.Simplify(r.name)
		if alias == "" {
			alias = r.name
		}
		if _, err := tx.ExecContext(ctx,
			`update `+table+` set alias = ? where id = ?`, alias, r.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

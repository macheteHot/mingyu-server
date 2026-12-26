package store

import (
	"context"
	"database/sql"
	"errors"
)

type Library struct {
	ID        int
	Name      string
	RootPath  string
	CreatedAt string
}

// LibrarySpec is the configured form of a library, before it has an id.
type LibrarySpec struct {
	Name string
	Path string
}

// SyncLibraries inserts any configured library that is not in the database yet
// and removes ones that are no longer configured.
func (s *Store) SyncLibraries(ctx context.Context, libs []LibrarySpec) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	keep := map[int]bool{}
	for _, lib := range libs {
		var id int
		err := tx.QueryRowContext(ctx, `select id from library where root_path = ?`, lib.Path).Scan(&id)
		switch {
		case err == nil:
			if _, err := tx.ExecContext(ctx, `update library set name = ? where id = ?`, lib.Name, id); err != nil {
				return err
			}
			keep[id] = true
		case errors.Is(err, sql.ErrNoRows):
			var newID int
			if err := tx.QueryRowContext(ctx,
				`insert into library (name, root_path, created_at) values (?, ?, ?) returning id`,
				lib.Name, lib.Path, Now()).Scan(&newID); err != nil {
				return err
			}
			keep[newID] = true
		default:
			return err
		}
	}

	rows, err := tx.QueryContext(ctx, `select id from library`)
	if err != nil {
		return err
	}
	var stale []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !keep[id] {
			stale = append(stale, id)
		}
	}
	rows.Close()
	for _, id := range stale {
		if _, err := tx.ExecContext(ctx, `delete from library where id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Libraries(ctx context.Context) ([]Library, error) {
	rows, err := s.db.QueryContext(ctx, `select id, name, root_path, created_at from library order by id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Library
	for rows.Next() {
		var l Library
		if err := rows.Scan(&l.ID, &l.Name, &l.RootPath, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

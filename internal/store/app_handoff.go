package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AppHandoffCode is a one-time Web-to-App login handoff record. Only the
// SHA-256 hash of the high-entropy code is stored.
type AppHandoffCode struct {
	UserID    string
	Name      string
	ExpiresAt int64
}

// CreateAppHandoffCode stores a new handoff code and prunes used or expired
// rows so the table stays small.
func (s *Store) CreateAppHandoffCode(ctx context.Context, codeHash, userID, name string, expiresAt int64) error {
	now := time.Now().UnixMilli()
	if _, err := s.db.ExecContext(ctx,
		`delete from app_handoff_code where expires_at <= ? or used_at <> ''`, now); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`insert into app_handoff_code(code_hash, user_id, name, created_at, expires_at, used_at)
		 values (?, ?, ?, ?, ?, '')`,
		codeHash, userID, name, Now(), expiresAt)
	return err
}

// ConsumeAppHandoffCode atomically marks a matching unused, unexpired code as
// used and returns its binding. Missing, expired, already-used and mismatched
// codes all return ErrNotFound so callers cannot distinguish them.
func (s *Store) ConsumeAppHandoffCode(ctx context.Context, codeHash string, now int64) (*AppHandoffCode, error) {
	var c AppHandoffCode
	err := s.db.QueryRowContext(ctx,
		`update app_handoff_code
		    set used_at = ?
		  where code_hash = ? and used_at = '' and expires_at > ?
		 returning user_id, name, expires_at`,
		Now(), codeHash, now).Scan(&c.UserID, &c.Name, &c.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

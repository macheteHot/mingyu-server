package store

import (
	"context"
	"database/sql"
	"errors"
)

const (
	TokenSourceManual     = "manual"
	TokenSourceAppHandoff = "app_handoff"
)

type Token struct {
	ID         string
	UserID     string
	Name       string
	Prefix     string
	Enc        []byte
	Hash       string
	Source     string
	CreatedAt  string
	LastUsedAt string
	LastUsedIP string
}

func (s *Store) CreateToken(ctx context.Context, userID, name, prefix string, enc []byte, hash string) (string, error) {
	return s.CreateTokenWithSource(ctx, userID, name, prefix, enc, hash, TokenSourceManual)
}

func (s *Store) CreateTokenWithSource(ctx context.Context, userID, name, prefix string, enc []byte, hash, source string) (string, error) {
	if source == "" {
		source = TokenSourceManual
	}
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`insert into user_token (id, user_id, name, prefix, token_enc, token_hash, source, created_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, name, prefix, enc, hash, source, Now())
	return id, err
}

func (s *Store) TokensByUser(ctx context.Context, userID string) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, user_id, name, prefix, token_enc, token_hash, source, created_at, last_used_at, last_used_ip
		   from user_token where user_id = ? order by created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Enc, &t.Hash, &t.Source, &t.CreatedAt, &t.LastUsedAt, &t.LastUsedIP); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TokenByHash finds a token by its sha256, which is how apiKey auth avoids
// decrypting every token of every user.
func (s *Store) TokenByHash(ctx context.Context, hash string) (*Token, error) {
	var t Token
	err := s.db.QueryRowContext(ctx,
		`select id, user_id, name, prefix, token_enc, token_hash, source, created_at, last_used_at, last_used_ip
		   from user_token where token_hash = ?`, hash).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Enc, &t.Hash, &t.Source, &t.CreatedAt, &t.LastUsedAt, &t.LastUsedIP)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) Token(ctx context.Context, id string) (*Token, error) {
	var t Token
	err := s.db.QueryRowContext(ctx,
		`select id, user_id, name, prefix, token_enc, token_hash, source, created_at, last_used_at, last_used_ip
		   from user_token where id = ?`, id).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Enc, &t.Hash, &t.Source, &t.CreatedAt, &t.LastUsedAt, &t.LastUsedIP)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// RenameToken only renames a token that belongs to userID.
func (s *Store) RenameToken(ctx context.Context, userID, tokenID, name string) error {
	res, err := s.db.ExecContext(ctx, `update user_token set name = ? where id = ? and user_id = ?`, name, tokenID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteToken only deletes a token that belongs to userID.
func (s *Store) DeleteToken(ctx context.Context, userID, tokenID string) error {
	res, err := s.db.ExecContext(ctx, `delete from user_token where id = ? and user_id = ?`, tokenID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchToken(ctx context.Context, tokenID, ip string) {
	_, _ = s.db.ExecContext(ctx,
		`update user_token set last_used_at = ?, last_used_ip = ? where id = ?`, Now(), ip, tokenID)
}

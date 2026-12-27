package store

import (
	"context"
	"database/sql"
	"errors"
)

// Setting reads one key from the settings table. Missing keys return ("", false, nil).
func (s *Store) Setting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `select value from setting where key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

const setSettingSQL = `insert into setting (key, value) values (?, ?)
		 on conflict(key) do update set value = excluded.value`

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, setSettingSQL, key, value)
	return err
}

// DeleteSetting removes one settings key. Missing keys are ignored.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `delete from setting where key = ?`, key)
	return err
}

func (s *Store) SetSettings(ctx context.Context, values map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range values {
		if _, err := tx.ExecContext(ctx, setSettingSQL, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) AICache(ctx context.Context, videoID string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `select result from ai_cache where video_id = ?`, videoID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (s *Store) SetAICache(ctx context.Context, videoID, result string) error {
	_, err := s.db.ExecContext(ctx,
		`insert into ai_cache (video_id, result, created_at) values (?, ?, ?)
		 on conflict(video_id) do update set result = excluded.result, created_at = excluded.created_at`,
		videoID, result, Now())
	return err
}

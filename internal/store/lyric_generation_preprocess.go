package store

import (
	"context"
	"strings"
	"unicode/utf8"
)

const maxLyricFallbackReasonRunes = 512

func sanitizeFallbackReason(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > maxLyricFallbackReasonRunes {
		runes := []rune(s)
		s = string(runes[:maxLyricFallbackReasonRunes])
	}
	return s
}

// UpdateLyricTaskPreprocess records the audio preprocessing outcome reported by
// the generator for a task that is still processing. Tasks in any other state
// (queued, completed, superseded, ...) are left untouched and yield ErrNotFound.
func (s *Store) UpdateLyricTaskPreprocess(ctx context.Context, taskID, preprocess, fallbackReason string) error {
	preprocess = strings.TrimSpace(preprocess)
	fallbackReason = sanitizeFallbackReason(fallbackReason)
	res, err := s.db.ExecContext(ctx,
		`update lyric_generation_task set preprocess = ?, fallback_reason = ?, updated_at = ?
		 where id = ? and status = ?`,
		preprocess, fallbackReason, Now(), taskID, LyricTaskProcessing)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

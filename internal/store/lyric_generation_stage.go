package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// LyricGenerationMetrics records per-task stage timings and model token usage.
type LyricGenerationMetrics struct {
	StageDurationsMs map[string]int64 `json:"stageDurationsMs,omitempty"`
	PromptTokens     int64            `json:"promptTokens"`
	CompletionTokens int64            `json:"completionTokens"`
	TotalTokens      int64            `json:"totalTokens"`
}

// UpdateLyricTaskStage records the current processing stage for a task that is
// still being processed. Queued/completed tasks are left untouched.
func (s *Store) UpdateLyricTaskStage(ctx context.Context, taskID, stage, detail string) error {
	stage = strings.TrimSpace(stage)
	detail = sanitizeFallbackReason(detail)
	now := Now()
	res, err := s.db.ExecContext(ctx,
		`update lyric_generation_task set stage = ?, stage_detail = ?, stage_updated_at = ?, updated_at = ?
		 where id = ? and status = ?`,
		stage, detail, now, now, taskID, LyricTaskProcessing)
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

// UpdateLyricTaskMetrics stores stage timings and model token usage for a task
// that is still being processed.
func (s *Store) UpdateLyricTaskMetrics(ctx context.Context, taskID string, metrics LyricGenerationMetrics) error {
	raw := ""
	if len(metrics.StageDurationsMs) > 0 {
		data, err := json.Marshal(metrics.StageDurationsMs)
		if err != nil {
			return err
		}
		raw = string(data)
	}
	res, err := s.db.ExecContext(ctx,
		`update lyric_generation_task set stage_durations = ?, prompt_tokens = ?,
		   completion_tokens = ?, total_tokens = ?, updated_at = ?
		 where id = ? and status = ?`,
		raw, metrics.PromptTokens, metrics.CompletionTokens, metrics.TotalTokens, Now(), taskID, LyricTaskProcessing)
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

// AddLyricTaskStageDuration adds a duration to one stage bucket in the task's
// stage_durations JSON. It is used for post-generation stages (merging,
// translation) and is safe for both processing and completed tasks.
func (s *Store) AddLyricTaskStageDuration(ctx context.Context, taskID, stage string, durationMs int64) error {
	stage = strings.TrimSpace(stage)
	if stage == "" {
		return nil
	}
	if durationMs < 0 {
		durationMs = 0
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var raw string
	err = tx.QueryRowContext(ctx, `select stage_durations from lyric_generation_task where id = ?`, taskID).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		return err
	}
	durations := map[string]int64{}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &durations)
	}
	durations[stage] += durationMs
	data, err := json.Marshal(durations)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_generation_task set stage_durations = ?, updated_at = ? where id = ?`,
		string(data), Now(), taskID); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateLyricTaskTranslation records the translation duration after a generated
// lyric has been stored and its task has completed.
func (s *Store) UpdateLyricTaskTranslation(ctx context.Context, taskID string, durationMs int64) error {
	if durationMs < 0 {
		durationMs = 0
	}
	res, err := s.db.ExecContext(ctx,
		`update lyric_generation_task set translation_ms = ?, updated_at = ? where id = ?`,
		durationMs, Now(), taskID)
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

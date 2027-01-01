package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// LyricTranslationTask is one per-language translation request moving through
// waiting_approval -> queued -> processing -> completed/failed/cancelled.
type LyricTranslationTask struct {
	ID             string `json:"id"`
	TrackID        string `json:"trackId"`
	TrackTitle     string `json:"trackTitle"`
	TrackArtist    string `json:"trackArtist"`
	Lang           string `json:"lang"`
	Status         string `json:"status"`
	BaseVersion    string `json:"baseVersion"`
	ResultVersion  string `json:"resultVersion"`
	Model          string `json:"model"`
	ErrorCode      string `json:"errorCode"`
	ErrorDetail    string `json:"errorDetail"`
	Attempts       int    `json:"attempts"`
	NextAttemptAt  string `json:"nextAttemptAt"`
	LeaseUntil     string `json:"leaseUntil"`
	ApprovedBy     string `json:"approvedBy"`
	RejectedBy     string `json:"rejectedBy"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
	StartedAt      string `json:"startedAt"`
	FinishedAt     string `json:"finishedAt"`
	RequesterCount int    `json:"requesterCount"`
	Requesters     string `json:"requesters"`
}

const translationTaskSelect = `select t.id, t.track_id, t.lang, t.status, t.base_version,
	t.result_version, t.model, t.error_code, t.error_detail, t.attempts,
	t.next_attempt_at, t.lease_until, t.approved_by, t.rejected_by,
	t.created_at, t.updated_at, t.started_at, t.finished_at,
	coalesce(tr.title, ''), coalesce(nullif(tr.artist_credit,''), ar.name, '')
	from lyric_translation_task t
	left join track tr on tr.id = t.track_id
	left join artist ar on ar.id = tr.artist_id`

func scanTranslationTask(row interface{ Scan(...any) error }) (LyricTranslationTask, error) {
	var t LyricTranslationTask
	err := row.Scan(&t.ID, &t.TrackID, &t.Lang, &t.Status, &t.BaseVersion,
		&t.ResultVersion, &t.Model, &t.ErrorCode, &t.ErrorDetail, &t.Attempts,
		&t.NextAttemptAt, &t.LeaseUntil, &t.ApprovedBy, &t.RejectedBy,
		&t.CreatedAt, &t.UpdatedAt, &t.StartedAt, &t.FinishedAt,
		&t.TrackTitle, &t.TrackArtist)
	return t, err
}

func fillTranslationRequesters(ctx context.Context, q rowsQuerier, tasks []LyricTranslationTask) error {
	if len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]*LyricTranslationTask, len(tasks))
	args := make([]any, 0, len(tasks))
	placeholders := make([]string, 0, len(tasks))
	for i := range tasks {
		byID[tasks[i].ID] = &tasks[i]
		placeholders = append(placeholders, "?")
		args = append(args, tasks[i].ID)
	}
	rows, err := q.QueryContext(ctx, `select r.task_id, u.username
		from lyric_translation_request r
		left join user u on u.id = r.user_id
		where r.task_id in (`+strings.Join(placeholders, ",")+`)
		group by r.task_id, r.user_id
		order by r.task_id, u.username`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	names := map[string][]string{}
	for rows.Next() {
		var taskID string
		var username sql.NullString
		if err := rows.Scan(&taskID, &username); err != nil {
			return err
		}
		if username.Valid && strings.TrimSpace(username.String) != "" {
			names[taskID] = append(names[taskID], username.String)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, list := range names {
		if t, ok := byID[id]; ok {
			t.Requesters = strings.Join(list, ", ")
			t.RequesterCount = len(list)
		}
	}
	return nil
}

func getTranslationTaskQ(ctx context.Context, q rowQuerier, id string) (*LyricTranslationTask, error) {
	t, err := scanTranslationTask(q.QueryRowContext(ctx, translationTaskSelect+` where t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func activeTranslationTaskQ(ctx context.Context, q rowQuerier, trackID, lang string) (*LyricTranslationTask, error) {
	t, err := scanTranslationTask(q.QueryRowContext(ctx,
		translationTaskSelect+` where t.track_id = ? and t.lang = ? and t.status in (?, ?, ?)
		order by t.created_at desc, t.id desc limit 1`,
		trackID, lang, LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// translationConfiguredQ mirrors ai.Enabled plus the translation switch.
func translationConfiguredQ(ctx context.Context, q rowQuerier) (bool, error) {
	enabled, err := settingValueQ(ctx, q, "ai.enabled")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(enabled) != "1" {
		return false, nil
	}
	baseURL, err := firstSettingQ(ctx, q, "ai.baseurl")
	if err != nil {
		return false, err
	}
	model, err := firstSettingQ(ctx, q, "ai.model")
	if err != nil {
		return false, err
	}
	translateOn, err := settingValueQ(ctx, q, "lyric.translate")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(translateOn) == "0" {
		return false, nil
	}
	return strings.TrimSpace(baseURL) != "" && strings.TrimSpace(model) != "", nil
}

// LyricTranslationConfigured reports whether a translation model is enabled.
func (s *Store) LyricTranslationConfigured(ctx context.Context) bool {
	ok, err := translationConfiguredQ(ctx, s.db)
	return err == nil && ok
}

func translationTaskAPIState(status string, configured bool) string {
	switch status {
	case LyricTaskWaitingApproval:
		return "waiting_approval"
	case LyricTaskQueued:
		if !configured {
			return "waiting_model"
		}
		return "queued"
	case LyricTaskProcessing:
		return "processing"
	case LyricTaskCompleted:
		return "completed"
	case LyricTaskFailed:
		return "failed"
	case LyricTaskCancelled:
		return "rejected"
	default:
		return "none"
	}
}

func translationTaskMessage(state string) string {
	switch state {
	case "waiting_approval":
		return "等待管理员审批翻译"
	case "waiting_model":
		return "等待翻译模型启用"
	case "queued":
		return "已进入翻译队列"
	case "processing":
		return "正在翻译"
	case "completed":
		return "翻译已完成"
	case "failed":
		return "翻译失败"
	case "rejected":
		return "翻译请求已驳回"
	default:
		return ""
	}
}

func insertTranslationRequest(ctx context.Context, tx *sql.Tx, taskID, trackID, userID, lang, outcome, now string) error {
	_, err := tx.ExecContext(ctx,
		`insert into lyric_translation_request (task_id, track_id, user_id, lang, outcome, created_at)
		 values (?, ?, ?, ?, ?, ?)`,
		taskID, trackID, userID, lang, outcome, now)
	return err
}

func translationRequestExists(ctx context.Context, q rowQuerier, taskID, userID string) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx,
		`select exists(select 1 from lyric_translation_request
		  where task_id = ? and user_id = ? and task_id <> '')`, taskID, userID).Scan(&exists)
	return exists, err
}

// RequestLyricTranslation evaluates one client request for targetLang. It
// merges into an active task, auto-approves for admins/approval-free users, or
// creates a waiting_approval/queued task. Rejected tasks for the same source
// version stay rejected until an admin force-queues them.
func (s *Store) RequestLyricTranslation(ctx context.Context, userID, trackID, lang, sourceVersion string) (LyricRequestOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()

	user, err := s.getUserTx(ctx, tx, userID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `select count(*) from track where id = ? and missing = 0 and locked = 1`, trackID).Scan(&exists); err != nil {
		return LyricRequestOutcome{}, err
	}
	if exists == 0 {
		return LyricRequestOutcome{}, ErrNotFound
	}
	configured, err := translationConfiguredQ(ctx, tx)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	now := Now()
	// A ready layer for this exact source version needs no task.
	var ready int
	if err := tx.QueryRowContext(ctx,
		`select count(*) from lyric_translation
		  where track_id = ? and lang = ? and state = ? and source_version = ? and content <> ''`,
		trackID, lang, LyricTranslationReady, sourceVersion).Scan(&ready); err != nil {
		return LyricRequestOutcome{}, err
	}
	if ready > 0 {
		return LyricRequestOutcome{
			Outcome: "completed", State: "completed", Version: sourceVersion,
			Message: translationTaskMessage("completed"),
		}, nil
	}
	active, err := activeTranslationTaskQ(ctx, tx, trackID, lang)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	if active != nil && active.BaseVersion != sourceVersion {
		if _, err := tx.ExecContext(ctx,
			`update lyric_translation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
			 where id = ? and status in (?, ?, ?)`,
			LyricTaskSuperseded, now, now, active.ID,
			LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing); err != nil {
			return LyricRequestOutcome{}, err
		}
		active = nil
	}
	if active != nil {
		approved := false
		if active.Status == LyricTaskWaitingApproval && (user.IsAdmin || !user.LyricApprovalRequired) {
			if _, err := tx.ExecContext(ctx,
				`update lyric_translation_task set status = ?, approved_by = ?, updated_at = ?
				 where id = ? and status = ?`,
				LyricTaskQueued, userID, now, active.ID, LyricTaskWaitingApproval); err != nil {
				return LyricRequestOutcome{}, err
			}
			active.Status = LyricTaskQueued
			approved = true
		}
		outcomeName := "merged_task"
		if approved {
			outcomeName = "approved"
		}
		present, err := translationRequestExists(ctx, tx, active.ID, userID)
		if err != nil {
			return LyricRequestOutcome{}, err
		}
		if !present {
			if err := insertTranslationRequest(ctx, tx, active.ID, trackID, userID, lang, outcomeName, now); err != nil {
				return LyricRequestOutcome{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return LyricRequestOutcome{}, err
		}
		state := translationTaskAPIState(active.Status, configured)
		return LyricRequestOutcome{
			Outcome: outcomeName, State: state, TaskID: active.ID,
			Version: sourceVersion, Message: translationTaskMessage(state),
		}, nil
	}
	// A rejected translation for the same source version stays rejected.
	var rejected int
	if err := tx.QueryRowContext(ctx,
		`select count(*) from lyric_translation_task
		  where track_id = ? and lang = ? and status = ? and base_version = ?`,
		trackID, lang, LyricTaskCancelled, sourceVersion).Scan(&rejected); err != nil {
		return LyricRequestOutcome{}, err
	}
	if rejected > 0 {
		return LyricRequestOutcome{
			Outcome: "rejected", State: "rejected", Version: sourceVersion,
			Message: translationTaskMessage("rejected"),
		}, nil
	}
	status := LyricTaskWaitingApproval
	approvedBy := ""
	if user.IsAdmin || !user.LyricApprovalRequired {
		status = LyricTaskQueued
		approvedBy = userID
	}
	taskID := NewID()
	if _, err := tx.ExecContext(ctx,
		`insert into lyric_translation_task (id, track_id, lang, status, base_version, approved_by, created_at, updated_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, trackID, lang, status, sourceVersion, approvedBy, now, now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := insertTranslationRequest(ctx, tx, taskID, trackID, userID, lang, status, now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := tx.Commit(); err != nil {
		return LyricRequestOutcome{}, err
	}
	state := translationTaskAPIState(status, configured)
	return LyricRequestOutcome{
		Outcome: status, State: state, TaskID: taskID,
		Version: sourceVersion, Message: translationTaskMessage(state),
	}, nil
}

// AdminQueueTranslation forces a translation task from the admin page,
// bypassing approval and rejected-state suppression.
func (s *Store) AdminQueueTranslation(ctx context.Context, adminID, trackID, lang, sourceVersion string) (LyricRequestOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := s.getUserTx(ctx, tx, adminID); err != nil {
		return LyricRequestOutcome{}, err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `select count(*) from track where id = ? and missing = 0 and locked = 1`, trackID).Scan(&exists); err != nil {
		return LyricRequestOutcome{}, err
	}
	if exists == 0 {
		return LyricRequestOutcome{}, ErrNotFound
	}
	l, err := getLyricTx(ctx, tx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	if l == nil || strings.TrimSpace(l.Content) == "" {
		return LyricRequestOutcome{}, errors.New("source lyric is required")
	}
	if sourceVersion == "" {
		sourceVersion = l.Version
	}
	configured, err := translationConfiguredQ(ctx, tx)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	now := Now()
	active, err := activeTranslationTaskQ(ctx, tx, trackID, lang)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	if active != nil {
		if active.BaseVersion != sourceVersion {
			if _, err := tx.ExecContext(ctx,
				`update lyric_translation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
				 where id = ? and status in (?, ?, ?)`,
				LyricTaskSuperseded, now, now, active.ID,
				LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing); err != nil {
				return LyricRequestOutcome{}, err
			}
		} else {
			if active.Status == LyricTaskWaitingApproval {
				if _, err := tx.ExecContext(ctx,
					`update lyric_translation_task set status = ?, approved_by = ?, updated_at = ?
					 where id = ? and status = ?`,
					LyricTaskQueued, adminID, now, active.ID, LyricTaskWaitingApproval); err != nil {
					return LyricRequestOutcome{}, err
				}
				active.Status = LyricTaskQueued
			}
			present, err := translationRequestExists(ctx, tx, active.ID, adminID)
			if err != nil {
				return LyricRequestOutcome{}, err
			}
			if !present {
				if err := insertTranslationRequest(ctx, tx, active.ID, trackID, adminID, lang, "queued", now); err != nil {
					return LyricRequestOutcome{}, err
				}
			}
			if err := tx.Commit(); err != nil {
				return LyricRequestOutcome{}, err
			}
			state := translationTaskAPIState(active.Status, configured)
			return LyricRequestOutcome{Outcome: "queued", State: state, TaskID: active.ID, Version: sourceVersion, Message: translationTaskMessage(state)}, nil
		}
	}
	// Delete/supersede any old non-active task rows? Keep history; active
	// unique index only covers active statuses.
	taskID := NewID()
	if _, err := tx.ExecContext(ctx,
		`insert into lyric_translation_task (id, track_id, lang, status, base_version, approved_by, created_at, updated_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, trackID, lang, LyricTaskQueued, sourceVersion, adminID, now, now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := insertTranslationRequest(ctx, tx, taskID, trackID, adminID, lang, "queued", now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := tx.Commit(); err != nil {
		return LyricRequestOutcome{}, err
	}
	state := translationTaskAPIState(LyricTaskQueued, configured)
	return LyricRequestOutcome{Outcome: "queued", State: state, TaskID: taskID, Version: sourceVersion, Message: translationTaskMessage(state)}, nil
}

// LyricTranslationRequestSnapshot reports the active/last task state for a
// track+lang and whether userID requested it.
func (s *Store) LyricTranslationRequestSnapshot(ctx context.Context, trackID, userID, lang string) (LyricRequestOutcome, bool, error) {
	configured, err := translationConfiguredQ(ctx, s.db)
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	active, err := activeTranslationTaskQ(ctx, s.db, trackID, lang)
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	if active != nil {
		requested, err := translationRequestExists(ctx, s.db, active.ID, userID)
		state := translationTaskAPIState(active.Status, configured)
		return LyricRequestOutcome{
			Outcome: state, State: state, TaskID: active.ID, Message: translationTaskMessage(state),
		}, requested, err
	}
	var latest LyricTranslationTask
	latest, err = scanTranslationTask(s.db.QueryRowContext(ctx,
		translationTaskSelect+` where t.track_id = ? and t.lang = ? order by t.created_at desc, t.id desc limit 1`,
		trackID, lang))
	if errors.Is(err, sql.ErrNoRows) {
		return LyricRequestOutcome{State: "none"}, false, nil
	}
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	state := translationTaskAPIState(latest.Status, configured)
	requested := false
	if latest.ID != "" {
		requested, err = translationRequestExists(ctx, s.db, latest.ID, userID)
		if err != nil {
			return LyricRequestOutcome{}, false, err
		}
	}
	return LyricRequestOutcome{
		Outcome: state, State: state, TaskID: latest.ID, Message: translationTaskMessage(state),
	}, requested, nil
}

// ApproveLyricTranslationTask moves a waiting translation into the queue.
func (s *Store) ApproveLyricTranslationTask(ctx context.Context, taskID, adminID string) error {
	res, err := s.db.ExecContext(ctx,
		`update lyric_translation_task set status = ?, approved_by = ?, updated_at = ?
		 where id = ? and status = ?`,
		LyricTaskQueued, adminID, Now(), taskID, LyricTaskWaitingApproval)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	t, err := getTranslationTaskQ(ctx, s.db, taskID)
	if err != nil {
		return err
	}
	if t.Status == LyricTaskQueued {
		return nil
	}
	return fmt.Errorf("translation task %s is %s, not waiting for approval", taskID, t.Status)
}

// RejectLyricTranslationTask cancels a task that has not started processing.
func (s *Store) RejectLyricTranslationTask(ctx context.Context, taskID, adminID string) error {
	now := Now()
	res, err := s.db.ExecContext(ctx,
		`update lyric_translation_task set status = ?, rejected_by = ?, updated_at = ?, finished_at = ?, lease_until = ''
		 where id = ? and status in (?, ?)`,
		LyricTaskCancelled, adminID, now, now, taskID, LyricTaskWaitingApproval, LyricTaskQueued)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	t, err := getTranslationTaskQ(ctx, s.db, taskID)
	if err != nil {
		return err
	}
	if t.Status == LyricTaskCancelled {
		return nil
	}
	return fmt.Errorf("translation task %s is %s and cannot be cancelled", taskID, t.Status)
}

// DeleteLyricTranslationTask removes a non-processing task and its request rows.
func (s *Store) DeleteLyricTranslationTask(ctx context.Context, taskID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var status string
	err = tx.QueryRowContext(ctx, `select status from lyric_translation_task where id = ?`, taskID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == LyricTaskProcessing {
		return ErrLyricTaskProcessing
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_translation_request where task_id = ?`, taskID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_translation_task where id = ?`, taskID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListLyricTranslationTasks lists tasks newest first with requester names.
func (s *Store) ListLyricTranslationTasks(ctx context.Context, status string, limit int) ([]LyricTranslationTask, error) {
	if limit <= 0 {
		limit = 100
	}
	query := translationTaskSelect
	args := []any{}
	if status != "" {
		query += ` where t.status = ?`
		args = append(args, status)
	}
	query += ` order by t.created_at desc, t.id desc limit ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []LyricTranslationTask
	for rows.Next() {
		t, err := scanTranslationTask(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if err := fillTranslationRequesters(ctx, s.db, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ClaimNextLyricTranslationTask leases one queued task for processing. Stale
// processing leases are requeued or failed after three attempts.
func (s *Store) ClaimNextLyricTranslationTask(ctx context.Context, lease time.Duration) (*LyricTranslationTask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := Now()
	rows, err := tx.QueryContext(ctx,
		`select id, attempts from lyric_translation_task
		  where status = ? and (lease_until = '' or lease_until <= ?)`,
		LyricTaskProcessing, now)
	if err != nil {
		return nil, err
	}
	type expired struct {
		id       string
		attempts int
	}
	var list []expired
	for rows.Next() {
		var e expired
		if err := rows.Scan(&e.id, &e.attempts); err != nil {
			_ = rows.Close()
			return nil, err
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for _, e := range list {
		if e.attempts >= 3 {
			if _, err := tx.ExecContext(ctx,
				`update lyric_translation_task set status = ?, error_code = ?, error_detail = ?,
				   lease_until = '', updated_at = ?, finished_at = ? where id = ? and status = ?`,
				LyricTaskFailed, "lease_expired", "worker lease expired", now, now, e.id, LyricTaskProcessing); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx,
				`update lyric_translation_request set outcome = ? where task_id = ?`, "failed", e.id); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`update lyric_translation_task set status = ?, lease_until = '', next_attempt_at = '',
				   updated_at = ? where id = ? and status = ?`,
				LyricTaskQueued, now, e.id, LyricTaskProcessing); err != nil {
				return nil, err
			}
		}
	}
	var taskID string
	err = tx.QueryRowContext(ctx,
		`select g.id from lyric_translation_task g
		  join track tr on tr.id = g.track_id and tr.missing = 0 and tr.locked = 1
		  where g.status = ? and (g.next_attempt_at = '' or g.next_attempt_at <= ?)
		  order by g.created_at asc, g.rowid asc limit 1`,
		LyricTaskQueued, now).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	leaseUntil := now
	if lease > 0 {
		leaseUntil = time.Now().UTC().Add(lease).Format(time.RFC3339)
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_translation_task set status = ?, attempts = attempts + 1,
		   started_at = ?, lease_until = ?, updated_at = ?, next_attempt_at = ''
		 where id = ? and status = ?`,
		LyricTaskProcessing, now, leaseUntil, now, taskID, LyricTaskQueued); err != nil {
		return nil, err
	}
	task, err := getTranslationTaskQ(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return task, nil
}

// FinishLyricTranslationTask stores a translation layer only if the source
// lyric version still matches the task and the task is still processing.
func (s *Store) FinishLyricTranslationTask(ctx context.Context, taskID, content, origin, model string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	task, err := getTranslationTaskQ(ctx, tx, taskID)
	if err != nil {
		return false, err
	}
	now := Now()
	if task.Status != LyricTaskProcessing {
		if task.Status == LyricTaskWaitingApproval || task.Status == LyricTaskQueued {
			if _, err := tx.ExecContext(ctx,
				`update lyric_translation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
				 where id = ? and status = ?`,
				LyricTaskSuperseded, now, now, taskID, task.Status); err != nil {
				return false, err
			}
			if err := tx.Commit(); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	current, err := getLyricTx(ctx, tx, task.TrackID)
	if err != nil {
		return false, err
	}
	if current == nil || current.Version != task.BaseVersion {
		if _, err := tx.ExecContext(ctx,
			`update lyric_translation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
			 where id = ? and status = ?`,
			LyricTaskSuperseded, now, now, taskID, LyricTaskProcessing); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}
	if origin == "" {
		origin = LyricOriginGenerated
	}
	if _, err := tx.ExecContext(ctx,
		`insert into lyric_translation
		   (track_id, lang, content, state, origin, model, source_version, error,
		    translated_at, created_at, updated_at)
		 values (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)
		 on conflict(track_id, lang) do update set
		   content = excluded.content, state = excluded.state, origin = excluded.origin,
		   model = excluded.model, source_version = excluded.source_version, error = '',
		   translated_at = excluded.translated_at, updated_at = excluded.updated_at`,
		task.TrackID, task.Lang, content, LyricTranslationReady, origin, model,
		task.BaseVersion, now, now, now); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_translation_task set status = ?, result_version = ?, model = ?,
		   error_code = '', error_detail = '', lease_until = '', updated_at = ?, finished_at = ?
		 where id = ? and status = ?`,
		LyricTaskCompleted, task.BaseVersion, model, now, now, taskID, LyricTaskProcessing); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_translation_request set outcome = ? where task_id = ?`, "completed", taskID); err != nil {
		return false, err
	}
	if task.Lang == "zh-Hans" {
		if _, err := tx.ExecContext(ctx,
			`update lyric set translated = 1, translated_at = ?, translation_state = ?,
			   translation_origin = ? where track_id = ?`,
			now, "translated", origin, task.TrackID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// FailLyricTranslationTask records a technical failure; retry requeues after 30s.
func (s *Store) FailLyricTranslationTask(ctx context.Context, taskID, code, detail string, retry bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	task, err := getTranslationTaskQ(ctx, tx, taskID)
	if err != nil {
		return err
	}
	now := Now()
	if task.Status != LyricTaskProcessing {
		return nil
	}
	if retry {
		next := time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx,
			`update lyric_translation_task set status = ?, next_attempt_at = ?, lease_until = '',
			   error_code = ?, error_detail = ?, updated_at = ? where id = ? and status = ?`,
			LyricTaskQueued, next, code, detail, now, taskID, LyricTaskProcessing); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`update lyric_translation_task set status = ?, error_code = ?, error_detail = ?,
			   lease_until = '', updated_at = ?, finished_at = ? where id = ? and status = ?`,
			LyricTaskFailed, code, detail, now, now, taskID, LyricTaskProcessing); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`update lyric_translation_request set outcome = ? where task_id = ?`, "failed", taskID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

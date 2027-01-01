package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Lyric generation task states.
const (
	LyricTaskWaitingApproval = "waiting_approval"
	LyricTaskQueued          = "queued"
	LyricTaskProcessing      = "processing"
	LyricTaskCompleted       = "completed"
	LyricTaskFailed          = "failed"
	LyricTaskCancelled       = "cancelled"
	LyricTaskSuperseded      = "superseded"
)

// Manual-review issue states.
const (
	LyricIssueOpen       = "open"
	LyricIssueInProgress = "in_progress"
	LyricIssueResolved   = "resolved"
	LyricIssueDismissed  = "dismissed"
)

const (
	lyricInstrumentalDecisionNot = "not_instrumental"
	lyricInstrumentalDecisionYes = "instrumental"
)

// LyricGenerationTask is one high-precision generation job for a track.
type LyricGenerationTask struct {
	ID               string           `json:"id"`
	TrackID          string           `json:"trackId"`
	TrackTitle       string           `json:"trackTitle"`
	TrackArtist      string           `json:"trackArtist"`
	Status           string           `json:"status"`
	BaseVersion      string           `json:"baseVersion"`
	ResultVersion    string           `json:"resultVersion"`
	Model            string           `json:"model"`
	PromptVersion    string           `json:"promptVersion"`
	ErrorCode        string           `json:"errorCode"`
	ErrorDetail      string           `json:"errorDetail"`
	Preprocess       string           `json:"preprocess"`
	FallbackReason   string           `json:"fallbackReason"`
	Stage            string           `json:"stage"`
	StageDetail      string           `json:"stageDetail"`
	StageUpdatedAt   string           `json:"stageUpdatedAt"`
	StageDurationsMs map[string]int64 `json:"stageDurationsMs,omitempty"`
	PromptTokens     int64            `json:"promptTokens"`
	CompletionTokens int64            `json:"completionTokens"`
	TotalTokens      int64            `json:"totalTokens"`
	TranslationMs    int64            `json:"translationMs"`
	CreatedAt        string           `json:"createdAt"`
	UpdatedAt        string           `json:"updatedAt"`
	StartedAt        string           `json:"startedAt"`
	FinishedAt       string           `json:"finishedAt"`
	NextAttemptAt    string           `json:"nextAttemptAt"`
	LeaseUntil       string           `json:"leaseUntil"`
	Attempts         int              `json:"attempts"`
	RequesterCount   int              `json:"requesterCount"`
	Requesters       string           `json:"requesters"`
}

// LyricManualIssue is a merged manual-review issue opened when a user reports
// a generated lyric as wrong.
type LyricManualIssue struct {
	ID          string `json:"id"`
	TrackID     string `json:"trackId"`
	TrackTitle  string `json:"trackTitle"`
	TrackArtist string `json:"trackArtist"`
	Version     string `json:"version"`
	Status      string `json:"status"`
	FirstAt     string `json:"firstAt"`
	LastAt      string `json:"lastAt"`
	UpdatedAt   string `json:"updatedAt"`
	ReportCount int    `json:"reportCount"`
	Reporters   string `json:"reporters"`
}

// LyricRequestOutcome is the synchronous result of a client lyric request.
type LyricRequestOutcome struct {
	Outcome string `json:"outcome"`
	State   string `json:"state"`
	TaskID  string `json:"taskId"`
	IssueID string `json:"issueId"`
	Version string `json:"version"`
	Message string `json:"message"`
}

// LyricTaskProgress is the caller-visible progress snapshot of an active
// high-precision generation task. It omits requester identities, token usage
// and raw provider errors.
type LyricTaskProgress struct {
	Stage          string
	StageDetail    string
	StageUpdatedAt string
	CreatedAt      string
	StartedAt      string
	Attempts       int
}

// LyricVersion is an archived lyric snapshot kept for rollback and audit.
type LyricVersion struct {
	ID                int64  `json:"id"`
	TrackID           string `json:"trackId"`
	Version           string `json:"version"`
	Content           string `json:"content"`
	Source            string `json:"source"`
	Origin            string `json:"origin"`
	TranslationOrigin string `json:"translationOrigin"`
	Model             string `json:"model"`
	ManualBy          string `json:"manualBy"`
	Note              string `json:"note"`
	CreatedAt         string `json:"createdAt"`
	Synced            bool   `json:"synced"`
	Translated        bool   `json:"translated"`
}

func computeLyricVersion(origin, content string, translated bool, translationOrigin string) string {
	h := sha256.New()
	for _, part := range []string{origin, content, translationOrigin, strconv.FormatBool(translated)} {
		_, _ = h.Write([]byte(strconv.Itoa(len(part))))
		_, _ = h.Write([]byte(":"))
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func inferLyricOrigin(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case LyricOriginManual, "upload":
		return LyricOriginManual
	case LyricOriginGenerated:
		return LyricOriginGenerated
	default:
		return LyricOriginScraped
	}
}

func lyricOriginOf(l *Lyric) string {
	if l == nil {
		return ""
	}
	if l.Origin != "" {
		return l.Origin
	}
	return inferLyricOrigin(l.Source)
}

func getLyricTx(ctx context.Context, tx *sql.Tx, trackID string) (*Lyric, error) {
	l, err := scanLyric(tx.QueryRowContext(ctx,
		`select `+lyricColumns+` from lyric where track_id = ?`, trackID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// saveLyricTx writes a lyric row and its history inside an existing write
// transaction. Callers sharing the transaction with task updates get atomic
// manual-upload semantics.
func saveLyricTx(ctx context.Context, tx *sql.Tx, l Lyric) (Lyric, error) {
	existing, err := getLyricTx(ctx, tx, l.TrackID)
	if err != nil {
		return Lyric{}, err
	}
	origin := strings.TrimSpace(l.Origin)
	if origin == "" {
		origin = inferLyricOrigin(l.Source)
	}
	if existing != nil && lyricOriginOf(existing) == LyricOriginManual && origin != LyricOriginManual {
		return Lyric{}, ErrManualLyric
	}
	translationOrigin := strings.TrimSpace(l.TranslationOrigin)
	if translationOrigin == "" {
		if existing != nil && existing.TranslationOrigin != "" {
			translationOrigin = existing.TranslationOrigin
		} else if l.Translated {
			translationOrigin = origin
		}
	}
	now := Now()
	manualBy, manualAt := "", ""
	if origin == LyricOriginManual {
		manualBy = strings.TrimSpace(l.ManualBy)
		if manualBy == "" && existing != nil && lyricOriginOf(existing) == LyricOriginManual {
			manualBy = existing.ManualBy
		}
		manualAt = strings.TrimSpace(l.ManualAt)
		if manualAt == "" {
			manualAt = now
		}
	}

	version := strings.TrimSpace(l.Version)
	if version == "" {
		version = computeLyricVersion(origin, l.Content, l.Translated, translationOrigin)
	}

	if existing != nil {
		oldOrigin := lyricOriginOf(existing)
		oldVersion := existing.Version
		if oldVersion == "" {
			oldVersion = computeLyricVersion(oldOrigin, existing.Content, existing.Translated, existing.TranslationOrigin)
		}
		changed := oldVersion != version ||
			existing.Content != l.Content ||
			existing.Source != l.Source ||
			oldOrigin != origin ||
			existing.Translated != l.Translated ||
			existing.TranslationOrigin != translationOrigin ||
			existing.Synced != l.Synced
		if changed {
			note := strings.TrimSpace(l.HistoryNote)
			if runes := []rune(note); len(runes) > 200 {
				note = string(runes[:200])
			}
			if note == "" && origin == LyricOriginManual {
				note = "manual"
			}
			if _, err := tx.ExecContext(ctx,
				`insert into lyric_version_history
				   (track_id, version, content, source, origin, translation_origin, synced, translated,
				    model, manual_by, note, created_at)
				 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				l.TrackID, oldVersion, existing.Content, existing.Source, oldOrigin,
				existing.TranslationOrigin, boolInt(existing.Synced), boolInt(existing.Translated),
				existing.Model, existing.ManualBy, note, now); err != nil {
				return Lyric{}, err
			}
		}
	}

	synced := boolInt(l.Synced)
	translated := boolInt(l.Translated)
	translatedAt := l.TranslatedAt
	if l.Translated {
		if translatedAt == "" {
			translatedAt = now
		}
	} else {
		translatedAt = ""
	}
	if _, err := tx.ExecContext(ctx,
		`insert into lyric (track_id, source, remote_id, synced, content, translated, translated_at,
		   translation_state, created_at, updated_at, word_timing,
		   origin, version, translation_origin, model, manual_by, manual_at, source_lang)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 on conflict(track_id) do update set source = excluded.source, remote_id = excluded.remote_id,
		   synced = excluded.synced, content = excluded.content, translated = excluded.translated,
		   translated_at = excluded.translated_at, translation_state = excluded.translation_state,
		   word_timing = excluded.word_timing, word_checked = '',
		   origin = excluded.origin, version = excluded.version,
		   translation_origin = excluded.translation_origin, model = excluded.model,
		   manual_by = excluded.manual_by, manual_at = excluded.manual_at,
		   source_lang = excluded.source_lang, updated_at = excluded.updated_at`,
		l.TrackID, l.Source, l.RemoteID, synced, l.Content, translated, translatedAt,
		l.TranslationState, now, now, l.WordTiming,
		origin, version, translationOrigin, l.Model, manualBy, manualAt, strings.TrimSpace(l.SourceLang)); err != nil {
		return Lyric{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`update track set lyric_state = ?, lyric_source = ? where id = ?`,
		LyricDone, l.Source, l.TrackID); err != nil {
		return Lyric{}, err
	}
	if origin == LyricOriginManual {
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
			 where track_id = ? and status in (?, ?, ?)`,
			LyricTaskSuperseded, now, now, l.TrackID,
			LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing); err != nil {
			return Lyric{}, err
		}
		if _, err := tx.ExecContext(ctx,
			`update lyric_manual_issue set status = ?, updated_at = ?
			 where track_id = ? and status in (?, ?)`,
			LyricIssueResolved, now, l.TrackID, LyricIssueOpen, LyricIssueInProgress); err != nil {
			return Lyric{}, err
		}
	}
	l.Origin = origin
	l.Version = version
	l.TranslationOrigin = translationOrigin
	l.ManualBy = manualBy
	l.ManualAt = manualAt
	l.UpdatedAt = now
	if l.CreatedAt == "" {
		if existing != nil && existing.CreatedAt != "" {
			l.CreatedAt = existing.CreatedAt
		} else {
			l.CreatedAt = now
		}
	}
	return l, nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type rowsQuerier interface {
	rowQuerier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func settingValueQ(ctx context.Context, q rowQuerier, key string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `select value from setting where key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func firstSettingQ(ctx context.Context, q rowQuerier, keys ...string) (string, error) {
	for _, key := range keys {
		v, err := settingValueQ(ctx, q, key)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(v) != "" {
			return v, nil
		}
	}
	return "", nil
}

func highPrecisionConfiguredQ(ctx context.Context, q rowQuerier) (bool, error) {
	enabled, err := settingValueQ(ctx, q, "lyric.gen.enabled")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(enabled) != "1" {
		return false, nil
	}
	baseURL, err := firstSettingQ(ctx, q,
		"lyric.gen.baseurl", "lyric.gen.base_url", "lyric.gen.api_base", "lyric.gen.api_url", "lyric.gen.endpoint", "lyric.gen.url")
	if err != nil {
		return false, err
	}
	model, err := firstSettingQ(ctx, q, "lyric.gen.model", "lyric.gen.model_name")
	if err != nil {
		return false, err
	}
	apiKey, err := firstSettingQ(ctx, q, "lyric.gen.apikey", "lyric.gen.api_key", "lyric.gen.apiKey", "lyric.gen.key")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(baseURL) != "" && strings.TrimSpace(model) != "" && strings.TrimSpace(apiKey) != "", nil
}

// HighPrecisionConfigured reports whether the high-precision model is enabled
// and has non-empty endpoint, model and API key settings.
func (s *Store) HighPrecisionConfigured(ctx context.Context) bool {
	ok, err := highPrecisionConfiguredQ(ctx, s.db)
	return err == nil && ok
}

const lyricTaskSelect = `select t.id, t.track_id, t.status, t.base_version, t.result_version,
	t.model, t.prompt_version, t.attempts, t.next_attempt_at, t.lease_until,
	t.error_code, t.error_detail, t.preprocess, t.fallback_reason,
	t.stage, t.stage_detail, t.stage_updated_at, t.stage_durations,
	t.prompt_tokens, t.completion_tokens, t.total_tokens, t.translation_ms,
	t.created_at, t.updated_at, t.started_at, t.finished_at,
	coalesce(tr.title, ''), coalesce(nullif(tr.artist_credit,''), ar.name, '')
	from lyric_generation_task t
	left join track tr on tr.id = t.track_id
	left join artist ar on ar.id = tr.artist_id`

func scanGenerationTask(row interface{ Scan(...any) error }) (LyricGenerationTask, error) {
	var t LyricGenerationTask
	var stageDurations string
	err := row.Scan(&t.ID, &t.TrackID, &t.Status, &t.BaseVersion, &t.ResultVersion,
		&t.Model, &t.PromptVersion, &t.Attempts, &t.NextAttemptAt, &t.LeaseUntil,
		&t.ErrorCode, &t.ErrorDetail, &t.Preprocess, &t.FallbackReason,
		&t.Stage, &t.StageDetail, &t.StageUpdatedAt, &stageDurations,
		&t.PromptTokens, &t.CompletionTokens, &t.TotalTokens, &t.TranslationMs,
		&t.CreatedAt, &t.UpdatedAt, &t.StartedAt, &t.FinishedAt,
		&t.TrackTitle, &t.TrackArtist)
	if err == nil && strings.TrimSpace(stageDurations) != "" {
		_ = json.Unmarshal([]byte(stageDurations), &t.StageDurationsMs)
	}
	return t, err
}

func fillTaskRequesters(ctx context.Context, q rowsQuerier, tasks []LyricGenerationTask) error {
	if len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]*LyricGenerationTask, len(tasks))
	args := make([]any, 0, len(tasks))
	placeholders := make([]string, 0, len(tasks))
	for i := range tasks {
		byID[tasks[i].ID] = &tasks[i]
		placeholders = append(placeholders, "?")
		args = append(args, tasks[i].ID)
	}
	rows, err := q.QueryContext(ctx, `select r.task_id, u.username
		from lyric_generation_request r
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

func getGenerationTaskQ(ctx context.Context, q rowQuerier, id string) (*LyricGenerationTask, error) {
	t, err := scanGenerationTask(q.QueryRowContext(ctx, lyricTaskSelect+` where t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func activeGenerationTaskQ(ctx context.Context, q rowQuerier, trackID string) (*LyricGenerationTask, error) {
	t, err := scanGenerationTask(q.QueryRowContext(ctx,
		lyricTaskSelect+` where t.track_id = ? and t.status in (?, ?, ?)
		order by t.created_at desc, t.id desc limit 1`,
		trackID, LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func taskAPIState(status string, configured bool) string {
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
	default:
		return "none"
	}
}

func taskOutcome(status string, configured bool) string {
	switch status {
	case LyricTaskWaitingApproval:
		return "waiting_approval"
	case LyricTaskQueued:
		if !configured {
			return "queued"
		}
		return "queued"
	case LyricTaskProcessing:
		return "queued"
	case LyricTaskCompleted:
		return "completed"
	case LyricTaskFailed:
		return "failed"
	default:
		return ""
	}
}

func taskMessage(state string) string {
	switch state {
	case "waiting_approval":
		return "等待管理员审批"
	case "waiting_model":
		return "等待模型启用"
	case "queued":
		return "已进入生成队列"
	case "processing":
		return "正在生成高精度歌词"
	case "manual_review":
		return "已转人工处理"
	case "completed":
		return "已生成高精度歌词"
	case "failed":
		return "生成失败"
	case "suspected_instrumental":
		return "疑似纯音乐，跳过生成"
	case "rejected_manual":
		return "人工歌词为权威版本，无需请求高精度歌词"
	case "refresh_required":
		return "高精度歌词已生成，请刷新"
	default:
		return ""
	}
}

func (s *Store) getUserTx(ctx context.Context, tx *sql.Tx, userID string) (*User, error) {
	return s.scanUser(tx.QueryRowContext(ctx,
		`select id, issuer, subject, username, display_name, email, is_admin, lyric_approval_required, ai_recommendation_enabled, cache_songs, created_at, last_login_at
		   from user where id = ?`, userID))
}

func insertGenerationRequest(ctx context.Context, tx *sql.Tx, trackID, userID, observed, outcome, taskID, issueID, now string) error {
	_, err := tx.ExecContext(ctx,
		`insert into lyric_generation_request
		   (track_id, user_id, observed_version, outcome, task_id, issue_id, created_at)
		 values (?, ?, ?, ?, ?, ?, ?)`,
		trackID, userID, observed, outcome, taskID, issueID, now)
	return err
}

func requestLinkedToTaskExists(ctx context.Context, tx *sql.Tx, trackID, userID, taskID string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx,
		`select exists(select 1 from lyric_generation_request
		  where track_id = ? and user_id = ? and task_id = ? and task_id <> '')`,
		trackID, userID, taskID).Scan(&exists)
	return exists, err
}

func requestLinkedToIssueExists(ctx context.Context, tx *sql.Tx, trackID, userID, issueID string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx,
		`select exists(select 1 from lyric_generation_request
		  where track_id = ? and user_id = ? and issue_id = ? and issue_id <> '')`,
		trackID, userID, issueID).Scan(&exists)
	return exists, err
}

func instrumentalTitleHeuristic(title string) bool {
	lower := strings.ToLower(title)
	for _, keyword := range []string{"纯音乐", "伴奏", "instrumental", "off vocal", "karaoke"} {
		if strings.Contains(lower, keyword) {
			return true
		}
	}
	return false
}

func instrumentalOverrideQ(ctx context.Context, q rowQuerier, trackID string) (string, error) {
	var decision string
	err := q.QueryRowContext(ctx,
		`select decision from lyric_instrumental_override where track_id = ?`, trackID).Scan(&decision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return decision, err
}

func upsertInstrumentalOverride(ctx context.Context, tx *sql.Tx, trackID, decision, userID, now string) error {
	_, err := tx.ExecContext(ctx,
		`insert into lyric_instrumental_override (track_id, decision, updated_by, updated_at)
		 values (?, ?, ?, ?)
		 on conflict(track_id) do update set decision = excluded.decision,
		   updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		trackID, decision, userID, now)
	return err
}

func mergeTaskRequestTx(ctx context.Context, tx *sql.Tx, user *User, trackID, observed string,
	task *LyricGenerationTask, configured bool, version string) (LyricRequestOutcome, error) {
	now := Now()
	approved := false
	if task.Status == LyricTaskWaitingApproval && (user.IsAdmin || !user.LyricApprovalRequired) {
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_task set status = ?, updated_at = ? where id = ? and status = ?`,
			LyricTaskQueued, now, task.ID, LyricTaskWaitingApproval); err != nil {
			return LyricRequestOutcome{}, err
		}
		task.Status = LyricTaskQueued
		approved = true
	}
	outcomeName := "merged_task"
	if approved {
		outcomeName = "approved"
	}
	exists, err := requestLinkedToTaskExists(ctx, tx, trackID, user.ID, task.ID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	if !exists {
		if err := insertGenerationRequest(ctx, tx, trackID, user.ID, observed, outcomeName, task.ID, "", now); err != nil {
			return LyricRequestOutcome{}, err
		}
	} else if approved {
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_request set outcome = ?
			 where track_id = ? and user_id = ? and task_id = ? and outcome = ?`,
			outcomeName, trackID, user.ID, task.ID, "waiting_approval"); err != nil {
			return LyricRequestOutcome{}, err
		}
	}
	state := taskAPIState(task.Status, configured)
	return LyricRequestOutcome{
		Outcome: outcomeName,
		State:   state,
		TaskID:  task.ID,
		Version: version,
		Message: taskMessage(state),
	}, nil
}

// RequestHighPrecisionLyric evaluates a unified high-precision lyric request
// inside one SQLite write transaction. Manual lyrics are never overwritten or
// reported; generated lyrics open a merged manual-review issue; everything else
// follows approval, merging and instrumental heuristics.
func (s *Store) RequestHighPrecisionLyric(ctx context.Context, userID, trackID, observedVersion string) (LyricRequestOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()

	user, err := s.getUserTx(ctx, tx, userID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	var title string
	err = tx.QueryRowContext(ctx, `select title from track where id = ? and missing = 0 and locked = 1`, trackID).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return LyricRequestOutcome{}, ErrNotFound
	}
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	l, err := getLyricTx(ctx, tx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	configured, err := highPrecisionConfiguredQ(ctx, tx)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	now := Now()
	origin := lyricOriginOf(l)
	version := ""
	if l != nil {
		version = l.Version
	}

	if origin == LyricOriginManual {
		return LyricRequestOutcome{
			Outcome: "rejected_manual",
			State:   "rejected_manual",
			Version: version,
			Message: taskMessage("rejected_manual"),
		}, nil
	}

	if origin == LyricOriginGenerated {
		active, err := activeGenerationTaskQ(ctx, tx, trackID)
		if err != nil {
			return LyricRequestOutcome{}, err
		}
		if active != nil {
			res, err := mergeTaskRequestTx(ctx, tx, user, trackID, observedVersion, active, configured, version)
			if err != nil {
				return LyricRequestOutcome{}, err
			}
			if err := tx.Commit(); err != nil {
				return LyricRequestOutcome{}, err
			}
			return res, nil
		}
		if observedVersion != version {
			if err := insertGenerationRequest(ctx, tx, trackID, userID, observedVersion, "refresh_required", "", "", now); err != nil {
				return LyricRequestOutcome{}, err
			}
			if err := tx.Commit(); err != nil {
				return LyricRequestOutcome{}, err
			}
			return LyricRequestOutcome{
				Outcome: "refresh_required",
				State:   "refresh_required",
				Version: version,
				Message: taskMessage("refresh_required"),
			}, nil
		}
		var issueID string
		var issueStatus string
		err = tx.QueryRowContext(ctx,
			`select id, status from lyric_manual_issue
			 where track_id = ? and status in (?, ?) order by first_at desc limit 1`,
			trackID, LyricIssueOpen, LyricIssueInProgress).Scan(&issueID, &issueStatus)
		newIssue := false
		switch {
		case errors.Is(err, sql.ErrNoRows):
			issueID = NewID()
			newIssue = true
			issueStatus = LyricIssueOpen
			if _, err := tx.ExecContext(ctx,
				`insert into lyric_manual_issue (id, track_id, version, status, first_at, last_at, updated_at)
				 values (?, ?, ?, ?, ?, ?, ?)`,
				issueID, trackID, version, issueStatus, now, now, now); err != nil {
				return LyricRequestOutcome{}, err
			}
		case err != nil:
			return LyricRequestOutcome{}, err
		default:
			if _, err := tx.ExecContext(ctx,
				`update lyric_manual_issue set last_at = ?, updated_at = ?,
				   version = case when version = '' then ? else version end where id = ?`,
				now, now, version, issueID); err != nil {
				return LyricRequestOutcome{}, err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`insert into lyric_manual_report (issue_id, user_id, created_at)
			 values (?, ?, ?) on conflict(issue_id, user_id) do nothing`,
			issueID, userID, now); err != nil {
			return LyricRequestOutcome{}, err
		}
		exists, err := requestLinkedToIssueExists(ctx, tx, trackID, userID, issueID)
		if err != nil {
			return LyricRequestOutcome{}, err
		}
		if !exists {
			outcomeName := "merged_issue"
			if newIssue {
				outcomeName = "manual_review"
			}
			if err := insertGenerationRequest(ctx, tx, trackID, userID, observedVersion, outcomeName, "", issueID, now); err != nil {
				return LyricRequestOutcome{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return LyricRequestOutcome{}, err
		}
		return LyricRequestOutcome{
			Outcome: "manual_review",
			State:   "manual_review",
			IssueID: issueID,
			Version: version,
			Message: taskMessage("manual_review"),
		}, nil
	}

	// Scraped lyrics or no lyrics.
	active, err := activeGenerationTaskQ(ctx, tx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	if active != nil {
		res, err := mergeTaskRequestTx(ctx, tx, user, trackID, observedVersion, active, configured, version)
		if err != nil {
			return LyricRequestOutcome{}, err
		}
		if err := tx.Commit(); err != nil {
			return LyricRequestOutcome{}, err
		}
		return res, nil
	}

	override, err := instrumentalOverrideQ(ctx, tx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	hit := false
	switch override {
	case lyricInstrumentalDecisionYes:
		hit = true
	case lyricInstrumentalDecisionNot:
		hit = false
	default:
		hit = instrumentalTitleHeuristic(title)
	}
	if hit {
		if user.IsAdmin && override != lyricInstrumentalDecisionYes {
			if err := upsertInstrumentalOverride(ctx, tx, trackID, lyricInstrumentalDecisionNot, userID, now); err != nil {
				return LyricRequestOutcome{}, err
			}
		} else {
			if err := insertGenerationRequest(ctx, tx, trackID, userID, observedVersion, "suspected_instrumental", "", "", now); err != nil {
				return LyricRequestOutcome{}, err
			}
			if err := tx.Commit(); err != nil {
				return LyricRequestOutcome{}, err
			}
			return LyricRequestOutcome{
				Outcome: "suspected_instrumental",
				State:   "suspected_instrumental",
				Version: version,
				Message: taskMessage("suspected_instrumental"),
			}, nil
		}
	}

	status := LyricTaskWaitingApproval
	if user.IsAdmin || !user.LyricApprovalRequired {
		status = LyricTaskQueued
	}
	baseVersion := ""
	if l != nil {
		baseVersion = l.Version
	}
	taskID := NewID()
	if _, err := tx.ExecContext(ctx,
		`insert into lyric_generation_task (id, track_id, status, base_version, created_at, updated_at)
		 values (?, ?, ?, ?, ?, ?)`,
		taskID, trackID, status, baseVersion, now, now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := insertGenerationRequest(ctx, tx, trackID, userID, observedVersion, status, taskID, "", now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := tx.Commit(); err != nil {
		return LyricRequestOutcome{}, err
	}
	state := taskAPIState(status, configured)
	return LyricRequestOutcome{
		Outcome: status,
		State:   state,
		TaskID:  taskID,
		Version: version,
		Message: taskMessage(state),
	}, nil
}

// AdminQueueHighPrecision forces a high-precision generation task from the
// admin page, bypassing approval and the instrumental title heuristic.
func (s *Store) AdminQueueHighPrecision(ctx context.Context, adminID, trackID string) (LyricRequestOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var title string
	err = tx.QueryRowContext(ctx, `select title from track where id = ? and missing = 0 and locked = 1`, trackID).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return LyricRequestOutcome{}, ErrNotFound
	}
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	l, err := getLyricTx(ctx, tx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	configured, err := highPrecisionConfiguredQ(ctx, tx)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	now := Now()
	version := ""
	if l != nil {
		version = l.Version
	}
	if lyricOriginOf(l) == LyricOriginManual {
		return LyricRequestOutcome{
			Outcome: "rejected_manual",
			State:   "rejected_manual",
			Version: version,
			Message: taskMessage("rejected_manual"),
		}, nil
	}
	if err := upsertInstrumentalOverride(ctx, tx, trackID, lyricInstrumentalDecisionNot, adminID, now); err != nil {
		return LyricRequestOutcome{}, err
	}
	active, err := activeGenerationTaskQ(ctx, tx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, err
	}
	if active != nil {
		approved := false
		if active.Status == LyricTaskWaitingApproval {
			if _, err := tx.ExecContext(ctx,
				`update lyric_generation_task set status = ?, updated_at = ? where id = ? and status = ?`,
				LyricTaskQueued, now, active.ID, LyricTaskWaitingApproval); err != nil {
				return LyricRequestOutcome{}, err
			}
			active.Status = LyricTaskQueued
			approved = true
		}
		outcomeName := "merged_task"
		if approved {
			outcomeName = "approved"
		}
		exists, err := requestLinkedToTaskExists(ctx, tx, trackID, adminID, active.ID)
		if err != nil {
			return LyricRequestOutcome{}, err
		}
		if !exists {
			if err := insertGenerationRequest(ctx, tx, trackID, adminID, version, outcomeName, active.ID, "", now); err != nil {
				return LyricRequestOutcome{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return LyricRequestOutcome{}, err
		}
		state := taskAPIState(active.Status, configured)
		return LyricRequestOutcome{
			Outcome: outcomeName,
			State:   state,
			TaskID:  active.ID,
			Version: version,
			Message: taskMessage(state),
		}, nil
	}
	baseVersion := ""
	if l != nil {
		baseVersion = l.Version
	}
	taskID := NewID()
	if _, err := tx.ExecContext(ctx,
		`insert into lyric_generation_task (id, track_id, status, base_version, created_at, updated_at)
		 values (?, ?, ?, ?, ?, ?)`,
		taskID, trackID, LyricTaskQueued, baseVersion, now, now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := insertGenerationRequest(ctx, tx, trackID, adminID, baseVersion, "queued", taskID, "", now); err != nil {
		return LyricRequestOutcome{}, err
	}
	if err := tx.Commit(); err != nil {
		return LyricRequestOutcome{}, err
	}
	state := taskAPIState(LyricTaskQueued, configured)
	return LyricRequestOutcome{
		Outcome: "queued",
		State:   state,
		TaskID:  taskID,
		Version: version,
		Message: taskMessage(state),
	}, nil
}

// LyricRequestSnapshot derives the current request state for the GET lyrics
// response and reports whether the caller has requested the current active task
// or latest result.
func (s *Store) LyricRequestSnapshot(ctx context.Context, trackID, userID string) (LyricRequestOutcome, bool, error) {
	configured, err := highPrecisionConfiguredQ(ctx, s.db)
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	l, err := s.Lyric(ctx, trackID)
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	origin := lyricOriginOf(l)
	version := ""
	if l != nil {
		version = l.Version
	}
	requested, err := s.requestedByMe(ctx, trackID, userID, l)
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	if origin == LyricOriginManual {
		return LyricRequestOutcome{
			Outcome: "rejected_manual",
			State:   "rejected_manual",
			Version: version,
			Message: taskMessage("rejected_manual"),
		}, requested, nil
	}
	active, err := activeGenerationTaskQ(ctx, s.db, trackID)
	if err != nil {
		return LyricRequestOutcome{}, false, err
	}
	if active != nil {
		state := taskAPIState(active.Status, configured)
		return LyricRequestOutcome{
			Outcome: taskOutcome(active.Status, configured),
			State:   state,
			TaskID:  active.ID,
			Version: version,
			Message: taskMessage(state),
		}, requested, nil
	}
	var issueID string
	err = s.db.QueryRowContext(ctx,
		`select id from lyric_manual_issue where track_id = ? and status in (?, ?) order by first_at desc limit 1`,
		trackID, LyricIssueOpen, LyricIssueInProgress).Scan(&issueID)
	switch {
	case err == nil:
		return LyricRequestOutcome{
			Outcome: "manual_review",
			State:   "manual_review",
			IssueID: issueID,
			Version: version,
			Message: taskMessage("manual_review"),
		}, requested, nil
	case !errors.Is(err, sql.ErrNoRows):
		return LyricRequestOutcome{}, false, err
	}
	if origin == LyricOriginGenerated {
		// Generated results have no active issue; the requester sees the
		// completed status until a new request opens a manual issue.
		state := "none"
		message := ""
		if requested {
			state = "completed"
			message = taskMessage(state)
		}
		return LyricRequestOutcome{
			Outcome: "completed",
			State:   state,
			Version: version,
			Message: message,
		}, requested, nil
	}
	var lastStatus string
	err = s.db.QueryRowContext(ctx,
		`select status from lyric_generation_task where track_id = ? order by created_at desc, id desc limit 1`,
		trackID).Scan(&lastStatus)
	switch {
	case err == nil && lastStatus == LyricTaskFailed:
		return LyricRequestOutcome{
			Outcome: "failed",
			State:   "failed",
			Version: version,
			Message: taskMessage("failed"),
		}, requested, nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return LyricRequestOutcome{}, false, err
	}
	var lastRequestOutcome string
	err = s.db.QueryRowContext(ctx,
		`select outcome from lyric_generation_request where track_id = ? and user_id = ? order by id desc limit 1`,
		trackID, userID).Scan(&lastRequestOutcome)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return LyricRequestOutcome{}, false, err
	}
	if lastRequestOutcome == "failed" {
		return LyricRequestOutcome{
			Outcome: "failed",
			State:   "failed",
			Version: version,
			Message: taskMessage("failed"),
		}, requested, nil
	}
	if lastRequestOutcome == "suspected_instrumental" {
		override, overrideErr := instrumentalOverrideQ(ctx, s.db, trackID)
		if overrideErr != nil {
			return LyricRequestOutcome{}, false, overrideErr
		}
		if override != lyricInstrumentalDecisionNot {
			return LyricRequestOutcome{
				Outcome: "suspected_instrumental",
				State:   "suspected_instrumental",
				Version: version,
				Message: taskMessage("suspected_instrumental"),
			}, requested, nil
		}
	}
	return LyricRequestOutcome{
		Outcome: "",
		State:   "none",
		Version: version,
	}, requested, nil
}

// LyricRequestProgress returns the caller-visible request state plus progress
// metadata for the active generation task, if any.
func (s *Store) LyricRequestProgress(ctx context.Context, trackID, userID string) (LyricRequestOutcome, bool, *LyricTaskProgress, error) {
	outcome, requested, err := s.LyricRequestSnapshot(ctx, trackID, userID)
	if err != nil || outcome.TaskID == "" {
		return outcome, requested, nil, err
	}
	task, err := getGenerationTaskQ(ctx, s.db, outcome.TaskID)
	if errors.Is(err, ErrNotFound) {
		return outcome, requested, nil, nil
	}
	if err != nil {
		return outcome, requested, nil, err
	}
	return outcome, requested, &LyricTaskProgress{
		Stage:          task.Stage,
		StageDetail:    task.StageDetail,
		StageUpdatedAt: task.StageUpdatedAt,
		CreatedAt:      task.CreatedAt,
		StartedAt:      task.StartedAt,
		Attempts:       task.Attempts,
	}, nil
}

type requestRow struct {
	trackID, userID, observed, outcome, taskID, issueID, createdAt string
}

func (s *Store) latestRequest(ctx context.Context, trackID, userID string) (*requestRow, error) {
	var r requestRow
	err := s.db.QueryRowContext(ctx,
		`select track_id, user_id, observed_version, outcome, task_id, issue_id, created_at
		   from lyric_generation_request
		  where track_id = ? and user_id = ?
		  order by id desc limit 1`, trackID, userID).
		Scan(&r.trackID, &r.userID, &r.observed, &r.outcome, &r.taskID, &r.issueID, &r.createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) requestedByMe(ctx context.Context, trackID, userID string, l *Lyric) (bool, error) {
	latest, err := s.latestRequest(ctx, trackID, userID)
	if err != nil || latest == nil {
		return false, err
	}
	active, err := activeGenerationTaskQ(ctx, s.db, trackID)
	if err != nil {
		return false, err
	}
	if active != nil {
		return latest.taskID == active.ID, nil
	}
	var activeIssueID string
	err = s.db.QueryRowContext(ctx,
		`select id from lyric_manual_issue where track_id = ? and status in (?, ?) order by first_at desc limit 1`,
		trackID, LyricIssueOpen, LyricIssueInProgress).Scan(&activeIssueID)
	if err == nil {
		return latest.issueID == activeIssueID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if latest.taskID != "" {
		var status, resultVersion string
		err := s.db.QueryRowContext(ctx,
			`select status, result_version from lyric_generation_task where id = ?`, latest.taskID).
			Scan(&status, &resultVersion)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if status == LyricTaskCompleted && lyricOriginOf(l) == LyricOriginGenerated && l != nil && resultVersion == l.Version {
			return true, nil
		}
		if status == LyricTaskFailed {
			return true, nil
		}
		return false, nil
	}
	if latest.issueID != "" {
		var status string
		err := s.db.QueryRowContext(ctx, `select status from lyric_manual_issue where id = ?`, latest.issueID).Scan(&status)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		return status == LyricIssueOpen || status == LyricIssueInProgress, nil
	}
	switch latest.outcome {
	case "suspected_instrumental", "failed", "refresh_required":
		return latest.outcome != "refresh_required", nil
	}
	return false, nil
}

// ApproveLyricTask moves a waiting task into the generation queue.
func (s *Store) ApproveLyricTask(ctx context.Context, taskID string) error {
	res, err := s.db.ExecContext(ctx,
		`update lyric_generation_task set status = ?, updated_at = ? where id = ? and status = ?`,
		LyricTaskQueued, Now(), taskID, LyricTaskWaitingApproval)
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
	t, err := getGenerationTaskQ(ctx, s.db, taskID)
	if err != nil {
		return err
	}
	if t.Status == LyricTaskQueued {
		return nil
	}
	return fmt.Errorf("lyric task %s is %s, not waiting for approval", taskID, t.Status)
}

// ErrLyricTaskProcessing is returned when a caller tries to delete a task that
// is currently being processed by a worker.
var ErrLyricTaskProcessing = errors.New("processing lyric task cannot be deleted")

// DeleteLyricTask removes a non-processing task and its linked request audit
// rows. Processing tasks must finish or fail first; their lyrics/history are
// never touched by deleting a task record.
func (s *Store) DeleteLyricTask(ctx context.Context, taskID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var status string
	err = tx.QueryRowContext(ctx, `select status from lyric_generation_task where id = ?`, taskID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == LyricTaskProcessing {
		return ErrLyricTaskProcessing
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_generation_request where task_id = ?`, taskID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_generation_task where id = ?`, taskID); err != nil {
		return err
	}
	return tx.Commit()
}

// RejectLyricTask cancels a task that has not started processing yet.
func (s *Store) RejectLyricTask(ctx context.Context, taskID string) error {
	now := Now()
	res, err := s.db.ExecContext(ctx,
		`update lyric_generation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
		 where id = ? and status in (?, ?)`,
		LyricTaskCancelled, now, now, taskID, LyricTaskWaitingApproval, LyricTaskQueued)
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
	t, err := getGenerationTaskQ(ctx, s.db, taskID)
	if err != nil {
		return err
	}
	if t.Status == LyricTaskCancelled {
		return nil
	}
	return fmt.Errorf("lyric task %s is %s and cannot be cancelled", taskID, t.Status)
}

// ListLyricTasks lists generation tasks newest first, optionally filtered by
// status, with aggregated requester counts and usernames.
func (s *Store) ListLyricTasks(ctx context.Context, status string, limit int) ([]LyricGenerationTask, error) {
	if limit <= 0 {
		limit = 100
	}
	query := lyricTaskSelect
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
	var out []LyricGenerationTask
	for rows.Next() {
		t, err := scanGenerationTask(rows)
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
	if err := fillTaskRequesters(ctx, s.db, out); err != nil {
		return nil, err
	}
	return out, nil
}

// LyricGenerationTask loads one task with its requesters.
func (s *Store) LyricGenerationTask(ctx context.Context, id string) (*LyricGenerationTask, error) {
	t, err := getGenerationTaskQ(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	tasks := []LyricGenerationTask{*t}
	if err := fillTaskRequesters(ctx, s.db, tasks); err != nil {
		return nil, err
	}
	return &tasks[0], nil
}

// ClaimNextLyricTask leases and returns the next queued task and its track.
// Expired processing leases are reclaimed first; a task that has exhausted
// three attempts becomes failed.
func (s *Store) ClaimNextLyricTask(ctx context.Context, lease time.Duration) (*LyricGenerationTask, *Track, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := Now()

	type expiredTask struct {
		id       string
		attempts int
	}
	rows, err := tx.QueryContext(ctx,
		`select id, attempts from lyric_generation_task
		  where status = ? and (lease_until = '' or lease_until <= ?)`,
		LyricTaskProcessing, now)
	if err != nil {
		return nil, nil, err
	}
	var expired []expiredTask
	for rows.Next() {
		var e expiredTask
		if err := rows.Scan(&e.id, &e.attempts); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		expired = append(expired, e)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, err
	}
	_ = rows.Close()
	for _, e := range expired {
		if e.attempts >= 3 {
			if _, err := tx.ExecContext(ctx,
				`update lyric_generation_task set status = ?, error_code = ?, error_detail = ?,
				   lease_until = '', updated_at = ?, finished_at = ? where id = ? and status = ?`,
				LyricTaskFailed, "lease_expired", "worker lease expired", now, now, e.id, LyricTaskProcessing); err != nil {
				return nil, nil, err
			}
			if _, err := tx.ExecContext(ctx,
				`update lyric_generation_request set outcome = ? where task_id = ?`,
				"failed", e.id); err != nil {
				return nil, nil, err
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`update lyric_generation_task set status = ?, lease_until = '', next_attempt_at = '',
				   updated_at = ? where id = ? and status = ?`,
				LyricTaskQueued, now, e.id, LyricTaskProcessing); err != nil {
				return nil, nil, err
			}
		}
	}

	var taskID string
	err = tx.QueryRowContext(ctx,
		`select g.id from lyric_generation_task g
		  join track tr on tr.id = g.track_id and tr.missing = 0 and tr.locked = 1
		  where g.status = ? and (g.next_attempt_at = '' or g.next_attempt_at <= ?)
		  order by g.created_at asc, g.rowid asc limit 1`,
		LyricTaskQueued, now).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	leaseUntil := ""
	if lease > 0 {
		leaseUntil = time.Now().UTC().Add(lease).Format(time.RFC3339)
	} else {
		leaseUntil = now
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_generation_task set status = ?, attempts = attempts + 1,
		   started_at = ?, lease_until = ?, updated_at = ?, next_attempt_at = '',
		   stage = ?, stage_detail = '', stage_updated_at = ?
		 where id = ? and status = ?`,
		LyricTaskProcessing, now, leaseUntil, now, "starting", now, taskID, LyricTaskQueued); err != nil {
		return nil, nil, err
	}
	task, err := getGenerationTaskQ(ctx, tx, taskID)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	track, err := s.Track(ctx, task.TrackID)
	if err != nil {
		return task, nil, err
	}
	return task, track, nil
}

// FinishLyricGenerationTask stores a generated lyric only if the task still
// owns the current lyric version and is still processing. Stale results are
// marked superseded and return (false, nil).
func (s *Store) FinishLyricGenerationTask(ctx context.Context, taskID string, l Lyric) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	task, err := getGenerationTaskQ(ctx, tx, taskID)
	if err != nil {
		return false, err
	}
	now := Now()
	if task.Status != LyricTaskProcessing {
		if task.Status == LyricTaskWaitingApproval || task.Status == LyricTaskQueued {
			if _, err := tx.ExecContext(ctx,
				`update lyric_generation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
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
	matches := (current == nil && task.BaseVersion == "") ||
		(current != nil && current.Version == task.BaseVersion && lyricOriginOf(current) != LyricOriginManual)
	if !matches {
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_task set status = ?, updated_at = ?, finished_at = ?, lease_until = ''
			 where id = ? and status = ?`,
			LyricTaskSuperseded, now, now, taskID, LyricTaskProcessing); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}
	l.TrackID = task.TrackID
	l.Origin = LyricOriginGenerated
	l.Source = LyricOriginGenerated
	if l.Model == "" {
		l.Model = task.Model
	}
	l.Version = ""
	l.ManualBy = ""
	l.ManualAt = ""
	stored, err := saveLyricTx(ctx, tx, l)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_generation_task set status = ?, result_version = ?, model = ?,
		   error_code = '', error_detail = '', lease_until = '', updated_at = ?, finished_at = ?
		 where id = ? and status = ?`,
		LyricTaskCompleted, stored.Version, l.Model, now, now, taskID, LyricTaskProcessing); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_generation_request set outcome = ? where task_id = ?`,
		"completed", taskID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// FailLyricGenerationTask records a technical failure. With retry=true the
// task returns to the queue after a short backoff; otherwise it is failed and
// linked requests are marked failed.
func (s *Store) FailLyricGenerationTask(ctx context.Context, taskID, code, detail string, retry bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	task, err := getGenerationTaskQ(ctx, tx, taskID)
	if err != nil {
		return err
	}
	now := Now()
	if task.Status != LyricTaskProcessing {
		if task.Status == LyricTaskFailed {
			if _, err := tx.ExecContext(ctx,
				`update lyric_generation_request set outcome = ? where task_id = ?`,
				"failed", taskID); err != nil {
				return err
			}
			return tx.Commit()
		}
		return nil
	}
	if retry {
		next := time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_task set status = ?, next_attempt_at = ?, lease_until = '',
			   error_code = ?, error_detail = ?, updated_at = ? where id = ? and status = ?`,
			LyricTaskQueued, next, code, detail, now, taskID, LyricTaskProcessing); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_task set status = ?, error_code = ?, error_detail = ?,
			   lease_until = '', updated_at = ?, finished_at = ? where id = ? and status = ?`,
			LyricTaskFailed, code, detail, now, now, taskID, LyricTaskProcessing); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`update lyric_generation_request set outcome = ? where task_id = ?`,
			"failed", taskID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const lyricIssueSelect = `select i.id, i.track_id, i.version, i.status, i.first_at, i.last_at,
	i.updated_at, coalesce(tr.title, ''), coalesce(nullif(tr.artist_credit,''), ar.name, '')
	from lyric_manual_issue i
	left join track tr on tr.id = i.track_id
	left join artist ar on ar.id = tr.artist_id`

func scanLyricIssue(row interface{ Scan(...any) error }) (LyricManualIssue, error) {
	var i LyricManualIssue
	err := row.Scan(&i.ID, &i.TrackID, &i.Version, &i.Status, &i.FirstAt, &i.LastAt,
		&i.UpdatedAt, &i.TrackTitle, &i.TrackArtist)
	return i, err
}

func fillIssueReporters(ctx context.Context, q rowsQuerier, issues []LyricManualIssue) error {
	if len(issues) == 0 {
		return nil
	}
	byID := make(map[string]*LyricManualIssue, len(issues))
	placeholders := make([]string, 0, len(issues))
	args := make([]any, 0, len(issues))
	for idx := range issues {
		byID[issues[idx].ID] = &issues[idx]
		placeholders = append(placeholders, "?")
		args = append(args, issues[idx].ID)
	}
	rows, err := q.QueryContext(ctx, `select r.issue_id, u.username
		from lyric_manual_report r
		left join user u on u.id = r.user_id
		where r.issue_id in (`+strings.Join(placeholders, ",")+`)
		order by r.issue_id, u.username`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	names := map[string][]string{}
	for rows.Next() {
		var issueID string
		var username sql.NullString
		if err := rows.Scan(&issueID, &username); err != nil {
			return err
		}
		if username.Valid && strings.TrimSpace(username.String) != "" {
			names[issueID] = append(names[issueID], username.String)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, list := range names {
		if issue, ok := byID[id]; ok {
			issue.Reporters = strings.Join(list, ", ")
			issue.ReportCount = len(list)
		}
	}
	return nil
}

// ManualIssue loads one manual-review issue with its reporters.
func (s *Store) ManualIssue(ctx context.Context, id string) (*LyricManualIssue, error) {
	issue, err := scanLyricIssue(s.db.QueryRowContext(ctx, lyricIssueSelect+` where i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	issues := []LyricManualIssue{issue}
	if err := fillIssueReporters(ctx, s.db, issues); err != nil {
		return nil, err
	}
	return &issues[0], nil
}

// ListLyricIssues lists manual-review issues newest first, optionally filtered
// by status.
func (s *Store) ListLyricIssues(ctx context.Context, status string, limit int) ([]LyricManualIssue, error) {
	if limit <= 0 {
		limit = 100
	}
	query := lyricIssueSelect
	args := []any{}
	if status != "" {
		query += ` where i.status = ?`
		args = append(args, status)
	}
	query += ` order by i.updated_at desc, i.first_at desc, i.id desc limit ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []LyricManualIssue
	for rows.Next() {
		issue, err := scanLyricIssue(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, issue)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if err := fillIssueReporters(ctx, s.db, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ResolveLyricIssue closes a manual-review issue as resolved or dismissed.
func (s *Store) ResolveLyricIssue(ctx context.Context, id, status string) error {
	if status != LyricIssueResolved && status != LyricIssueDismissed {
		return fmt.Errorf("invalid lyric issue status %q", status)
	}
	res, err := s.db.ExecContext(ctx,
		`update lyric_manual_issue set status = ?, updated_at = ? where id = ?`, status, Now(), id)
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

const lyricVersionColumns = `id, track_id, version, content, source, origin,
	translation_origin, synced, translated, model, manual_by, note, created_at`

func scanLyricVersion(row interface{ Scan(...any) error }) (LyricVersion, error) {
	var v LyricVersion
	var synced, translated int
	err := row.Scan(&v.ID, &v.TrackID, &v.Version, &v.Content, &v.Source, &v.Origin,
		&v.TranslationOrigin, &synced, &translated, &v.Model, &v.ManualBy, &v.Note, &v.CreatedAt)
	if err != nil {
		return LyricVersion{}, err
	}
	v.Synced = synced != 0
	v.Translated = translated != 0
	return v, nil
}

// LyricHistory lists archived lyric versions of a track, newest first.
func (s *Store) LyricHistory(ctx context.Context, trackID string, limit int) ([]LyricVersion, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricVersionColumns+` from lyric_version_history
		  where track_id = ? order by id desc limit ?`, trackID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LyricVersion, 0)
	for rows.Next() {
		v, err := scanLyricVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// LyricVersionByID loads one archived lyric version belonging to a track.
func (s *Store) LyricVersionByID(ctx context.Context, trackID string, id int64) (*LyricVersion, error) {
	v, err := scanLyricVersion(s.db.QueryRowContext(ctx,
		`select `+lyricVersionColumns+` from lyric_version_history
		  where track_id = ? and id = ?`, trackID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// SetLyricInstrumentalOverride persists an admin correction for the
// instrumental title heuristic.
func (s *Store) SetLyricInstrumentalOverride(ctx context.Context, trackID, decision, userID string) error {
	if decision != lyricInstrumentalDecisionNot && decision != lyricInstrumentalDecisionYes {
		return fmt.Errorf("invalid instrumental override %q", decision)
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `select exists(select 1 from track where id = ?)`, trackID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_instrumental_override (track_id, decision, updated_by, updated_at)
		 values (?, ?, ?, ?)
		 on conflict(track_id) do update set decision = excluded.decision,
		   updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		trackID, decision, userID, Now())
	return err
}

// InstrumentalOverride returns the stored override decision, or "" when none
// has been set.
func (s *Store) InstrumentalOverride(ctx context.Context, trackID string) (string, error) {
	var decision string
	err := s.db.QueryRowContext(ctx,
		`select decision from lyric_instrumental_override where track_id = ?`, trackID).Scan(&decision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return decision, err
}

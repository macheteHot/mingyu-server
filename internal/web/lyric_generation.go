package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/lyricgen"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// lyricGenerator is the high-precision model configuration surface used by the
// admin API. main injects *lyricgen.Service through SetLyricGenerator.
type lyricGenerator interface {
	PublicSettings(ctx context.Context) (lyricgen.Public, error)
	SaveWithProtocol(ctx context.Context, enabled bool, baseURL, model, apiKey, prompt string, clearKey bool, protocol string) error
	ListModels(ctx context.Context, baseURL, apiKey string, clearKey bool) ([]string, error)
}

// ---------------------------------------------------------------------------
// model configuration
// ---------------------------------------------------------------------------

func (s *Server) handleLyricModel(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.lyricGen == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "高精度歌词模型未接入"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		public, err := s.lyricGen.PublicSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read model settings"})
			return
		}
		writeJSON(w, http.StatusOK, public)

	case http.MethodPost:
		var body struct {
			Enabled  bool   `json:"enabled"`
			BaseURL  string `json:"baseUrl"`
			Model    string `json:"model"`
			APIKey   string `json:"apiKey"`
			ClearKey bool   `json:"clearKey"`
			Prompt   string `json:"prompt"`
			Protocol string `json:"protocol"`
		}
		if err := jsonDecode(w, r, 256<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.lyricGen.SaveWithProtocol(r.Context(), body.Enabled, strings.TrimSpace(body.BaseURL), strings.TrimSpace(body.Model), body.APIKey, body.Prompt, body.ClearKey, body.Protocol); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		public, err := s.lyricGen.PublicSettings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read model settings"})
			return
		}
		writeJSON(w, http.StatusOK, public)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
	}
}

func (s *Server) handleLyricModelList(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.lyricGen == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "高精度歌词模型未接入"})
		return
	}
	var body struct {
		BaseURL  string `json:"baseUrl"`
		APIKey   string `json:"apiKey"`
		ClearKey bool   `json:"clearKey"`
	}
	if err := jsonDecode(w, r, 16<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	ids, err := s.lyricGen.ListModels(r.Context(), body.BaseURL, body.APIKey, body.ClearKey)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": ids})
}

// ---------------------------------------------------------------------------
// high-precision generation queue
// ---------------------------------------------------------------------------

type lyricTaskView struct {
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
	Requesters       []string         `json:"requesters"`
}

// splitNames turns the store's joined requester/reporter list into the array
// shape the admin UI renders. It accepts JSON arrays as well as the common
// comma/dunhao separators.
func splitNames(raw string) []string {
	raw = strings.TrimSpace(raw)
	out := []string{}
	if raw == "" {
		return out
	}
	if strings.HasPrefix(raw, "[") {
		var arr []string
		if json.Unmarshal([]byte(raw), &arr) == nil {
			for _, name := range arr {
				if name = strings.TrimSpace(name); name != "" {
					out = append(out, name)
				}
			}
			return out
		}
	}
	for _, name := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == '\n' || r == ';' || r == '；'
	}) {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func toLyricTaskView(t store.LyricGenerationTask) lyricTaskView {
	return lyricTaskView{
		ID: t.ID, TrackID: t.TrackID, TrackTitle: t.TrackTitle, TrackArtist: t.TrackArtist,
		Status: t.Status, BaseVersion: t.BaseVersion, ResultVersion: t.ResultVersion,
		Model: t.Model, PromptVersion: t.PromptVersion, ErrorCode: t.ErrorCode,
		ErrorDetail: t.ErrorDetail, Preprocess: t.Preprocess, FallbackReason: t.FallbackReason,
		Stage: t.Stage, StageDetail: t.StageDetail, StageUpdatedAt: t.StageUpdatedAt,
		StageDurationsMs: t.StageDurationsMs, PromptTokens: t.PromptTokens,
		CompletionTokens: t.CompletionTokens, TotalTokens: t.TotalTokens,
		TranslationMs: t.TranslationMs,
		CreatedAt:     t.CreatedAt, UpdatedAt: t.UpdatedAt,
		StartedAt: t.StartedAt, FinishedAt: t.FinishedAt, NextAttemptAt: t.NextAttemptAt,
		LeaseUntil: t.LeaseUntil, Attempts: t.Attempts, RequesterCount: t.RequesterCount,
		Requesters: splitNames(t.Requesters),
	}
}

func lyricTaskCounts(tasks []store.LyricGenerationTask) map[string]int {
	counts := map[string]int{
		"waiting_approval": 0,
		"queued":           0,
		"processing":       0,
		"completed":        0,
		"failed":           0,
		"cancelled":        0,
	}
	for _, t := range tasks {
		counts[t.Status]++
	}
	return counts
}

func (s *Server) handleLyricQueue(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "all" {
		status = ""
	}
	tasks, err := s.store.ListLyricTasks(r.Context(), status, 1000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list lyric tasks"})
		return
	}
	all, err := s.store.ListLyricTasks(r.Context(), "", 1000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot count lyric tasks"})
		return
	}
	views := make([]lyricTaskView, 0, len(tasks))
	for _, t := range tasks {
		views = append(views, toLyricTaskView(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":  views,
		"counts": lyricTaskCounts(all),
	})
}

func (s *Server) handleLyricQueueDecision(w http.ResponseWriter, r *http.Request, approve bool) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TaskID string `json:"taskId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	taskID := strings.TrimSpace(body.TaskID)
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "taskId is required"})
		return
	}
	var err error
	if approve {
		err = s.store.ApproveLyricTask(r.Context(), taskID)
	} else {
		err = s.store.RejectLyricTask(r.Context(), taskID)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such task"})
			return
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not waiting") || strings.Contains(msg, "cannot be cancelled") {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update task"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLyricQueueDelete(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TaskID string `json:"taskId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	taskID := strings.TrimSpace(body.TaskID)
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "taskId is required"})
		return
	}
	if err := s.store.DeleteLyricTask(r.Context(), taskID); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such task"})
		case errors.Is(err, store.ErrLyricTaskProcessing):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot delete task"})
		}
		return
	}
	s.log.Info("lyric task deleted", "task", taskID, "actor", admin.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLyricQueueForce(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TrackID string `json:"trackId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	trackID := strings.TrimSpace(body.TrackID)
	if trackID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "trackId is required"})
		return
	}
	outcome, err := s.store.AdminQueueHighPrecision(r.Context(), admin.ID, trackID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
			return
		}
		msg := strings.ToLower(err.Error())
		if errors.Is(err, store.ErrManualLyric) || strings.Contains(msg, "manual") || strings.Contains(msg, "权威") || strings.Contains(msg, "authoritative") {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot queue high precision lyrics"})
		return
	}
	data, err := json.Marshal(outcome)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot encode outcome"})
		return
	}
	status := http.StatusOK
	var generic map[string]any
	if json.Unmarshal(data, &generic) == nil {
		for _, key := range []string{"status", "result", "outcome", "code"} {
			if v, ok := generic[key].(string); ok {
				lv := strings.ToLower(v)
				if strings.Contains(lv, "manual") || strings.Contains(lv, "rejected") || strings.Contains(lv, "conflict") {
					status = http.StatusConflict
					break
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

func (s *Server) handleLyricInstrumental(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TrackID  string `json:"trackId"`
		Decision string `json:"decision"`
		Apply    bool   `json:"apply"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	trackID := strings.TrimSpace(body.TrackID)
	decision := strings.TrimSpace(body.Decision)
	if trackID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "trackId is required"})
		return
	}
	switch decision {
	case "not_instrumental", "instrumental":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid decision"})
		return
	}
	if body.Apply {
		if s.lyrics == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "lyrics service unavailable"})
			return
		}
		if decision == "instrumental" {
			if err := s.lyrics.ApplyInstrumental(r.Context(), trackID, admin.ID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save instrumental lyrics: " + err.Error()})
				return
			}
		} else {
			stored, err := s.lyrics.Get(r.Context(), trackID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read lyrics"})
				return
			}
			if stored != nil && stored.Source == lyric.SourceInstrumental {
				if err := s.lyrics.Clear(r.Context(), trackID); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot clear instrumental lyrics"})
					return
				}
			}
		}
	}
	if err := s.store.SetLyricInstrumentalOverride(r.Context(), trackID, decision, admin.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save instrumental override"})
		return
	}
	s.log.Info("lyric instrumental override", "id", trackID, "decision", decision, "actor", admin.ID)
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// manual issues
// ---------------------------------------------------------------------------

type lyricIssueView struct {
	ID          string   `json:"id"`
	TrackID     string   `json:"trackId"`
	TrackTitle  string   `json:"trackTitle"`
	TrackArtist string   `json:"trackArtist"`
	Version     string   `json:"version"`
	Status      string   `json:"status"`
	FirstAt     string   `json:"firstAt"`
	LastAt      string   `json:"lastAt"`
	UpdatedAt   string   `json:"updatedAt"`
	ReportCount int      `json:"reportCount"`
	Reporters   []string `json:"reporters"`
}

func (s *Server) handleLyricIssues(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "all" {
		status = ""
	}
	issues, err := s.store.ListLyricIssues(r.Context(), status, 1000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list lyric issues"})
		return
	}
	views := make([]lyricIssueView, 0, len(issues))
	for _, it := range issues {
		views = append(views, lyricIssueView{
			ID: it.ID, TrackID: it.TrackID, TrackTitle: it.TrackTitle, TrackArtist: it.TrackArtist,
			Version: it.Version, Status: it.Status, FirstAt: it.FirstAt, LastAt: it.LastAt,
			UpdatedAt: it.UpdatedAt, ReportCount: it.ReportCount, Reporters: splitNames(it.Reporters),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": views})
}

func (s *Server) handleLyricIssueResolve(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		IssueID string `json:"issueId"`
		Status  string `json:"status"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	issueID := strings.TrimSpace(body.IssueID)
	status := strings.TrimSpace(body.Status)
	if issueID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "issueId is required"})
		return
	}
	switch status {
	case "resolved", "dismissed":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid status"})
		return
	}
	if err := s.store.ResolveLyricIssue(r.Context(), issueID, status); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such issue"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update issue"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// lyric history and manual upload
// ---------------------------------------------------------------------------

type lyricVersionView struct {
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

func toLyricVersionView(v store.LyricVersion) lyricVersionView {
	return lyricVersionView{
		ID: v.ID, TrackID: v.TrackID, Version: v.Version, Content: v.Content,
		Source: v.Source, Origin: v.Origin, TranslationOrigin: v.TranslationOrigin,
		Model: v.Model, ManualBy: v.ManualBy, Note: v.Note, CreatedAt: v.CreatedAt,
		Synced: v.Synced, Translated: v.Translated,
	}
}

func (s *Server) handleLyricHistory(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	trackID := strings.TrimSpace(r.URL.Query().Get("trackId"))
	if trackID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "trackId is required"})
		return
	}
	limit := queryInt(r, "limit", 100)
	if limit < 1 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	versions, err := s.store.LyricHistory(r.Context(), trackID, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list lyric history"})
		return
	}
	views := make([]lyricVersionView, 0, len(versions))
	for _, v := range versions {
		views = append(views, toLyricVersionView(v))
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": views})
}

func (s *Server) handleLyricHistoryRestore(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TrackID   string          `json:"trackId"`
		VersionID json.RawMessage `json:"versionId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	trackID := strings.TrimSpace(body.TrackID)
	versionID, ok := parseFlexibleID(body.VersionID)
	if trackID == "" || !ok || versionID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "trackId and versionId are required"})
		return
	}
	version, err := s.store.LyricVersionByID(r.Context(), trackID, versionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such lyric version"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read lyric version"})
		return
	}
	if version == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such lyric version"})
		return
	}
	if s.lyrics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "lyrics service unavailable"})
		return
	}
	if err := s.lyrics.ApplyManual(r.Context(), trackID, version.Content, admin.ID); err != nil {
		s.log.Warn("restore lyric version", "id", trackID, "versionId", versionID, "err", err)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot restore lyric version: " + err.Error()})
		return
	}
	s.log.Info("lyric version restored", "id", trackID, "versionId", versionID, "actor", admin.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLyricUpload(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TrackID string `json:"trackId"`
		Content string `json:"content"`
		Note    string `json:"note"`
	}
	if err := jsonDecode(w, r, 6<<20, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	trackID := strings.TrimSpace(body.TrackID)
	if trackID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing track id"})
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌词内容为空"})
		return
	}
	if s.lyrics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "lyrics service unavailable"})
		return
	}
	if err := s.lyrics.ApplyManual(r.Context(), trackID, content, admin.ID, body.Note); err != nil {
		s.log.Warn("upload manual lyrics", "id", trackID, "err", err)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save lyrics: " + err.Error()})
		return
	}
	version := ""
	if latest, err := s.lyrics.Get(r.Context(), trackID); err == nil && latest != nil {
		version = latest.Version
	}
	if version == "" {
		if versions, err := s.store.LyricHistory(r.Context(), trackID, 1); err == nil && len(versions) > 0 {
			version = versions[0].Version
		}
	}
	s.log.Info("manual lyrics uploaded", "id", trackID, "version", version, "actor", admin.ID)
	s.translateLyricAsync(trackID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": version})
}

// parseFlexibleID accepts either a JSON number or a numeric string, because
// the admin table passes its row key through as either shape.
func parseFlexibleID(raw json.RawMessage) (int64, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return 0, false
	}
	if strings.HasPrefix(text, `"`) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0, false
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return n, err == nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}

// ---------------------------------------------------------------------------
// per-language lyric translation queue
// ---------------------------------------------------------------------------

type translationTaskView struct {
	ID             string   `json:"id"`
	TrackID        string   `json:"trackId"`
	TrackTitle     string   `json:"trackTitle"`
	TrackArtist    string   `json:"trackArtist"`
	Lang           string   `json:"lang"`
	Status         string   `json:"status"`
	BaseVersion    string   `json:"baseVersion"`
	ResultVersion  string   `json:"resultVersion"`
	Model          string   `json:"model"`
	ErrorCode      string   `json:"errorCode"`
	ErrorDetail    string   `json:"errorDetail"`
	Attempts       int      `json:"attempts"`
	RequesterCount int      `json:"requesterCount"`
	Requesters     []string `json:"requesters"`
	ApprovedBy     string   `json:"approvedBy"`
	RejectedBy     string   `json:"rejectedBy"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	StartedAt      string   `json:"startedAt"`
	FinishedAt     string   `json:"finishedAt"`
	NextAttemptAt  string   `json:"nextAttemptAt"`
	LeaseUntil     string   `json:"leaseUntil"`
}

func toTranslationTaskView(t store.LyricTranslationTask) translationTaskView {
	return translationTaskView{
		ID: t.ID, TrackID: t.TrackID, TrackTitle: t.TrackTitle, TrackArtist: t.TrackArtist,
		Lang: t.Lang, Status: t.Status, BaseVersion: t.BaseVersion, ResultVersion: t.ResultVersion,
		Model: t.Model, ErrorCode: t.ErrorCode, ErrorDetail: t.ErrorDetail, Attempts: t.Attempts,
		RequesterCount: t.RequesterCount, Requesters: splitNames(t.Requesters),
		ApprovedBy: t.ApprovedBy, RejectedBy: t.RejectedBy,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, StartedAt: t.StartedAt,
		FinishedAt: t.FinishedAt, NextAttemptAt: t.NextAttemptAt, LeaseUntil: t.LeaseUntil,
	}
}

func translationTaskCounts(tasks []store.LyricTranslationTask) map[string]int {
	counts := map[string]int{
		"waiting_approval": 0,
		"queued":           0,
		"processing":       0,
		"completed":        0,
		"failed":           0,
		"cancelled":        0,
		"superseded":       0,
	}
	for _, t := range tasks {
		counts[t.Status]++
	}
	return counts
}

func (s *Server) handleLyricTranslationQueue(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "all" {
		status = ""
	}
	tasks, err := s.store.ListLyricTranslationTasks(r.Context(), status, 1000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list translation tasks"})
		return
	}
	all, err := s.store.ListLyricTranslationTasks(r.Context(), "", 1000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot count translation tasks"})
		return
	}
	views := make([]translationTaskView, 0, len(tasks))
	for _, t := range tasks {
		views = append(views, toTranslationTaskView(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":  views,
		"counts": translationTaskCounts(all),
	})
}

func (s *Server) handleLyricTranslationQueueDecision(w http.ResponseWriter, r *http.Request, approve bool) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TaskID string `json:"taskId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	taskID := strings.TrimSpace(body.TaskID)
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "taskId is required"})
		return
	}
	var err error
	if approve {
		err = s.store.ApproveLyricTranslationTask(r.Context(), taskID, admin.ID)
	} else {
		err = s.store.RejectLyricTranslationTask(r.Context(), taskID, admin.ID)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such task"})
			return
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not waiting") || strings.Contains(msg, "cannot be cancelled") {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update translation task"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLyricTranslationQueueDelete(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TaskID string `json:"taskId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	taskID := strings.TrimSpace(body.TaskID)
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "taskId is required"})
		return
	}
	if err := s.store.DeleteLyricTranslationTask(r.Context(), taskID); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such task"})
		case errors.Is(err, store.ErrLyricTaskProcessing):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot delete translation task"})
		}
		return
	}
	s.log.Info("translation task deleted", "task", taskID, "actor", admin.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLyricTranslationQueueForce(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TrackID string `json:"trackId"`
		Lang    string `json:"lang"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	trackID := strings.TrimSpace(body.TrackID)
	lang := lyric.NormalizeLanguage(body.Lang)
	if trackID == "" || lang == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "trackId and a supported lang are required"})
		return
	}
	outcome, err := s.store.AdminQueueTranslation(r.Context(), admin.ID, trackID, lang, "")
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "source lyric") {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot queue translation"})
		return
	}
	writeJSON(w, http.StatusOK, outcome)
}

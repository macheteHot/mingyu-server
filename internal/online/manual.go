package online

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
)

// CleanCandidate is one row of the manual cleanup page.
type CleanCandidate struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Source   string `json:"source"`
	URL      string `json:"url"`
	Suffix   string `json:"suffix"`
	Duration int    `json:"duration"`
	Year     int    `json:"year"`
	Locked   bool   `json:"locked"`
	Cleaned  bool   `json:"cleaned"`
}

// CleanList is the paginated answer for the cleanup page.
type CleanList struct {
	Items   []CleanCandidate `json:"items"`
	Total   int              `json:"total"`
	Page    int              `json:"page"`
	PerPage int              `json:"perPage"`
}

// CleanCandidates lists downloaded tracks with their cleanup state.
func (s *Service) CleanCandidates(ctx context.Context, query, status string, page, perPage int) (CleanList, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 || perPage > 100 {
		perPage = 30
	}
	tracks, total, err := s.store.CleanupTracks(ctx, cachePrefix, query, status, perPage, (page-1)*perPage)
	if err != nil {
		return CleanList{}, err
	}
	keys := make([]string, 0, len(tracks))
	for _, t := range tracks {
		keys = append(keys, cachePrefix+t.OriginType+":"+t.OriginID)
	}
	cached, err := s.store.AICacheKeys(ctx, keys)
	if err != nil {
		return CleanList{}, err
	}
	items := make([]CleanCandidate, 0, len(tracks))
	for _, t := range tracks {
		items = append(items, CleanCandidate{
			ID:       t.ID,
			Title:    t.Title,
			Artist:   t.ArtistName,
			Album:    t.AlbumName,
			Source:   t.OriginType,
			URL:      s.PageURL(t.OriginType, t.OriginID),
			Suffix:   t.Suffix,
			Duration: int(t.Duration + 0.5),
			Year:     t.Year,
			Locked:   t.Locked,
			Cleaned:  cached[cachePrefix+t.OriginType+":"+t.OriginID],
		})
	}
	return CleanList{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// CleanHints lets an admin force-clean supply authoritative metadata fields
// when the current library tags are wrong or incomplete. Empty fields keep the
// track's existing values/model result.
type CleanHints struct {
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	Year   int    `json:"year,omitempty"`
}

// CleanOne force-cleans one track from the admin page. A manual click may
// overwrite a locked track, so force bypasses the lock that only protects the
// background job.
func (s *Service) CleanOne(ctx context.Context, id string) (ai.Result, error) {
	return s.CleanOneWithHints(ctx, id, CleanHints{})
}

// CleanOneWithHints force-cleans one track with optional title/artist/album/year
// overrides supplied by the admin API.
func (s *Service) CleanOneWithHints(ctx context.Context, id string, hints CleanHints) (ai.Result, error) {
	if s.ai == nil || !s.ai.Enabled(ctx) {
		return ai.Result{}, errors.New("模型未启用")
	}
	s.cleanMu.Lock()
	if s.cleanRunning {
		s.cleanMu.Unlock()
		return ai.Result{}, errors.New("刮削正在进行,请稍后")
	}
	s.cleanRunning = true
	s.cleanTotal = 1
	s.cleanDone = 0
	s.cleanMu.Unlock()

	res, err := s.cleanOne(ctx, id, hints)

	s.cleanMu.Lock()
	s.cleanRunning = false
	s.cleanDone = 1
	s.lastCleanAt = time.Now()
	if err != nil {
		s.lastCleanError = err.Error()
		s.lastCleanCount = 0
	} else {
		s.lastCleanError = ""
		s.lastCleanCount = 1
	}
	done := s.onCleanDone
	s.cleanMu.Unlock()
	if err == nil && done != nil {
		done()
	}
	return res, err
}

func (s *Service) cleanOne(ctx context.Context, id string, hints CleanHints) (ai.Result, error) {
	track, err := s.store.Track(ctx, id)
	if err != nil {
		return ai.Result{}, errors.New("曲目不存在")
	}
	t := *track

	note := t.Note
	if strings.TrimSpace(note) == "" {
		note = fmt.Sprintf("原始标题: %s\n原始艺人: %s", t.Title, t.ArtistName)
		if err := s.store.SetTrackNoteIfEmpty(ctx, t.ID, clampRunes(note, 2000)); err != nil {
			s.log.Warn("clean: save note", "id", t.ID, "err", err)
		}
	}

	if fresh, err := s.reindex(ctx, t); err == nil {
		t = fresh
	} else {
		s.log.Warn("clean: reindex before model", "id", t.ID, "err", err)
	}

	title, artist := strings.TrimSpace(hints.Title), strings.TrimSpace(hints.Artist)
	inputTitle, inputArtist := t.Title, t.ArtistName
	if title != "" {
		inputTitle = title
	}
	if artist != "" {
		inputArtist = artist
	}
	results, err := s.ai.CleanBatch(ctx, []ai.BatchItem{{
		ID:            t.ID,
		Source:        t.OriginType,
		Title:         inputTitle,
		Artist:        inputArtist,
		OriginalTitle: noteField(note, "原始标题"),
		Uploader:      noteField(note, "原始艺人"),
		Description:   clampRunes(noteField(note, "原始简介"), 800),
		Duration:      int(t.Duration + 0.5),
	}})
	if err != nil {
		return ai.Result{}, err
	}
	for _, r := range results {
		if r.ID == t.ID {
			r = applyCleanHints(r, hints)
			return s.applyClean(ctx, t, r, true)
		}
	}
	return ai.Result{}, errors.New("模型没有返回这首曲目的结果")
}

// applyCleanHints overlays admin-provided fields on the model result. Only
// non-empty hints replace the model output, so callers can supply just the
// fields they know are correct.
func applyCleanHints(r ai.BatchResult, hints CleanHints) ai.BatchResult {
	if v := strings.TrimSpace(hints.Title); v != "" {
		r.Title = v
	}
	if v := strings.TrimSpace(hints.Artist); v != "" {
		r.Artist = v
	}
	if v := strings.TrimSpace(hints.Album); v != "" {
		r.Album = v
	}
	if hints.Year > 0 {
		r.Year = hints.Year
	}
	return r
}

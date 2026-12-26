package online

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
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

// CleanQuery is the search/filter form of the cleanup page. Query is free text;
// the remaining fields are explicit field filters.
type CleanQuery struct {
	Query       string
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Sources     []string
	Genre       string
	Year        int
	Status      string
}

// CleanCandidates lists downloaded tracks with their cleanup state.
func (s *Service) CleanCandidates(ctx context.Context, q CleanQuery, page, perPage int) (CleanList, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 || perPage > 100 {
		perPage = 30
	}
	tracks, total, err := s.store.CleanupTracks(ctx, cachePrefix, store.CleanupFilter{
		Query: q.Query, Title: q.Title, Artist: q.Artist, Album: q.Album,
		AlbumArtist: q.AlbumArtist, Sources: q.Sources, Genre: q.Genre,
		Year: q.Year, Status: q.Status,
	}, perPage, (page-1)*perPage)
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

// CleanResult is the metadata shown in the force-clean preview and written to
// the track after confirmation.
type CleanResult struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Year   int    `json:"year"`
}

// CleanMetadataCandidate is one metadata.search result shown in the preview.
type CleanMetadataCandidate struct {
	Source      string `json:"source"`
	SourceLabel string `json:"sourceLabel"`
	ID          string `json:"id,omitempty"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	AlbumArtist string `json:"albumArtist,omitempty"`
	Year        int    `json:"year"`
	TrackNumber int    `json:"trackNumber,omitempty"`
	DiscNumber  int    `json:"discNumber,omitempty"`
	Duration    int    `json:"duration,omitempty"`
	Genre       string `json:"genre,omitempty"`
	Label       string `json:"label,omitempty"`
	ISRC        string `json:"isrc,omitempty"`
	UPC         string `json:"upc,omitempty"`
	Language    string `json:"language,omitempty"`
	PageURL     string `json:"pageUrl,omitempty"`
	CoverURL    string `json:"coverUrl,omitempty"`
	Lyrics      string `json:"lyrics,omitempty"`
}

// CleanPreview is returned by PreviewClean before any file is modified. The
// admin either confirms the model result (selection -1) or picks one of the
// returned metadata candidates.
type CleanPreview struct {
	Token      string                   `json:"token"`
	TrackID    string                   `json:"trackId"`
	Model      CleanResult              `json:"model"`
	Candidates []CleanMetadataCandidate `json:"candidates"`
}

type pendingCleanPreview struct {
	trackID    string
	model      ai.BatchResult
	candidates []CleanMetadataCandidate
	expires    time.Time
}

type cleanMetadataChoice struct {
	result   plugin.MetadataResult
	sourceID string
}

const cleanPreviewTTL = 10 * time.Minute

var errCleanPreviewExpired = errors.New("预览已过期，请重新预览")

func (s *Service) storePreview(p pendingCleanPreview) (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)

	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if s.previews == nil {
		s.previews = map[string]pendingCleanPreview{}
	}
	now := time.Now()
	for k, v := range s.previews {
		if now.After(v.expires) {
			delete(s.previews, k)
		}
	}
	if len(s.previews) >= 200 {
		var oldestKey string
		var oldest time.Time
		for k, v := range s.previews {
			if oldestKey == "" || v.expires.Before(oldest) {
				oldestKey, oldest = k, v.expires
			}
		}
		delete(s.previews, oldestKey)
	}
	s.previews[token] = p
	return token, nil
}

func (s *Service) takePreview(token string) (pendingCleanPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return pendingCleanPreview{}, errors.New("请先预览刮削结果")
	}
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	p, ok := s.previews[token]
	if !ok {
		return pendingCleanPreview{}, errCleanPreviewExpired
	}
	delete(s.previews, token)
	if time.Now().After(p.expires) {
		return pendingCleanPreview{}, errCleanPreviewExpired
	}
	return p, nil
}

// PreviewClean runs the model cleanup and metadata search for one track
// without writing anything. The returned token must be passed back to
// ApplyCleanPreview with the chosen candidate.
func (s *Service) PreviewClean(ctx context.Context, id string, hints CleanHints) (CleanPreview, error) {
	if s.ai == nil || !s.ai.Enabled(ctx) {
		return CleanPreview{}, errors.New("模型未启用")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return CleanPreview{}, errors.New("曲目不存在")
	}
	s.cleanMu.Lock()
	running := s.cleanRunning
	s.cleanMu.Unlock()
	if running {
		return CleanPreview{}, errors.New("刮削正在进行,请稍后")
	}
	track, err := s.store.Track(ctx, id)
	if err != nil || track.FilePath == "" {
		return CleanPreview{}, errors.New("曲目不存在")
	}
	t := *track

	note := t.Note
	if strings.TrimSpace(note) == "" {
		note = fmt.Sprintf("原始标题: %s\n原始艺人: %s", t.Title, t.ArtistName)
	}
	if fresh, err := s.reindex(ctx, t); err == nil {
		t = fresh
	} else {
		s.log.Warn("clean preview: reindex before model", "id", t.ID, "err", err)
	}

	inputTitle, inputArtist := t.Title, t.ArtistName
	if v := strings.TrimSpace(hints.Title); v != "" {
		inputTitle = v
	}
	if v := strings.TrimSpace(hints.Artist); v != "" {
		inputArtist = v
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
		return CleanPreview{}, err
	}
	model := ai.BatchResult{}
	found := false
	for _, r := range results {
		if r.ID == t.ID {
			model = applyCleanHints(r, hints)
			found = true
			break
		}
	}
	if !found {
		return CleanPreview{}, errors.New("模型没有返回这首曲目的结果")
	}

	title := clampRunes(strings.TrimSpace(model.Title), 200)
	if title == "" {
		return CleanPreview{}, errors.New("模型没有返回有效歌名")
	}
	artist := clampRunes(strings.TrimSpace(model.Artist), 200)
	if artist == "" {
		artist = t.ArtistName
	} else if existing, ok := s.store.ArtistNameLike(ctx, artist); ok {
		artist = existing
	}
	album := clampRunes(strings.TrimSpace(model.Album), 200)
	year := model.Year
	if year < 0 || year > 2100 {
		year = 0
	}
	model.ID = t.ID
	model.Title, model.Artist, model.Album, model.Year = title, artist, album, year

	candidates := s.metadataCandidates(ctx, t, artist, title, album)
	if candidates == nil {
		candidates = []CleanMetadataCandidate{}
	}
	token, err := s.storePreview(pendingCleanPreview{
		trackID:    t.ID,
		model:      model,
		candidates: candidates,
		expires:    time.Now().Add(cleanPreviewTTL),
	})
	if err != nil {
		return CleanPreview{}, err
	}
	return CleanPreview{
		Token:      token,
		TrackID:    t.ID,
		Model:      CleanResult{Title: title, Artist: artist, Album: album, Year: year},
		Candidates: candidates,
	}, nil
}

// selectCleanPreviewResult merges the previewed model output with the chosen
// metadata candidate. selection -1 means use the model result only.
func selectCleanPreviewResult(p pendingCleanPreview, selection int) (ai.BatchResult, *cleanMetadataChoice, error) {
	if selection < -1 || selection >= len(p.candidates) {
		return ai.BatchResult{}, nil, errors.New("无效的刮削结果，请重新预览")
	}
	r := p.model
	r.ID = p.trackID
	if selection == -1 {
		return r, &cleanMetadataChoice{}, nil
	}
	c := p.candidates[selection]
	if v := strings.TrimSpace(c.Title); v != "" {
		r.Title = v
	}
	if v := strings.TrimSpace(c.Artist); v != "" {
		r.Artist = v
	}
	if v := strings.TrimSpace(c.Album); v != "" {
		r.Album = v
	}
	if c.Year > 0 {
		r.Year = c.Year
	}
	return r, &cleanMetadataChoice{
		sourceID: c.Source,
		result: plugin.MetadataResult{
			ID:          c.ID,
			Title:       c.Title,
			Artist:      c.Artist,
			Album:       c.Album,
			AlbumArtist: c.AlbumArtist,
			Year:        c.Year,
			TrackNumber: c.TrackNumber,
			DiscNumber:  c.DiscNumber,
			Duration:    c.Duration,
			Genre:       c.Genre,
			Label:       c.Label,
			ISRC:        c.ISRC,
			UPC:         c.UPC,
			Language:    c.Language,
			PageURL:     c.PageURL,
			CoverURL:    c.CoverURL,
			Lyrics:      c.Lyrics,
		},
	}, nil
}

// ApplyCleanPreview confirms a preview produced by PreviewClean. selection -1
// applies only the model result; otherwise it picks one metadata candidate.
func (s *Service) ApplyCleanPreview(ctx context.Context, id, token string, selection int) (ai.Result, error) {
	id = strings.TrimSpace(id)
	s.cleanMu.Lock()
	if s.cleanRunning {
		s.cleanMu.Unlock()
		return ai.Result{}, errors.New("刮削正在进行,请稍后")
	}
	s.cleanRunning = true
	s.cleanMu.Unlock()
	abort := func() {
		s.cleanMu.Lock()
		s.cleanRunning = false
		s.cleanMu.Unlock()
	}
	p, err := s.takePreview(token)
	if err != nil {
		abort()
		return ai.Result{}, err
	}
	if p.trackID != id {
		abort()
		return ai.Result{}, errors.New("预览与曲目不匹配，请重新预览")
	}
	r, choice, err := selectCleanPreviewResult(p, selection)
	if err != nil {
		abort()
		return ai.Result{}, err
	}
	s.cleanMu.Lock()
	s.cleanTotal = 1
	s.cleanDone = 0
	s.cleanMu.Unlock()

	res, err := s.applyCleanPreview(ctx, p.trackID, r, choice)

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

func (s *Service) applyCleanPreview(ctx context.Context, id string, r ai.BatchResult, choice *cleanMetadataChoice) (ai.Result, error) {
	track, err := s.store.Track(ctx, id)
	if err != nil || track.FilePath == "" {
		return ai.Result{}, errors.New("曲目不存在")
	}
	t := *track
	if strings.TrimSpace(t.Note) == "" {
		note := fmt.Sprintf("原始标题: %s\n原始艺人: %s", t.Title, t.ArtistName)
		if err := s.store.SetTrackNoteIfEmpty(ctx, t.ID, clampRunes(note, 2000)); err != nil {
			s.log.Warn("clean: save note", "id", t.ID, "err", err)
		}
	}
	if fresh, err := s.reindex(ctx, t); err == nil {
		t = fresh
	} else {
		s.log.Warn("clean: reindex before tags", "id", t.ID, "err", err)
	}
	return s.applyClean(ctx, t, r, true, choice)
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

package online

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func cleanCacheKey(t store.Track) string {
	if t.OriginType != "" || t.OriginID != "" {
		return cachePrefix + t.OriginType + ":" + t.OriginID
	}
	return cachePrefix + "track:" + t.ID
}

// CleanStatus is what the admin page shows about the cleanup job.
type CleanStatus struct {
	Pending     int    `json:"pending"`
	NewPending  int    `json:"newPending"`
	Backlog     int    `json:"backlog"`
	AutoNew     bool   `json:"autoNew"`
	BacklogMode string `json:"backlogMode"`
	Running     bool   `json:"running"`
	Total       int    `json:"total"`
	Done        int    `json:"done"`
	LastRun     string `json:"lastRun,omitempty"`
	LastCount   int    `json:"lastCount"`
	LastError   string `json:"lastError,omitempty"`
}

func (s *Service) CleanStatus(ctx context.Context) CleanStatus {
	s.cleanMu.Lock()
	st := CleanStatus{
		Running:   s.cleanRunning,
		Total:     s.cleanTotal,
		Done:      s.cleanDone,
		LastCount: s.lastCleanCount,
		LastError: s.lastCleanError,
	}
	if !s.lastCleanAt.IsZero() {
		st.LastRun = s.lastCleanAt.UTC().Format(time.RFC3339)
	}
	s.cleanMu.Unlock()

	if n, err := s.store.CleanupQueueCount(ctx); err == nil {
		st.Pending = n
		st.NewPending = n
	} else if n, err := s.store.CountUncleaned(ctx, cachePrefix); err == nil {
		st.Pending = n
		st.NewPending = n
	}
	st.Backlog = 0
	if settings, err := s.CleanSettings(ctx); err == nil {
		st.AutoNew = settings.AutoNew
		st.BacklogMode = settings.BacklogMode
	}
	return st
}

// SetCleanDone registers a callback that runs after a cleanup job that wrote at
// least one track. main wires it to the download-only organizer so a cleaned
// download leaves the staging directory on its own.
func (s *Service) SetCleanDone(fn func()) {
	s.cleanMu.Lock()
	s.onCleanDone = fn
	s.cleanMu.Unlock()
}

// StartClean launches the scheduled cleanup (at most 200 pending tracks) in
// the background. Returns false when one is already running.
func (s *Service) StartClean() bool {
	return s.startCleanJob(s.CleanPending)
}

// StartCleanAll promotes all visible pending tracks to the interactive queue
// lane. The queue worker drains them in the background.
func (s *Service) StartCleanAll() bool {
	if s == nil || s.store == nil {
		return false
	}
	ctx := context.Background()
	if err := s.store.PromoteCleanupQueue(ctx, cleanPriorityInteractive); err != nil {
		return false
	}
	n, _ := s.store.CleanupQueueCount(ctx)
	s.NotifyCleanNow()
	return n > 0
}

// StartCleanIDs queues an explicit selection at interactive priority.
func (s *Service) StartCleanIDs(ids []string) bool {
	if s == nil || s.store == nil {
		return false
	}
	ctx := context.Background()
	queued := false
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if err := s.store.EnqueueCleanupTrack(ctx, id, cleanPriorityInteractive); err == nil {
			queued = true
		}
	}
	if queued {
		s.NotifyCleanNow()
	}
	return queued
}

func (s *Service) startCleanJob(run func(context.Context) (int, error)) bool {
	if !s.beginClean() {
		return false
	}
	go func() {
		count, err := run(context.Background())
		done := s.finishClean(count, err)
		if count > 0 && done != nil {
			done()
		}
	}()
	return true
}

func (s *Service) beginClean() bool {
	s.cleanMu.Lock()
	defer s.cleanMu.Unlock()
	if s.cleanRunning {
		return false
	}
	s.cleanRunning = true
	s.cleanTotal = 0
	s.cleanDone = 0
	s.lastCleanError = ""
	return true
}

func (s *Service) finishClean(count int, err error) func() {
	s.cleanMu.Lock()
	defer s.cleanMu.Unlock()
	s.cleanRunning = false
	s.lastCleanAt = time.Now()
	s.lastCleanCount = count
	if err != nil {
		s.lastCleanError = err.Error()
	}
	return s.onCleanDone
}

// PrepareDownloads lets the organizer finish the staging pass. Metadata
// cleanup is handled asynchronously by the persistent queue; the organizer is
// invoked again by the clean-done hook when the queue locks the track.
func (s *Service) PrepareDownloads(ctx context.Context, tracks []store.Track, organize func() error) (err error) {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if organize != nil {
		return organize()
	}
	return nil
}

// DownloadActive excludes a track while its downloader still owns the path.
func (s *Service) DownloadActive(t store.Track) bool {
	src := s.SourceByName(t.OriginType)
	if src == nil {
		return false
	}
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	return s.jobs[src.Def().Prefix+":"+t.OriginID] != nil
}

func (s *Service) setCleanTotal(n int) {
	s.cleanMu.Lock()
	s.cleanTotal = n
	s.cleanDone = 0
	s.cleanMu.Unlock()
}

func (s *Service) addCleanDone(n int) {
	s.cleanMu.Lock()
	s.cleanDone += n
	s.cleanMu.Unlock()
}

// cleanAll loops over the pending queue until it is empty. A pass that cleans
// nothing stops the loop so a failing model cannot spin forever.
func (s *Service) cleanAll(ctx context.Context) (int, error) {
	if s.ai == nil || !s.ai.Enabled(ctx) {
		return 0, errors.New("模型未启用")
	}
	if n, err := s.store.CountUncleaned(ctx, cachePrefix); err == nil {
		s.setCleanTotal(n)
	}
	total := 0
	for {
		tracks, err := s.store.UncleanedTracks(ctx, cachePrefix, 200)
		if err != nil {
			return total, err
		}
		if len(tracks) == 0 {
			return total, nil
		}
		cleaned := s.cleanTracks(ctx, tracks, false)
		total += cleaned
		if cleaned == 0 {
			return total, nil
		}
	}
}

// cleanIDs loads an explicit selection and cleans it. The list is capped so a
// single request cannot queue an unbounded job.
func (s *Service) cleanIDs(ctx context.Context, ids []string) (int, error) {
	if s.ai == nil || !s.ai.Enabled(ctx) {
		return 0, errors.New("模型未启用")
	}
	const maxIDs = 500
	seen := map[string]bool{}
	tracks := make([]store.Track, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		track, err := s.store.Track(ctx, id)
		if err != nil || track.FilePath == "" {
			continue
		}
		tracks = append(tracks, *track)
		if len(tracks) >= maxIDs {
			break
		}
	}
	s.setCleanTotal(len(tracks))
	return s.cleanTracks(ctx, tracks, true), nil
}

// CleanPending updates up to 200 pending catalog entries in batches.
func (s *Service) CleanPending(ctx context.Context) (int, error) {
	if s.ai == nil || !s.ai.Enabled(ctx) {
		return 0, errors.New("模型未启用")
	}

	tracks, err := s.store.UncleanedTracks(ctx, cachePrefix, 200)
	if err != nil {
		return 0, err
	}
	s.setCleanTotal(len(tracks))
	cleaned := s.cleanTracks(ctx, tracks, false)
	s.log.Info("cleanup finished", "pending", len(tracks), "cleaned", cleaned)
	return cleaned, nil
}

// cleanTracks asks the model for batches of tracks and writes the accepted
// results. force lets a manual selection overwrite locked tracks.
func (s *Service) cleanTracks(ctx context.Context, tracks []store.Track, force bool) int {
	batchSize := defaultCleanBatchSize
	if settings, err := s.CleanSettings(ctx); err == nil {
		batchSize = settings.BatchSize
	}
	cleaned := s.writeCleanTracks(ctx, tracks, force, batchSize)
	if cleaned > 0 {
		s.scanner.Start(context.WithoutCancel(ctx))
	}
	return cleaned
}

func (s *Service) writeCleanTracks(ctx context.Context, tracks []store.Track, force bool, batchSize int) int {
	batchSize = normalizeCleanBatchSize(batchSize)
	cleaned := 0
	for start := 0; start < len(tracks); start += batchSize {
		if ctx.Err() != nil {
			break
		}
		end := start + batchSize
		if end > len(tracks) {
			end = len(tracks)
		}
		batch := tracks[start:end]

		items := make([]ai.BatchItem, 0, len(batch))
		byID := make(map[string]store.Track, len(batch))
		for _, t := range batch {
			// Keep the messy original metadata as a note before cleaning.
			if strings.TrimSpace(t.Note) == "" {
				note := fmt.Sprintf("原始标题: %s\n原始艺人: %s", t.Title, t.ArtistName)
				if err := s.store.SetTrackNoteIfEmpty(ctx, t.ID, clampRunes(note, 2000)); err == nil {
					t.Note = note
				}
			}
			note := t.Note
			byID[t.ID] = t
			items = append(items, ai.BatchItem{
				ID:            t.ID,
				Source:        t.OriginType,
				Title:         t.Title,
				Artist:        t.ArtistName,
				OriginalTitle: noteField(note, "原始标题"),
				Uploader:      noteField(note, "原始艺人"),
				Description:   clampRunes(noteField(note, "原始简介"), 800),
				Duration:      int(t.Duration + 0.5),
			})
		}

		results, err := s.ai.CleanBatch(ctx, items)
		if err != nil {
			s.log.Warn("clean batch failed", "size", len(batch), "err", err)
			s.addCleanDone(len(batch))
			continue
		}

		for _, r := range results {
			// Validation: only ids we sent, and only fields we control.
			t, ok := byID[r.ID]
			if !ok {
				s.log.Warn("clean: unknown id in model output", "id", r.ID)
				continue
			}
			if _, err := s.applyClean(ctx, t, r, force, nil); err != nil {
				s.log.Warn("clean failed", "id", t.ID, "err", err)
				continue
			}
			cleaned++
		}
		s.addCleanDone(len(batch))
	}

	return cleaned
}

// applyClean writes validated model output into one file and caches it. force
// lets a manual cleanup overwrite a locked track. selected nil means the normal
// automatic metadata lookup; non-nil uses the exact preview candidate (or none
// when its fields are empty) so a confirmed preview applies what was shown.
func (s *Service) applyClean(ctx context.Context, t store.Track, r ai.BatchResult, force bool, selected *cleanMetadataChoice) (ai.Result, error) {
	if t.Locked && !force {
		return ai.Result{}, nil
	}
	title := clampRunes(strings.TrimSpace(r.Title), 200)
	if title == "" {
		return ai.Result{}, errors.New("empty title")
	}
	album := clampRunes(strings.TrimSpace(r.Album), 200)
	year := r.Year
	if year < 0 || year > 2100 {
		year = 0
	}

	artist := clampRunes(strings.TrimSpace(r.Artist), 200)
	if artist == "" {
		artist = t.ArtistName
	} else if existing, ok := s.store.ArtistNameLike(ctx, artist); ok {
		// Reuse an existing spelling so the library does not split one artist
		// into several names.
		artist = existing
	}

	coverURL, coverSource := "", ""
	var selectedMD *plugin.MetadataResult
	if selected != nil {
		md := selected.result
		selectedMD = &md
		if album == "" && strings.TrimSpace(md.Album) != "" {
			album = clampRunes(strings.TrimSpace(md.Album), 200)
		}
		if year == 0 && md.Year > 0 {
			year = md.Year
		}
		coverURL, coverSource = strings.TrimSpace(md.CoverURL), selected.sourceID
	} else if md, sourceID, ok := s.metadataLookup(ctx, t, artist, title, album); ok {
		selectedMD = &md
		if album == "" && strings.TrimSpace(md.Album) != "" {
			album = clampRunes(strings.TrimSpace(md.Album), 200)
		}
		if year == 0 && md.Year > 0 {
			year = md.Year
		}
		coverURL, coverSource = md.CoverURL, sourceID
	}
	m := store.TrackMetadata{Title: title, Artist: artist, Album: album, Year: year}
	if md := selectedMD; md != nil {
		clean := func(v string) string { return clampRunes(strings.TrimSpace(v), 300) }
		m.AlbumArtist, m.Genre = clean(md.AlbumArtist), clean(md.Genre)
		m.TrackNo, m.DiscNo = md.TrackNumber, md.DiscNumber
		m.Label, m.ISRC, m.UPC, m.Language = clean(md.Label), clean(md.ISRC), clean(md.UPC), clean(md.Language)
	}
	albumID, err := s.store.SaveTrackMetadata(ctx, t.ID, m, true, force)
	if err != nil {
		return ai.Result{}, err
	}
	out := ai.Result{Artist: artist, Title: title, Album: album, Year: year}
	b, err := json.Marshal(out)
	if err != nil {
		return ai.Result{}, err
	}
	if err := s.store.SetAICache(ctx, cleanCacheKey(t), string(b)); err != nil {
		return ai.Result{}, err
	}
	if coverURL != "" && albumID != "" {
		s.saveMetadataCover(ctx, coverSource, albumID, coverURL)
	}
	if s.lyrics != nil {
		_ = s.lyrics.Enqueue(ctx, t.ID)
	}
	s.NotifyArtistCovers()
	s.NotifyAlbumCovers()
	return out, nil
}

// noteField returns the value of a "label: value" line in a track note. The
// downloader writes 原始标题 / 原始艺人 / 原始简介 / 来源 there, and the
// metadata cleaner feeds the first three back to the model.
func noteField(note, label string) string {
	for _, line := range strings.Split(note, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), label+":"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func clampRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

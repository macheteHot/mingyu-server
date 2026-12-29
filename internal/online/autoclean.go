package online

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	cleanAutoNewSetting   = "clean.autoNew"
	cleanBatchSizeSetting = "clean.batchSize"
	BacklogModeManual     = "manual"

	minCleanBatchSize     = 8
	maxCleanBatchSize     = 100
	defaultCleanBatchSize = 20

	// Queue priority aliases kept close to the worker so the lane policy is clear.
	cleanPriorityPlaying     = store.CleanupPriorityPlaying
	cleanPriorityInteractive = store.CleanupPriorityInteractive
	cleanPriorityBackground  = store.CleanupPriorityBackground
)

// CleanSettings controls whether the automatic metadata queue is consumed and
// how many tracks each batch sends to the model.
type CleanSettings struct {
	AutoNew     bool   `json:"autoNew"`
	BacklogMode string `json:"backlogMode"`
	BatchSize   int    `json:"batchSize"`
}

func normalizeCleanBatchSize(n int) int {
	if n <= 0 {
		return defaultCleanBatchSize
	}
	if n < minCleanBatchSize {
		return minCleanBatchSize
	}
	if n > maxCleanBatchSize {
		return maxCleanBatchSize
	}
	return n
}

// CleanSettings returns the saved queue worker settings with safe defaults.
func (s *Service) CleanSettings(ctx context.Context) (CleanSettings, error) {
	out := CleanSettings{AutoNew: true, BacklogMode: BacklogModeManual, BatchSize: defaultCleanBatchSize}
	if s == nil || s.store == nil {
		return out, nil
	}
	if raw, ok, err := s.store.Setting(ctx, cleanAutoNewSetting); err != nil {
		return out, err
	} else if ok {
		out.AutoNew = raw != "0" && raw != "false"
	}
	if raw, ok, err := s.store.Setting(ctx, cleanBatchSizeSetting); err != nil {
		return out, err
	} else if ok {
		if n, convErr := strconv.Atoi(strings.TrimSpace(raw)); convErr == nil {
			out.BatchSize = normalizeCleanBatchSize(n)
		}
	}
	return out, nil
}

// SaveCleanSettings persists the queue worker toggle and wakes the worker.
func (s *Service) SaveCleanSettings(ctx context.Context, settings CleanSettings) error {
	if s == nil || s.store == nil {
		return errors.New("曲库不可用")
	}
	autoNew := "0"
	if settings.AutoNew {
		autoNew = "1"
	}
	if err := s.store.SetSetting(ctx, cleanAutoNewSetting, autoNew); err != nil {
		return err
	}
	batch := settings.BatchSize
	if batch <= 0 {
		if current, err := s.CleanSettings(ctx); err == nil {
			batch = current.BatchSize
		}
	}
	batch = normalizeCleanBatchSize(batch)
	if err := s.store.SetSetting(ctx, cleanBatchSizeSetting, strconv.Itoa(batch)); err != nil {
		return err
	}
	s.NotifyCleanNow()
	return nil
}

// NotifyCleanNow wakes the cleanup queue worker when new work is enqueued or
// the model configuration changes.
func (s *Service) NotifyCleanNow() {
	if s == nil || s.cleanNotify == nil {
		return
	}
	select {
	case s.cleanNotify <- struct{}{}:
	default:
	}
}

// EnqueuePendingTracks adds all visible unlocked tracks to the cleanup queue.
// It is called on startup and after local scans so newly created libraries and
// previously imported local files enter the same queue.
func (s *Service) EnqueuePendingTracks(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	if err := s.store.EnqueueAllPendingCleanup(ctx, cleanPriorityBackground); err != nil && s.log != nil {
		s.log.Warn("enqueue cleanup queue", "err", err)
	}
}

// PrioritizeTrack queues or promotes one track to the playing/interactive lane.
func (s *Service) PrioritizeTrack(ctx context.Context, trackID string, priority int) {
	if s == nil || s.store == nil || strings.TrimSpace(trackID) == "" {
		return
	}
	if err := s.store.EnqueueCleanupTrack(ctx, trackID, priority); err != nil {
		if s.log != nil {
			s.log.Debug("prioritize cleanup track", "id", trackID, "err", err)
		}
		return
	}
	s.NotifyCleanNow()
}

// PromotePlayingTrack gives the currently playing track the highest cleanup
// and lyric priority so it moves ahead of background library work.
func (s *Service) PromotePlayingTrack(ctx context.Context, trackID string) {
	s.PrioritizeTrack(ctx, trackID, cleanPriorityPlaying)
	if s.lyrics != nil {
		_ = s.lyrics.Request(ctx, trackID)
	}
}

// RunAutoClean is the persistent cleanup queue worker. There is no periodic
// sweep: it sleeps until work is enqueued or a retry becomes due.
func (s *Service) RunAutoClean(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.EnqueuePendingTracks(ctx)
	for {
		if ctx.Err() != nil {
			return
		}
		settings, err := s.CleanSettings(ctx)
		if err != nil || !settings.AutoNew || s.ai == nil || !s.ai.Enabled(ctx) {
			if !s.waitCleanQueue(ctx, 0) {
				return
			}
			continue
		}
		priority, ok, err := s.store.CleanupQueueTopPriority(ctx, store.Now())
		if err != nil {
			if s.log != nil {
				s.log.Warn("cleanup queue peek", "err", err)
			}
			if !s.waitCleanQueue(ctx, time.Minute) {
				return
			}
			continue
		}
		if !ok {
			wait := time.Duration(0)
			if next, err := s.store.CleanupQueueNextDue(ctx); err == nil && next != "" {
				if due, err := time.Parse(time.RFC3339, next); err == nil {
					wait = time.Until(due)
				}
			}
			if !s.waitCleanQueue(ctx, wait) {
				return
			}
			continue
		}
		limit := settings.BatchSize
		if priority == cleanPriorityPlaying {
			limit = 1
		}
		items, err := s.store.NextCleanupQueue(ctx, store.Now(), limit)
		if err != nil {
			if s.log != nil {
				s.log.Warn("cleanup queue next", "err", err)
			}
			if !s.waitCleanQueue(ctx, time.Minute) {
				return
			}
			continue
		}
		if len(items) == 0 {
			if !s.waitCleanQueue(ctx, 0) {
				return
			}
			continue
		}
		if !s.beginClean() {
			if !s.waitCleanQueue(ctx, 50*time.Millisecond) {
				return
			}
			continue
		}
		tracks := make([]store.Track, 0, len(items))
		for _, item := range items {
			tracks = append(tracks, item.Track)
		}
		s.setCleanActive(tracks, true)
		s.setCleanTotal(len(tracks))
		cleaned := s.writeCleanTracks(ctx, tracks, false, settings.BatchSize)
		s.setCleanActive(tracks, false)
		done := s.finishClean(cleaned, nil)
		if cleaned > 0 && done != nil {
			done()
		}
		// Queue entries succeeded when applyClean locked the track. Others stay
		// queued with an increasing retry backoff.
		now := time.Now()
		for _, item := range items {
			fresh, err := s.store.Track(ctx, item.Track.ID)
			if err == nil && fresh.Locked {
				_ = s.store.DeleteCleanupQueueItem(ctx, item.Track.ID)
				if s.lyrics != nil {
					_ = s.lyrics.Enqueue(ctx, item.Track.ID)
				}
				continue
			}
			nextAt := now.Add(store.CleanupRetryDelay(item.Attempts + 1)).UTC().Format(time.RFC3339)
			_ = s.store.FailCleanupQueueItem(ctx, item.Track.ID, "metadata cleanup failed", nextAt)
		}
	}
}

func (s *Service) waitCleanQueue(ctx context.Context, wait time.Duration) bool {
	if wait < 0 {
		wait = 0
	}
	if wait == 0 {
		select {
		case <-ctx.Done():
			return false
		case <-s.cleanNotify:
			return true
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-s.cleanNotify:
		return true
	case <-timer.C:
		return true
	}
}

func (s *Service) setCleanActive(tracks []store.Track, active bool) {
	s.cleanMu.Lock()
	if s.cleanActive == nil {
		s.cleanActive = map[string]bool{}
	}
	for _, t := range tracks {
		if active {
			s.cleanActive[t.ID] = true
		} else {
			delete(s.cleanActive, t.ID)
		}
	}
	s.cleanMu.Unlock()
}

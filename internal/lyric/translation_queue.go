package lyric

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// runTranslationQueue processes approved per-language translation tasks. User
// lyric requests create waiting_approval/queued rows in lyric_translation_task;
// the worker claims queued tasks and stores ready layers in lyric_translation.
func (s *Service) runTranslationQueue(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.drainTranslationTasks(ctx)
		}
	}
}

func (s *Service) drainTranslationTasks(ctx context.Context) {
	if s.translator == nil || !s.translator.Enabled(ctx) {
		return
	}
	settings, err := s.Settings(ctx)
	if err != nil || !settings.Translate {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		task, err := s.st.ClaimNextLyricTranslationTask(ctx, 5*time.Minute)
		if err != nil {
			s.log.Warn("lyrics: claim translation task", "err", err)
			return
		}
		if task == nil {
			return
		}
		if err := s.processTranslationTask(ctx, task); err != nil {
			s.log.Warn("lyrics: translation task failed", "id", task.ID, "track", task.TrackID, "lang", task.Lang, "err", err)
			_ = s.st.FailLyricTranslationTask(ctx, task.ID, "translate_failed", err.Error(), task.Attempts < 3)
		}
	}
}

func (s *Service) processTranslationTask(ctx context.Context, task *store.LyricTranslationTask) error {
	stored, err := s.st.Lyric(ctx, task.TrackID)
	if err != nil {
		return err
	}
	if stored == nil || strings.TrimSpace(stored.Content) == "" {
		return fmt.Errorf("source lyric is missing")
	}
	if stored.Version != task.BaseVersion {
		_, err := s.st.FinishLyricTranslationTask(ctx, task.ID, "", store.LyricOriginGenerated, "")
		return err
	}
	lines := translatableLines(stored.Content)
	if len(lines) == 0 {
		return fmt.Errorf("no translatable lyric lines")
	}
	translations, err := s.translateLinesLang(ctx, lines, task.Lang)
	if err != nil {
		return err
	}
	content := AlignTranslationContent(stored.Content, translations)
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("translation model returned no lines")
	}
	ok, err := s.st.FinishLyricTranslationTask(ctx, task.ID, content, store.LyricOriginGenerated, "")
	if err != nil {
		return err
	}
	if ok {
		s.mu.Lock()
		s.stats.Translated++
		s.mu.Unlock()
		s.log.Info("lyrics: translated", "id", task.TrackID, "lang", task.Lang, "task", task.ID)
	}
	return nil
}

package lyric

import (
	"context"
	"fmt"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/store"
)

// multilingualTranslator is implemented by model translators that can target
// any language. Older test translators only implement the Simplified Chinese
// legacy method and stay valid for zh-Hans.
type multilingualTranslator interface {
	TranslateLyricsTo(ctx context.Context, lines []string, targetLang string) ([]string, error)
}

// translatePending settles the legacy/default translation decision and writes a
// zh-Hans layer for foreign lyrics. Per-language requests use
// TranslateTrackLang/RequestTranslation instead; this keeps the existing
// background sweep useful for libraries that expect Chinese translations.
func (s *Service) translatePending(ctx context.Context, max int) {
	seen := map[string]bool{}
	written, visited := 0, 0
	const autoDecisions = 2000
	for {
		if ctx.Err() != nil {
			return
		}
		if max > 0 && (written >= max || visited >= autoDecisions) {
			return
		}
		tracks, err := s.st.UntranslatedLyrics(ctx, 10)
		if err != nil {
			s.setError(err)
			return
		}
		progressed := false
		for _, t := range tracks {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			progressed = true
			visited++
			s.serviceRequests(ctx, "")
			done, err := s.translateOne(ctx, t)
			if err != nil {
				s.log.Warn("lyrics: translate", "id", t.ID, "title", t.Title, "err", err)
				s.setError(err)
				continue
			}
			if done {
				written++
			}
		}
		if !progressed {
			return
		}
	}
}

// TranslateTrack runs the default (Simplified Chinese) translation decision for
// one track right away. The upload dialog uses it so a freshly stored foreign
// lyric does not wait for the next background sweep.
func (s *Service) TranslateTrack(ctx context.Context, trackID string) error {
	if s.translator == nil || !s.translator.Enabled(ctx) {
		return nil
	}
	settings, err := s.Settings(ctx)
	if err != nil || !settings.Translate {
		return err
	}
	t, err := s.st.Track(ctx, trackID)
	if err != nil {
		return err
	}
	_, err = s.translateOne(ctx, *t)
	return err
}

// TranslateTrackLang translates one track into targetLang right away. It is a
// no-op when the model/translation setting is disabled or the source already
// uses the requested language.
func (s *Service) TranslateTrackLang(ctx context.Context, trackID, targetLang string) error {
	targetLang = NormalizeLanguage(targetLang)
	if targetLang == "" {
		return nil
	}
	if s.translator == nil || !s.translator.Enabled(ctx) {
		return nil
	}
	settings, err := s.Settings(ctx)
	if err != nil || !settings.Translate {
		return err
	}
	t, err := s.st.Track(ctx, trackID)
	if err != nil {
		return err
	}
	_, err = s.translateOneLang(ctx, *t, targetLang)
	return err
}

// translationState is the legacy summary badge on lyric rows.
func translationState(content string, decided bool) string {
	if LooksBilingual(content) {
		return "translated"
	}
	if decided || !NeedsTranslation(content) {
		return "none"
	}
	return "pending"
}

// translateOne is the legacy/default decision: translate foreign lyrics to
// Simplified Chinese, mark Chinese lyrics as needing no translation.
func (s *Service) translateOne(ctx context.Context, t store.Track) (bool, error) {
	return s.translateOneLangMode(ctx, t, LangZhHans, true)
}

func (s *Service) translateOneLang(ctx context.Context, t store.Track, targetLang string) (bool, error) {
	return s.translateOneLangMode(ctx, t, targetLang, false)
}

func (s *Service) translateOneLangMode(ctx context.Context, t store.Track, targetLang string, legacy bool) (bool, error) {
	if s.translator == nil {
		return false, nil
	}
	targetLang = NormalizeLanguage(targetLang)
	if targetLang == "" {
		return false, nil
	}
	lockKey := t.ID
	if targetLang != LangZhHans {
		lockKey = t.ID + "|" + targetLang
	}
	if !s.claimTrack(lockKey) {
		return false, nil
	}
	defer s.releaseTrack(lockKey)
	s.setCurrent(t, "translate")
	defer s.clearCurrent()

	stored, err := s.st.Lyric(ctx, t.ID)
	if err != nil || stored == nil {
		return false, err
	}
	sourceLang := stored.SourceLang
	if sourceLang == "" {
		sourceLang = DetectLanguage(stored.Content)
	}
	if SameLanguage(sourceLang, targetLang) {
		if legacy {
			return false, s.st.MarkLyricTranslated(ctx, t.ID, "none")
		}
		return false, nil
	}
	if tr, err := s.st.LyricTranslation(ctx, t.ID, targetLang); err == nil && tr != nil &&
		tr.State == store.LyricTranslationReady && tr.Content != "" && tr.SourceVersion == stored.Version {
		return false, nil
	}
	// A duplicate with the same main layer can donate its translation instead
	// of paying for another model call.
	if sibling := s.findSiblingTranslation(ctx, t, targetLang, stored.Content); sibling != nil {
		if err := s.saveTranslationLayer(ctx, t.ID, targetLang, sibling.Content, sibling.Origin, stored.Version, legacy); err != nil {
			return false, err
		}
		s.mu.Lock()
		s.stats.Translated++
		s.mu.Unlock()
		return true, nil
	}

	lines := translatableLines(stored.Content)
	if len(lines) == 0 {
		if legacy {
			return false, s.st.MarkLyricTranslated(ctx, t.ID, "none")
		}
		return false, nil
	}
	translations, err := s.translateLinesLang(ctx, lines, targetLang)
	if err != nil {
		return false, err
	}
	translated := AlignTranslationContent(stored.Content, translations)
	if translated == "" {
		if legacy {
			return false, s.st.MarkLyricTranslated(ctx, t.ID, translationState(stored.Content, true))
		}
		return false, nil
	}
	if err := s.saveTranslationLayer(ctx, t.ID, targetLang, translated, store.LyricOriginGenerated, stored.Version, legacy); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.stats.Translated++
	s.mu.Unlock()
	s.log.Info("lyrics: translated", "id", t.ID, "title", t.Title, "lang", targetLang)
	return true, nil
}

func (s *Service) saveTranslationLayer(ctx context.Context, trackID, lang, content, origin, sourceVersion string, legacy bool) error {
	if origin == "" {
		origin = store.LyricOriginGenerated
	}
	if err := s.st.SaveLyricTranslation(ctx, store.LyricTranslation{
		TrackID:       trackID,
		Lang:          lang,
		Content:       content,
		State:         store.LyricTranslationReady,
		Origin:        origin,
		SourceVersion: sourceVersion,
	}); err != nil {
		return err
	}
	if legacy || lang == LangZhHans {
		if err := s.st.SetLyricLegacyTranslation(ctx, trackID, true, "translated", origin); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) findSiblingTranslation(ctx context.Context, t store.Track, lang, mainContent string) *store.LyricTranslation {
	for _, sibling := range s.siblings(ctx, t) {
		other, err := s.st.Lyric(ctx, sibling.ID)
		if err != nil || other == nil || strings.TrimSpace(other.Content) == "" {
			continue
		}
		if !sameMainLayer(other.Content, mainContent) {
			continue
		}
		tr, err := s.st.LyricTranslation(ctx, sibling.ID, lang)
		if err != nil || tr == nil || tr.State != store.LyricTranslationReady ||
			strings.TrimSpace(tr.Content) == "" || tr.SourceVersion != other.Version {
			continue
		}
		return tr
	}
	return nil
}

// translateLines translates in chunks. A chunk whose answer cannot be aligned
// is split in half and retried, because models occasionally add or drop a line.
func (s *Service) translateLines(ctx context.Context, lines []string) ([]string, error) {
	return s.translateLinesLang(ctx, lines, LangZhHans)
}

func (s *Service) translateLinesLang(ctx context.Context, lines []string, targetLang string) ([]string, error) {
	out := make([]string, 0, len(lines))
	for start := 0; start < len(lines); start += translationChunk {
		end := start + translationChunk
		if end > len(lines) {
			end = len(lines)
		}
		part, err := s.translateAlignedLang(ctx, lines[start:end], targetLang)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

func (s *Service) translateAlignedLang(ctx context.Context, lines []string, targetLang string) ([]string, error) {
	var (
		part []string
		err  error
	)
	if mt, ok := s.translator.(multilingualTranslator); ok {
		part, err = mt.TranslateLyricsTo(ctx, lines, LanguageName(targetLang))
	} else if NormalizeLanguage(targetLang) == LangZhHans {
		part, err = s.translator.TranslateLyrics(ctx, lines)
	} else {
		err = fmt.Errorf("翻译模型不支持目标语言 %s", targetLang)
	}
	if err == nil && len(part) == len(lines) {
		return part, nil
	}
	if err != nil && !translationCountMismatch(err) {
		return nil, err
	}
	if len(lines) == 1 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("模型返回 %d 行译文,应为 1 行", len(part))
	}
	mid := len(lines) / 2
	left, err := s.translateAlignedLang(ctx, lines[:mid], targetLang)
	if err != nil {
		return nil, err
	}
	right, err := s.translateAlignedLang(ctx, lines[mid:], targetLang)
	if err != nil {
		return nil, err
	}
	return append(left, right...), nil
}

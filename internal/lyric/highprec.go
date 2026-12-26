package lyric

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	highPrecisionLease      = 10 * time.Minute
	highPrecisionIdle       = 2 * time.Second
	highPrecisionMaxRetries = 3
	maxFailureDetailRunes   = 512
)

// HighPrecisionGenerator is satisfied by the multimodal lyric generation
// service. The lyric package only depends on this interface to avoid an
// import cycle with the concrete generator.
type HighPrecisionGenerator interface {
	Enabled(ctx context.Context) bool
	Model(ctx context.Context) string
	Generate(ctx context.Context, audioPath, title, artist string) (string, error)
}

// HighPrecisionReferenceProgressGenerator is optionally implemented by
// generators that accept an existing lyric as reference text while reporting
// stage transitions.
type HighPrecisionReferenceProgressGenerator interface {
	GenerateWithInfoProgressReference(ctx context.Context, audioPath, title, artist, reference string,
		progress func(stage, detail string)) (lyrics, preprocess, fallbackReason string, metrics store.LyricGenerationMetrics, err error)
}

// HighPrecisionProgressGenerator is optionally implemented by generators that
// can report processing stage transitions (probing, separating, encoding,
// model, ...) while generating lyrics.
type HighPrecisionProgressGenerator interface {
	GenerateWithInfoProgress(ctx context.Context, audioPath, title, artist string,
		progress func(stage, detail string)) (lyrics, preprocess, fallbackReason string, metrics store.LyricGenerationMetrics, err error)
}

// HighPrecisionReferenceInfoGenerator is optionally implemented by generators
// that accept an existing lyric as reference text.
type HighPrecisionReferenceInfoGenerator interface {
	GenerateWithInfoReference(ctx context.Context, audioPath, title, artist, reference string) (lyrics, preprocess, fallbackReason string, err error)
}

// HighPrecisionInfoGenerator is an optional extension of
// HighPrecisionGenerator that also reports how the audio was preprocessed and,
// when source audio was used instead of separated vocals, why. Callers should
// fall back to Generate when the generator does not implement it.
type HighPrecisionInfoGenerator interface {
	GenerateWithInfo(ctx context.Context, audioPath, title, artist string) (lyrics, preprocess, fallbackReason string, err error)
}

// HighPrecisionReferenceGenerator is optionally implemented by generators that
// accept an existing lyric as reference text.
type HighPrecisionReferenceGenerator interface {
	GenerateWithReference(ctx context.Context, audioPath, title, artist, reference string) (string, error)
}

// RunHighPrecision runs the background generation worker until ctx is
// cancelled. The worker never claims tasks while the generator is disabled so
// queued requests stay intact until a model is configured and enabled.
func (s *Service) RunHighPrecision(ctx context.Context, gen HighPrecisionGenerator) {
	for {
		if ctx.Err() != nil {
			return
		}
		if gen == nil || !gen.Enabled(ctx) {
			if !sleepHighPrecision(ctx, highPrecisionIdle) {
				return
			}
			continue
		}
		task, track, err := s.st.ClaimNextLyricTask(ctx, highPrecisionLease)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.log.Warn("lyrics: claim high precision task", "err", err)
			if !sleepHighPrecision(ctx, highPrecisionIdle) {
				return
			}
			continue
		}
		if task == nil {
			if !sleepHighPrecision(ctx, highPrecisionIdle) {
				return
			}
			continue
		}
		if track == nil {
			t, trackErr := s.st.Track(ctx, task.TrackID)
			if trackErr != nil || t == nil {
				s.failHighPrecisionTask(ctx, task, "audio_unavailable",
					"track is unavailable for lyric generation", false)
				continue
			}
			track = t
		}
		s.processHighPrecisionTask(ctx, gen, task, track)
	}
}

func sleepHighPrecision(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Service) processHighPrecisionTask(ctx context.Context, gen HighPrecisionGenerator, task *store.LyricGenerationTask, track *store.Track) {
	audioPath, ok := s.highPrecisionAudioPath(track)
	if !ok {
		s.failHighPrecisionTask(ctx, task, "audio_unavailable",
			"audio file is missing or unreadable", false)
		return
	}
	model := gen.Model(ctx)
	var (
		content        string
		preprocess     string
		fallbackReason string
		metrics        store.LyricGenerationMetrics
		err            error
	)
	progress := func(stage, detail string) {
		if updateErr := s.st.UpdateLyricTaskStage(ctx, task.ID, stage, detail); updateErr != nil {
			if updateErr != store.ErrNotFound {
				s.log.Warn("lyrics: update high precision stage", "task", task.ID, "stage", stage, "err", updateErr)
			}
		}
	}
	reference := s.highPrecisionReferenceLyric(ctx, task.TrackID)
	if refProgressGen, ok := gen.(HighPrecisionReferenceProgressGenerator); ok {
		content, preprocess, fallbackReason, metrics, err = refProgressGen.GenerateWithInfoProgressReference(ctx, audioPath, track.Title, track.ArtistName, reference, progress)
	} else if progressGen, ok := gen.(HighPrecisionProgressGenerator); ok {
		content, preprocess, fallbackReason, metrics, err = progressGen.GenerateWithInfoProgress(ctx, audioPath, track.Title, track.ArtistName, progress)
	} else if refInfoGen, ok := gen.(HighPrecisionReferenceInfoGenerator); ok {
		content, preprocess, fallbackReason, err = refInfoGen.GenerateWithInfoReference(ctx, audioPath, track.Title, track.ArtistName, reference)
	} else if infoGen, ok := gen.(HighPrecisionInfoGenerator); ok {
		content, preprocess, fallbackReason, err = infoGen.GenerateWithInfo(ctx, audioPath, track.Title, track.ArtistName)
	} else if refGen, ok := gen.(HighPrecisionReferenceGenerator); ok {
		content, err = refGen.GenerateWithReference(ctx, audioPath, track.Title, track.ArtistName, reference)
	} else {
		content, err = gen.Generate(ctx, audioPath, track.Title, track.ArtistName)
	}
	if len(metrics.StageDurationsMs) > 0 || metrics.PromptTokens > 0 || metrics.CompletionTokens > 0 || metrics.TotalTokens > 0 {
		if metricsErr := s.st.UpdateLyricTaskMetrics(ctx, task.ID, metrics); metricsErr != nil && metricsErr != store.ErrNotFound {
			s.log.Warn("lyrics: update high precision metrics", "task", task.ID, "err", metricsErr)
		}
	}
	if preprocess != "" {
		if updateErr := s.st.UpdateLyricTaskPreprocess(ctx, task.ID, preprocess, fallbackReason); updateErr != nil {
			s.log.Warn("lyrics: update high precision preprocess", "task", task.ID, "preprocess", preprocess, "err", updateErr)
		}
	}
	if err != nil {
		s.failHighPrecisionTask(ctx, task, "generation_failed",
			sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
		return
	}
	if _, err := s.ApplyGenerated(ctx, task.ID, content, model); err != nil {
		s.log.Warn("lyrics: apply high precision result", "task", task.ID,
			"track", task.TrackID, "err", err)
	}
}

// highPrecisionReferenceLyric returns a provider lyric to guide the audio
// model. Generated or manual lyrics are not sent back as reference; when the
// current lyric is generated, the most recent archived provider version is used.
func (s *Service) highPrecisionReferenceLyric(ctx context.Context, trackID string) string {
	current, err := s.st.Lyric(ctx, trackID)
	if err == nil && current != nil && current.Origin == store.LyricOriginScraped {
		if content := strings.TrimSpace(current.Content); content != "" {
			return content
		}
	}
	versions, err := s.st.LyricHistory(ctx, trackID, 200)
	if err != nil {
		s.log.Warn("lyrics: load reference lyric", "track", trackID, "err", err)
		return ""
	}
	for _, version := range versions {
		if version.Origin != store.LyricOriginScraped {
			continue
		}
		if content := strings.TrimSpace(version.Content); content != "" {
			return content
		}
	}
	return ""
}

func (s *Service) highPrecisionAudioPath(track *store.Track) (string, bool) {
	if track == nil || strings.TrimSpace(track.FilePath) == "" {
		return "", false
	}
	path := filepath.Join(s.libraryDir, filepath.FromSlash(track.FilePath))
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	_ = f.Close()
	return path, true
}

func (s *Service) failHighPrecisionTask(ctx context.Context, task *store.LyricGenerationTask, code, detail string, retry bool) {
	if task == nil {
		return
	}
	if err := s.st.FailLyricGenerationTask(ctx, task.ID, code, detail, retry); err != nil {
		s.log.Warn("lyrics: fail high precision task", "task", task.ID, "code", code, "err", err)
	}
}

// ApplyGenerated stores a successful high-precision generation result and
// completes its task atomically with respect to manual uploads and other
// lyric writes. It returns false without touching the sidecar or cache when
// the task or its observed lyric version is stale.
func (s *Service) ApplyGenerated(ctx context.Context, taskID, content, model string) (bool, error) {
	applied, trackID, err := s.applyGeneratedLocked(ctx, taskID, content, model)
	if err == nil && applied {
		transStart := time.Now()
		if transErr := s.TranslateTrack(ctx, trackID); transErr != nil {
			s.log.Warn("lyrics: translate generated lyric", "track", trackID, "err", transErr)
		}
		if updateErr := s.st.UpdateLyricTaskTranslation(ctx, taskID, time.Since(transStart).Milliseconds()); updateErr != nil && updateErr != store.ErrNotFound {
			s.log.Warn("lyrics: update high precision translation time", "task", taskID, "err", updateErr)
		}
	}
	return applied, err
}

func (s *Service) applyGeneratedLocked(ctx context.Context, taskID, content, model string) (bool, string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	task, err := s.st.LyricGenerationTask(ctx, taskID)
	if err != nil {
		return false, "", err
	}
	if task == nil || task.Status != store.LyricTaskProcessing {
		return false, "", nil
	}
	trackID := task.TrackID
	track, err := s.st.Track(ctx, trackID)
	if err != nil {
		s.failHighPrecisionTask(ctx, task, "storage_failed",
			sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
		return false, trackID, err
	}
	current, err := s.st.Lyric(ctx, trackID)
	if err != nil {
		s.failHighPrecisionTask(ctx, task, "storage_failed",
			sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
		return false, trackID, err
	}
	if !lyricVersionMatches(current, task.BaseVersion) {
		if _, finishErr := s.st.FinishLyricGenerationTask(ctx, taskID,
			store.Lyric{TrackID: trackID}); finishErr != nil {
			return false, trackID, finishErr
		}
		return false, trackID, nil
	}

	parsed, err := ParseInput(content)
	if err != nil {
		s.failHighPrecisionTask(ctx, task, "invalid_output",
			sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
		return false, trackID, err
	}
	lrc, synced := SimplifyLRC(parsed.LRC), parsed.Synced
	if strings.TrimSpace(lrc) == "" {
		err = fmt.Errorf("歌词内容为空")
		s.failHighPrecisionTask(ctx, task, "invalid_output",
			sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
		return false, trackID, err
	}
	sourceContent := lrc
	translationContent := ""
	translationLang := ""
	if _, transLines, _ := SplitLayers(lrc); len(transLines) > 0 {
		if mainOnly := strings.TrimSpace(MainLyrics(lrc)); mainOnly != "" {
			sourceContent = mainOnly + "\n"
		}
		translationContent = TranslationLyrics(lrc)
		if translationContent != "" {
			translationLang = DetectLanguage(translationContent)
			if translationLang == "" || translationLang == LangUnd {
				translationLang = LangZhHans
			}
		}
	}
	sourceLang := DetectLanguage(sourceContent)
	if sourceLang == "" {
		sourceLang = LangUnd
	}
	words := parsed.Words
	simplifyWords(sourceContent, words)

	var backup sidecarBackup
	if track != nil && track.FilePath != "" {
		audio := filepath.Join(s.libraryDir, filepath.FromSlash(track.FilePath))
		backup = backupSidecar(libraryfs.SidecarLyricPath(audio))
		if err := writeSidecar(audio, sourceContent); err != nil {
			if restoreErr := backup.restore(); restoreErr != nil {
				s.log.Warn("lyrics: restoring sidecar after generation write failure", "track", trackID, "err", restoreErr)
			}
			s.failHighPrecisionTask(ctx, task, "storage_failed",
				sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
			return false, trackID, fmt.Errorf("写入歌词文件: %w", err)
		}
	}

	ok, err := s.st.FinishLyricGenerationTask(ctx, taskID, store.Lyric{
		TrackID: trackID, Source: SourceGenerated, RemoteID: "",
		Synced: synced, Content: sourceContent,
		Translated:       false,
		TranslationState: translationState(sourceContent, false),
		WordTiming:       encodeWords(words),
		Origin:           store.LyricOriginGenerated,
		Model:            model,
		SourceLang:       sourceLang,
	})
	if err != nil {
		if backup.path != "" {
			if restoreErr := backup.restore(); restoreErr != nil {
				s.log.Warn("lyrics: restoring sidecar after task finish failure", "track", trackID, "err", restoreErr)
			}
		}
		s.failHighPrecisionTask(ctx, task, "storage_failed",
			sanitizeGenerationDetail(err.Error()), task.Attempts < highPrecisionMaxRetries)
		return false, trackID, err
	}
	if !ok {
		// The task became stale between the pre-check and finish (for example a
		// manual upload outside this service). Never leave a generated sidecar
		// behind when the database kept the newer version.
		if backup.path != "" {
			if restoreErr := backup.restore(); restoreErr != nil {
				s.log.Warn("lyrics: restoring sidecar after stale generation", "track", trackID, "err", restoreErr)
			}
		}
		return false, trackID, nil
	}
	if translationContent != "" {
		if saved, loadErr := s.st.Lyric(ctx, trackID); loadErr == nil && saved != nil {
			if err := s.st.SaveLyricTranslation(ctx, store.LyricTranslation{
				TrackID: trackID, Lang: translationLang, Content: translationContent,
				State: store.LyricTranslationReady, Origin: store.LyricOriginGenerated,
				SourceVersion: saved.Version,
			}); err != nil {
				s.log.Warn("lyrics: save generated translation layer", "track", trackID, "err", err)
			} else if err := s.st.SetLyricLegacyTranslation(ctx, trackID, true, "translated", store.LyricOriginGenerated); err != nil {
				s.log.Warn("lyrics: update generated translation badge", "track", trackID, "err", err)
			}
		}
	}
	if err := s.st.ClearLyricOffsets(ctx, trackID); err != nil {
		s.log.Warn("lyrics: clear offsets after generation", "track", trackID, "err", err)
	}
	return true, trackID, nil
}

func lyricVersionMatches(current *store.Lyric, base string) bool {
	if base == "" {
		return current == nil
	}
	return current != nil && current.Version == base
}

var (
	generationURLCredRe = regexp.MustCompile(`(?i)(https?://)[^/\s:@]+:[^/\s@]+@`)
	generationBearerRe  = regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9._~+/=-]+`)
	generationSecretRe  = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|authorization|token|secret|password)\s*[:=]\s*[^\s,;]+`)
	generationKeyRe     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}\b`)
)

// sanitizeGenerationDetail strips control characters and common credential
// shapes from provider errors before storing them on a task.
func sanitizeGenerationDetail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = generationURLCredRe.ReplaceAllString(s, "${1}***@")
	s = generationBearerRe.ReplaceAllString(s, "Bearer ***")
	s = generationSecretRe.ReplaceAllString(s, "${1}=***")
	s = generationKeyRe.ReplaceAllString(s, "sk-***")
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\n', '\r', '\t':
			b.WriteByte(' ')
		default:
			if r < 0x20 || r == 0x7f {
				continue
			}
			b.WriteRune(r)
		}
	}
	s = strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(s) > maxFailureDetailRunes {
		runes := []rune(s)
		s = string(runes[:maxFailureDetailRunes])
	}
	return s
}

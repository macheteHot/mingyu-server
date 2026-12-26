package lyric

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// originForSource maps legacy source labels to the lyric origin taxonomy.
// "manual" and "upload" are admin-authored and therefore authoritative.
func originForSource(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case SourceManual, "upload":
		return store.LyricOriginManual
	case SourceGenerated:
		return store.LyricOriginGenerated
	default:
		return store.LyricOriginScraped
	}
}

// Apply stores a matcher result for a track and clears old calibration votes
// because a new lyric version makes previous offsets meaningless.
func (s *Service) Apply(ctx context.Context, t store.Track, r Result) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	origin := originForSource(r.Source)
	if err := s.saveLyricMetaLocked(ctx, t.ID, r.Content, r.Source, r.RemoteID,
		origin, "", "", "", false, matchWords(r.Content, r.Words)); err != nil {
		return err
	}
	return s.st.ClearLyricOffsets(ctx, t.ID)
}

// ApplyText writes the sidecar and caches the content. Source is one of the
// provider names, "file", "manual" or "upload". Replacing the text clears old
// calibration votes. Manual and upload sources become authoritative manual
// lyrics; automatic sources cannot overwrite an existing manual lyric.
func (s *Service) ApplyText(ctx context.Context, trackID, content, source, remoteID string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	origin := originForSource(source)
	if err := s.saveLyricMetaLocked(ctx, trackID, content, source, remoteID,
		origin, "", "", "", false); err != nil {
		return err
	}
	return s.st.ClearLyricOffsets(ctx, trackID)
}

// ApplyInstrumental stores the fixed pure-music lyric as an authoritative
// manual version. The instrumental source flag is what clients and the admin
// UI use to recognize instrumental tracks.
func (s *Service) ApplyInstrumental(ctx context.Context, trackID, adminID string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.saveLyricMetaLocked(ctx, trackID, InstrumentalLRC, SourceInstrumental, "",
		store.LyricOriginManual, "", adminID, "标记为纯音乐", false); err != nil {
		return err
	}
	return s.st.ClearLyricOffsets(ctx, trackID)
}

// ApplyManual stores an admin-authored lyric as the authoritative manual
// version and clears old calibration votes.
func (s *Service) ApplyManual(ctx context.Context, trackID, content, adminID string, note ...string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.saveLyricMetaLocked(ctx, trackID, content, SourceManual, "",
		store.LyricOriginManual, "", adminID, func() string {
			if len(note) > 0 {
				return note[0]
			}
			return ""
		}(), false); err != nil {
		return err
	}
	return s.st.ClearLyricOffsets(ctx, trackID)
}

// saveLyric is the single writer for lyric content. translated forces the
// translation state; otherwise an already bilingual text is recognised, so a
// second translation is never stacked on top of the first. The content may be
// TTML or Lyricsfile YAML; it is converted to LRC first.
func (s *Service) saveLyric(ctx context.Context, trackID, content, source, remoteID string, translated bool, timing ...[]WordLine) error {
	return s.saveLyricMeta(ctx, trackID, content, source, remoteID,
		originForSource(source), "", "", "", translated, timing...)
}

// saveLyricMeta serializes a lyric write and records its origin metadata.
func (s *Service) saveLyricMeta(ctx context.Context, trackID, content, source, remoteID string, origin, translationOrigin, manualBy, note string, translated bool, timing ...[]WordLine) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.saveLyricMetaLocked(ctx, trackID, content, source, remoteID, origin, translationOrigin, manualBy, note, translated, timing...)
}

// saveLyricMetaLocked is the unlocked implementation behind saveLyric and
// saveLyricMeta. Callers must hold writeMu.
func (s *Service) saveLyricMetaLocked(ctx context.Context, trackID, content, source, remoteID string, origin, translationOrigin, manualBy, note string, translated bool, timing ...[]WordLine) error {
	t, err := s.st.Track(ctx, trackID)
	if err != nil {
		return err
	}
	prev, err := s.st.Lyric(ctx, trackID)
	if err != nil {
		return err
	}
	if origin == "" {
		origin = originForSource(source)
	}
	switch origin {
	case store.LyricOriginManual, store.LyricOriginGenerated, store.LyricOriginScraped:
	default:
		origin = store.LyricOriginScraped
	}
	if prev != nil && prev.Origin == store.LyricOriginManual && origin != store.LyricOriginManual {
		return store.ErrManualLyric
	}
	parsed, err := ParseInput(content)
	if err != nil {
		return err
	}
	content, synced := SimplifyLRC(parsed.LRC), parsed.Synced
	if strings.TrimSpace(content) == "" {
		return errors.New("歌词内容为空")
	}
	explicitManualBy := manualBy != ""
	model := ""
	manualAt := ""
	if prev != nil && prev.Origin == origin {
		model = prev.Model
		if origin == store.LyricOriginManual && !explicitManualBy {
			manualBy = prev.ManualBy
			manualAt = prev.ManualAt
		}
	}
	if origin == store.LyricOriginManual && translationOrigin == "" {
		if _, transLines, _ := SplitLayers(content); len(transLines) > 0 {
			translationOrigin = store.LyricOriginManual
		}
	}
	// Legacy and uploaded bilingual LRCs are split into a monolingual source
	// lyric plus a per-language translation row. New translation writes go
	// straight to lyric_translation and never enter this merged path.
	sourceContent := content
	translationContent := ""
	translationLang := ""
	if _, transLines, _ := SplitLayers(content); len(transLines) > 0 {
		if mainOnly := strings.TrimSpace(MainLyrics(content)); mainOnly != "" {
			sourceContent = mainOnly + "\n"
		}
		translationContent = TranslationLyrics(content)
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
	if sourceLang == LangUnd && prev != nil && prev.SourceLang != "" {
		sourceLang = prev.SourceLang
	}

	var backup sidecarBackup
	if t.FilePath != "" {
		audio := filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath))
		backup = backupSidecar(libraryfs.SidecarLyricPath(audio))
		if err := writeSidecar(audio, sourceContent); err != nil {
			return fmt.Errorf("写入歌词文件: %w", err)
		}
	}
	writeFailed := func(saveErr error) error {
		if backup.path != "" {
			if restoreErr := backup.restore(); restoreErr != nil {
				s.log.Warn("lyrics: restoring sidecar after failed save", "id", trackID, "err", restoreErr)
			}
		}
		return saveErr
	}

	decided := translated || translationContent != ""
	legacyState := translationState(sourceContent, decided)
	if translationContent != "" {
		legacyState = "translated"
	}
	words := parsed.Words
	if len(timing) > 0 && len(timing[0]) > 0 {
		words = timing[0]
	} else if len(words) == 0 && synced && prev != nil && prev.WordTiming != "" {
		words = matchWords(sourceContent, DecodeWords(prev.WordTiming))
	}
	simplifyWords(sourceContent, words)
	err = s.st.SaveLyric(ctx, store.Lyric{
		WordTiming: encodeWords(words),
		TrackID:    trackID, Source: source, RemoteID: remoteID,
		Synced: synced, Content: sourceContent,
		Translated:        decided,
		TranslationState:  legacyState,
		Origin:            origin,
		TranslationOrigin: translationOrigin,
		HistoryNote:       note,
		Model:             model,
		ManualBy:          manualBy,
		ManualAt:          manualAt,
		SourceLang:        sourceLang,
	})
	if err != nil {
		return writeFailed(err)
	}
	if translationContent != "" {
		saved, loadErr := s.st.Lyric(ctx, trackID)
		if loadErr != nil {
			return writeFailed(loadErr)
		}
		trOrigin := translationOrigin
		if trOrigin == "" {
			trOrigin = origin
		}
		if saved != nil {
			if err := s.st.SaveLyricTranslation(ctx, store.LyricTranslation{
				TrackID:       trackID,
				Lang:          translationLang,
				Content:       translationContent,
				State:         store.LyricTranslationReady,
				Origin:        trOrigin,
				SourceVersion: saved.Version,
			}); err != nil {
				return writeFailed(err)
			}
		}
	}
	return nil
}

// Shift accumulates deltaMs into the lyric's stored LRC [offset:...]
// adjustment, keeping base timestamps, word timing and the provider source
// untouched. It backs the player's offset control; the sidecar and cache are
// written together. Plain-text lyrics are rejected.
func (s *Service) Shift(ctx context.Context, trackID string, deltaMs int) (*store.Lyric, error) {
	if deltaMs < -60000 || deltaMs > 60000 {
		return nil, ErrOffsetOutOfRange
	}
	s.offsetMu.Lock()
	defer s.offsetMu.Unlock()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	current, err := s.getLocked(ctx, trackID)
	if err != nil {
		return nil, err
	}
	if current == nil || strings.TrimSpace(current.Content) == "" {
		return nil, ErrNoLyrics
	}
	if !current.Synced {
		return nil, ErrUnsyncedLyrics
	}
	if deltaMs != 0 {
		updated := AddOffset(current.Content, deltaMs)
		if updated != current.Content {
			words := DecodeWords(current.WordTiming)
			if err := s.saveLyricMetaLocked(ctx, trackID, updated, current.Source, current.RemoteID,
				current.Origin, current.TranslationOrigin, current.ManualBy, "",
				current.Translated, matchWords(updated, words)); err != nil {
				return nil, err
			}
		}
	}
	return s.st.Lyric(ctx, trackID)
}

// Get returns the stored lyrics, importing a sidecar the user just dropped in
// when the cache does not know about it yet.
func (s *Service) Get(ctx context.Context, trackID string) (*store.Lyric, error) {
	l, err := s.st.Lyric(ctx, trackID)
	if err != nil || l != nil {
		return l, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.getLocked(ctx, trackID)
}

// getLocked loads or sidecar-imports one track's lyric. Callers hold writeMu.
func (s *Service) getLocked(ctx context.Context, trackID string) (*store.Lyric, error) {
	l, err := s.st.Lyric(ctx, trackID)
	if err != nil || l != nil {
		return l, err
	}
	t, err := s.st.Track(ctx, trackID)
	if err != nil || t.FilePath == "" {
		return nil, err
	}
	found, err := s.importSidecarLocked(ctx, trackID, filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath)))
	if err != nil || !found {
		return nil, err
	}
	return s.st.Lyric(ctx, trackID)
}

// ImportSidecar caches a lyric sidecar sitting next to the audio. The scanner
// calls it for every file; a missing sidecar is not an error. LRC is used as
// is; a .ttml or Lyricsfile .yaml is converted to LRC first. Authoritative
// manual lyrics are never overwritten or downgraded by a scan import.
func (s *Service) ImportSidecar(ctx context.Context, trackID, audioPath string) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.importSidecarLocked(ctx, trackID, audioPath)
}

// importSidecarLocked is the unlocked implementation of ImportSidecar.
func (s *Service) importSidecarLocked(ctx context.Context, trackID, audioPath string) (bool, error) {
	paths := libraryfs.SidecarLyricPaths(audioPath)
	current, err := s.st.Lyric(ctx, trackID)
	if err != nil {
		return false, err
	}
	if current != nil && current.Origin == store.LyricOriginManual {
		for _, p := range paths {
			if data, readErr := os.ReadFile(p); readErr == nil && strings.TrimSpace(string(data)) != "" {
				return true, nil
			}
		}
		return false, nil
	}

	var (
		found   bool
		lastErr error
	)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		found = true
		parsed, parseErr := ParseInputWithSuffix(filepath.Ext(p), string(data))
		if parseErr != nil {
			lastErr = fmt.Errorf("%s: %w", filepath.Base(p), parseErr)
			continue
		}
		content := parsed.LRC
		if strings.TrimSpace(content) == "" {
			continue
		}
		if textutil.LooksCorruptedLyric(content) {
			// A sidecar that is already broken (replacement characters from an
			// earlier lossy conversion) cannot be repaired; ignore it so the
			// matcher can fetch a clean lyric instead.
			s.log.Warn("lyric sidecar looks corrupted, ignoring", "file", p)
			continue
		}
		content = textutil.StripReplacement(content)
		simplified := SimplifyLRC(content)
		if strings.EqualFold(filepath.Ext(p), ".lrc") && (!utf8.Valid(data) || simplified != content) {
			if err := WriteLRC(p, simplified); err != nil {
				return true, err
			}
		}
		content = simplified
		simplifyWords(content, parsed.Words)
		if current != nil {
			if current.Content == content && (len(parsed.Words) == 0 || encodeWords(parsed.Words) == current.WordTiming) {
				return true, nil
			}
			if len(parsed.Words) == 0 && current.WordTiming != "" {
				parsed.Words = matchWords(content, DecodeWords(current.WordTiming))
			}
			if err := s.st.ClearLyricOffsets(ctx, trackID); err != nil {
				return true, err
			}
		}
		return true, s.saveLyricMetaLocked(ctx, trackID, content, SourceFile, "",
			store.LyricOriginScraped, "", "", "", false, parsed.Words)
	}
	// A sidecar that exists but cannot be parsed must not make the scanner
	// forget cached lyrics; report it as found with the parse error. Corrupted
	// content is different: report nothing so a file-sourced cache is cleared
	// and the track is looked up again.
	if found && lastErr != nil {
		return true, lastErr
	}
	return false, nil
}

// ImportEmbedded stores lyrics that are carried in the audio file's own tags,
// when the track does not have lyrics yet (ID3 USLT/SYLT, Vorbis LYRICS, or the
// lyrics-XXX description some Chinese rippers write).
func (s *Service) ImportEmbedded(ctx context.Context, trackID, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	current, err := s.st.Lyric(ctx, trackID)
	if err != nil {
		return err
	}
	if current != nil && strings.TrimSpace(current.Content) != "" {
		return nil
	}
	parsed, err := ParseInput(text)
	if err != nil || strings.TrimSpace(parsed.LRC) == "" {
		return err
	}
	if textutil.LooksCorruptedLyric(parsed.LRC) {
		s.log.Warn("embedded lyrics look corrupted, ignoring", "id", trackID)
		return nil
	}
	return s.saveLyricMetaLocked(ctx, trackID, textutil.StripReplacement(parsed.LRC),
		SourceTag, "", originForSource(SourceTag), "", "", "", false, parsed.Words)
}

type sidecarBackup struct {
	path    string
	data    []byte
	mode    os.FileMode
	existed bool
}

func backupSidecar(path string) sidecarBackup {
	b := sidecarBackup{path: path}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return b
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return b
	}
	b.data, b.mode, b.existed = data, info.Mode().Perm(), true
	return b
}

func (b sidecarBackup) restore() error {
	if b.path == "" {
		return nil
	}
	if !b.existed {
		err := os.Remove(b.path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	if err := WriteLRC(b.path, string(b.data)); err != nil {
		return err
	}
	if b.mode != 0 {
		_ = os.Chmod(b.path, b.mode)
	}
	return nil
}

func writeSidecar(audioPath, content string) error {
	path := libraryfs.SidecarLyricPath(audioPath)
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return WriteLRC(path, content)
}

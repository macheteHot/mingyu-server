package lyric

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	settingTranslate        = "lyric.translate"
	settingProviderOrder    = "lyric.provider.order"
	settingProviderDisabled = "lyric.provider.disabled"

	// matchCandidates bounds how many candidate results one provider returns
	// when the matcher (rather than the admin page) asks.
	matchCandidates = 6
	// providerGap keeps the fallback providers at roughly one request per
	// second, which keeps local lookups and provider calls paced.
	providerGap = 900 * time.Millisecond
	// localWorkers bounds concurrent local-dump lookups. Writes still go through
	// the single SQLite writer, so a handful is enough to hide query latency.
	localWorkers = 4
	// autoBatch bounds one automatic online sweep when there is no local dump.
	// With the dump, the local lane has no bound and only onlineBatch tracks
	// per sweep are sent to plugin providers.
	autoBatch       = 80
	autoOnlineBatch = 200
)

// InstrumentalLRC is the fixed lyric for a track the provider marks as
// instrumental. Players show the line, and the matcher does not look further.
const InstrumentalLRC = "[00:00.00]纯音乐，请欣赏\n"

// SourceInstrumental records that the stored lyric is the fixed line above.
const SourceInstrumental = "instrumental"

// Source names written to lyric.source and track.lyric_source.
const (
	SourceFile      = "file"
	SourceManual    = "manual"
	SourceGenerated = "generated"
	SourceTag       = "tag"
)

// Result is one provider's answer. Content is LRC when the provider has
// timestamps and plain text otherwise.
type Result struct {
	Words    []WordLine `json:"words,omitempty"`
	Source   string     `json:"source"`
	RemoteID string     `json:"remoteId,omitempty"`
	Title    string     `json:"title,omitempty"`
	Artist   string     `json:"artist,omitempty"`
	Album    string     `json:"album,omitempty"`
	Duration int        `json:"duration"`
	Synced   bool       `json:"synced"`
	Exact    bool       `json:"exact"`
	Content  string     `json:"content"`
	// Local marks a result read from the LRCLIB SQLite dump. The worker skips
	// its rate-limit pause for those; no external request happened.
	Local bool `json:"-"`
	// Provider is the backend that produced this result (lrclib-local, lrclib,
	// plugin id or the owning source). It is persisted in the match history.
	Provider string `json:"-"`
	// Instrumental marks the fixed "pure music" lyric above.
	Instrumental bool `json:"-"`
}

// Query is the metadata used to find lyrics for a track.
type Query struct {
	SongID   string `json:"-"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration"`
}

// Provider is one online lyrics database.
type Provider interface {
	Name() string
	Search(ctx context.Context, q Query, limit int) ([]Result, error)
}

// ProviderInfo describes one available lyric source for the admin UI.
type ProviderInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"` // local | plugin
	Enabled bool   `json:"enabled"`
}

// Settings are the admin-controlled knobs, stored in the settings table.
type Settings struct {
	Translate bool           `json:"translate"`
	Providers []ProviderInfo `json:"providers"`

	providerOrder    []string
	providerDisabled map[string]bool
}

// Stats describe the background matcher. Counters cover the current or last run.
// Pending and PendingTranslate are filled in by the HTTP layer from the state
// counts.
type Stats struct {
	Running          bool              `json:"running"`
	Scanned          int               `json:"scanned"`
	Found            int               `json:"found"`
	Missing          int               `json:"missing"`
	Failed           int               `json:"failed"`
	Translated       int               `json:"translated"`
	TranslatedTotal  int               `json:"translatedTotal"`
	Shared           int               `json:"shared"`
	Replaced         int               `json:"replaced"`
	Kept             int               `json:"kept"`
	CurrentTitle     string            `json:"currentTitle,omitempty"`
	CurrentArtist    string            `json:"currentArtist,omitempty"`
	CurrentPhase     string            `json:"currentPhase,omitempty"`
	Pending          int               `json:"pending"`
	PendingTranslate int               `json:"pendingTranslate"`
	LastRun          string            `json:"lastRun,omitempty"`
	LastError        string            `json:"lastError,omitempty"`
	Cooldowns        map[string]string `json:"cooldowns,omitempty"`
}

// Service owns lyric lookup, the .lrc sidecars and the background queue.
type Service struct {
	st          *store.Store
	log         *slog.Logger
	libraryDir  string
	lrclibLocal *lrclibLocal

	// sourceLyrics asks the plugin source that owns a track for lyrics it
	// ships itself, when the source has that capability.
	sourceLyrics func(ctx context.Context, originType, originID, songID string) (string, error)

	// translator turns foreign lyrics into bilingual text. It is nil when no
	// model is configured; translation is then skipped and retried later.
	translator Translator

	// providersOverride replaces the online providers in tests.
	providersOverride []Provider

	// pluginMu guards pluginProviders contributed by HTTP plugins.
	pluginMu        sync.RWMutex
	pluginProviders []Provider
	pluginKey       []byte

	// writeMu serializes every lyric/content sidecar write so admin uploads,
	// matcher results, sidecar imports and background generation can never
	// interleave or overwrite a newer authoritative version.
	writeMu sync.Mutex

	mu           sync.Mutex
	running      bool
	stats        Stats
	lastRunAt    time.Time
	rematches    chan struct{}
	wake         chan struct{}
	backfillWake chan struct{}
	requestMu    sync.Mutex

	working map[string]bool

	// offsetMu serializes calibration vote updates and consensus sidecar
	// rewrites so concurrent votes cannot leave a stale [offset:] tag.
	offsetMu sync.Mutex

	// cooldowns remembers providers that asked us to back off (429/403).
	cooldownMu sync.Mutex
	cooldowns  map[string]time.Time
}

func New(st *store.Store, libraryDir string, log *slog.Logger) *Service {
	// The former global auto-backfill switch was removed: configuring/enabling
	// lyric providers is now the only switch. Drop its stale persisted key.
	if st != nil {
		_ = st.DeleteSetting(context.Background(), "lyric.auto")
	}
	return &Service{
		st:           st,
		log:          log,
		libraryDir:   libraryDir,
		working:      map[string]bool{},
		rematches:    make(chan struct{}, 1),
		wake:         make(chan struct{}, 1),
		backfillWake: make(chan struct{}, 1),
		cooldowns:    map[string]time.Time{},
	}
}

// SetSourceFetcher wires the online service's per-source lyric capability. The
// lyric package cannot import online (online imports lyric for downloads).
// SetLrclibLocalDB points the local matcher at a user-provided LRCLIB SQLite
// dump. The core never bundles or downloads the database; a missing file is
// ignored and online lyric plugins are used.
func (s *Service) SetLrclibLocalDB(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	s.lrclibLocal = newLrclibLocal(path, s.log)
	if s.log != nil {
		s.log.Info("lrclib local dump enabled", "path", path)
	}
}

// SetSourceFetcher wires the online service's per-source lyric capability. The
// lyric package cannot import online (online imports lyric for downloads).
func (s *Service) SetSourceFetcher(f func(ctx context.Context, originType, originID, songID string) (string, error)) {
	s.sourceLyrics = f
}

// SetTranslator wires the model used for bilingual lyrics.
func (s *Service) SetTranslator(t Translator) {
	s.translator = t
}

// Settings reads the admin settings, defaulting every switch to on.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var out Settings
	value, ok, err := s.st.Setting(ctx, settingTranslate)
	if err != nil {
		return out, err
	}
	out.Translate = !ok || value != "0"
	out.providerDisabled = map[string]bool{}
	if raw, ok, err := s.st.Setting(ctx, settingProviderOrder); err == nil && ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &out.providerOrder)
	}
	if raw, ok, err := s.st.Setting(ctx, settingProviderDisabled); err == nil && ok && raw != "" {
		var disabled []string
		if json.Unmarshal([]byte(raw), &disabled) == nil {
			for _, id := range disabled {
				out.providerDisabled[id] = true
			}
		}
	}
	out.Providers = s.ProviderInfos(out)
	return out, nil
}

func (s *Service) SaveSettings(ctx context.Context, settings Settings) error {
	translate := "1"
	if !settings.Translate {
		translate = "0"
	}
	if err := s.st.SetSetting(ctx, settingTranslate, translate); err != nil {
		return err
	}
	if settings.Providers != nil {
		order := make([]string, 0, len(settings.Providers))
		disabled := make([]string, 0)
		seen := map[string]bool{}
		for _, p := range settings.Providers {
			id := strings.TrimSpace(p.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			order = append(order, id)
			if !p.Enabled {
				disabled = append(disabled, id)
			}
		}
		orderJSON, _ := json.Marshal(order)
		disabledJSON, _ := json.Marshal(disabled)
		if err := s.st.SetSetting(ctx, settingProviderOrder, string(orderJSON)); err != nil {
			return err
		}
		if err := s.st.SetSetting(ctx, settingProviderDisabled, string(disabledJSON)); err != nil {
			return err
		}
	}
	s.signalBackfill()
	return nil
}

// ProviderInfos returns all available lyric sources ordered by the saved
// priority, with unknown/new providers appended in their natural order.
func (s *Service) ProviderInfos(settings Settings) []ProviderInfo {
	type entry struct {
		info ProviderInfo
	}
	var entries []entry
	if s.lrclibLocal != nil {
		entries = append(entries, entry{ProviderInfo{ID: "lrclib-local", Label: "LRCLIB 本地数据库", Kind: "local"}})
	}
	s.pluginMu.RLock()
	plugins := append([]Provider(nil), s.pluginProviders...)
	s.pluginMu.RUnlock()
	for _, p := range plugins {
		label := p.Name()
		if pp, ok := p.(*pluginProvider); ok && strings.TrimSpace(pp.label) != "" {
			label = pp.label
		}
		entries = append(entries, entry{ProviderInfo{ID: p.Name(), Label: label, Kind: "plugin"}})
	}
	byID := make(map[string]entry, len(entries))
	for _, e := range entries {
		byID[e.info.ID] = e
	}
	out := make([]ProviderInfo, 0, len(entries))
	added := map[string]bool{}
	for _, id := range settings.providerOrder {
		e, ok := byID[id]
		if !ok || added[id] {
			continue
		}
		added[id] = true
		e.info.Enabled = !settings.providerDisabled[id]
		out = append(out, e.info)
	}
	for _, e := range entries {
		if added[e.info.ID] {
			continue
		}
		e.info.Enabled = !settings.providerDisabled[e.info.ID]
		out = append(out, e.info)
	}
	return out
}

func (s *Service) providers(settings Settings) []Provider {
	if len(s.providersOverride) > 0 {
		return s.providersOverride
	}
	available := map[string]Provider{}
	if s.lrclibLocal != nil {
		available["lrclib-local"] = s.lrclibLocal
	}
	s.pluginMu.RLock()
	for _, p := range s.pluginProviders {
		available[p.Name()] = p
	}
	s.pluginMu.RUnlock()
	order := settings.providerOrder
	out := make([]Provider, 0, len(available))
	added := map[string]bool{}
	add := func(id string) {
		if added[id] || settings.providerDisabled[id] {
			return
		}
		if p, ok := available[id]; ok {
			added[id] = true
			out = append(out, p)
		}
	}
	for _, id := range order {
		add(id)
	}
	if _, ok := available["lrclib-local"]; ok {
		add("lrclib-local")
	}
	s.pluginMu.RLock()
	for _, p := range s.pluginProviders {
		add(p.Name())
	}
	s.pluginMu.RUnlock()
	return out
}

// Request records that a client asked for this track's lyrics. Never-tried and
// failed tracks are queued immediately; a "missing" track is retried at most
// once a week, so replaying it does not hammer the providers. A track with
// lyrics is still stamped so its pending translation moves up the queue.
func (s *Service) Request(ctx context.Context, trackID string) error {
	if trackID == "" {
		return nil
	}
	st, err := s.st.TrackState(ctx, trackID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	queued := false
	switch st.LyricState {
	case store.LyricNone, store.LyricFailed:
		if err := s.st.MarkLyricPending(ctx, trackID); err != nil {
			return err
		}
		queued = true
	case store.LyricMissing:
		last, _ := time.Parse(time.RFC3339, st.LyricRequestedAt)
		if st.LyricRequestedAt == "" || now.Sub(last) >= 7*24*time.Hour {
			if err := s.st.MarkLyricPending(ctx, trackID); err != nil {
				return err
			}
			queued = true
		}
	}
	if err := s.st.TouchLyricRequest(ctx, trackID, time.Minute); err != nil {
		return err
	}
	if queued {
		s.signalBackfill()
	}
	return nil
}

// Enqueue asks the background matcher to look this track up. A track that
// already has lyrics is left alone. Newly downloaded/cleaned tracks are
// implicitly demanded by the user who saved them, so Enqueue also stamps
// lyric_requested_at: the track jumps ahead of older background work even
// without a separate client lyrics request.
func (s *Service) Enqueue(ctx context.Context, trackID string) error {
	if err := s.st.MarkLyricPending(ctx, trackID); err != nil {
		return err
	}
	if err := s.st.TouchLyricRequest(ctx, trackID, 0); err != nil {
		return err
	}
	s.signalBackfill()
	return nil
}

// signalBackfill wakes the queue worker after a track is queued. Multiple
// notifications between runs coalesce into one buffered signal.
func (s *Service) signalBackfill() {
	if s == nil || s.backfillWake == nil {
		return
	}
	select {
	case s.backfillWake <- struct{}{}:
	default:
	}
}

// Share copies this track's lyrics to local duplicates that have none. Same
// sort title plus a duration inside the matcher's tolerance counts as the same
// song. It returns how many tracks were filled.
func (s *Service) Share(ctx context.Context, trackID string) int {
	track, err := s.st.Track(ctx, trackID)
	if err != nil {
		return 0
	}
	source, err := s.st.Lyric(ctx, trackID)
	if err != nil || source == nil || strings.TrimSpace(source.Content) == "" {
		return 0
	}
	shared := 0
	for _, sibling := range s.siblings(ctx, *track) {
		if existing, err := s.st.Lyric(ctx, sibling.ID); err == nil && existing != nil &&
			strings.TrimSpace(existing.Content) != "" {
			continue
		}
		if err := s.saveLyricMeta(ctx, sibling.ID, source.Content, source.Source, source.RemoteID,
			source.Origin, source.TranslationOrigin, "", "", source.Translated, DecodeWords(source.WordTiming)); err != nil {
			s.log.Warn("lyrics: share to duplicate", "id", sibling.ID, "err", err)
			continue
		}
		if copies, copyErr := s.st.LyricTranslations(ctx, source.TrackID); copyErr == nil && len(copies) > 0 {
			if saved, loadErr := s.st.Lyric(ctx, sibling.ID); loadErr == nil && saved != nil {
				for _, tr := range copies {
					tr.TrackID = sibling.ID
					tr.SourceVersion = saved.Version
					tr.CreatedAt, tr.UpdatedAt = "", ""
					if err := s.st.SaveLyricTranslation(ctx, tr); err != nil {
						s.log.Warn("lyrics: share translation", "id", sibling.ID, "lang", tr.Lang, "err", err)
					}
				}
			}
		}
		shared++
	}
	if shared > 0 {
		s.mu.Lock()
		s.stats.Shared += shared
		s.mu.Unlock()
		s.log.Info("lyrics: shared with duplicates", "id", trackID, "title", track.Title, "count", shared)
	}
	return shared
}

// siblings returns local files of the same song: identical sort title and a
// duration within the matcher's tolerance.
func (s *Service) siblings(ctx context.Context, t store.Track) []store.Track {
	if strings.TrimSpace(t.SortTitle) == "" {
		return nil
	}
	candidates, err := s.st.TracksBySortTitle(ctx, t.SortTitle, t.ID, 50)
	if err != nil {
		return nil
	}
	target := int(t.Duration + 0.5)
	out := candidates[:0]
	for _, candidate := range candidates {
		if durationMatches(target, int(candidate.Duration+0.5)) {
			out = append(out, candidate)
		}
	}
	return out
}

// findSiblingLyric returns a duplicate's lyrics, preferring a translated one.
func (s *Service) findSiblingLyric(ctx context.Context, t store.Track) *store.Lyric {
	var fallback *store.Lyric
	for _, sibling := range s.siblings(ctx, t) {
		stored, err := s.st.Lyric(ctx, sibling.ID)
		if err != nil || stored == nil || strings.TrimSpace(stored.Content) == "" {
			continue
		}
		if stored.Translated {
			return stored
		}
		if fallback == nil {
			fallback = stored
		}
	}
	return fallback
}

func (s *Service) findSiblingTranslated(ctx context.Context, t store.Track) *store.Lyric {
	for _, sibling := range s.siblings(ctx, t) {
		stored, err := s.st.Lyric(ctx, sibling.ID)
		if err != nil || stored == nil || !stored.Translated ||
			strings.TrimSpace(stored.Content) == "" {
			continue
		}
		return stored
	}
	return nil
}

// sameMainLayer reports whether two lyric texts share the same main layer, so a
// translation can be reused without overwriting different lyrics.
func sameMainLayer(a, b string) bool {
	mainA, _, _ := SplitLayers(a)
	mainB, _, _ := SplitLayers(b)
	if len(mainA) != len(mainB) {
		return false
	}
	for i := range mainA {
		if mainA[i].Start != mainB[i].Start || mainA[i].Value != mainB[i].Value {
			return false
		}
	}
	return true
}

// ForgetSidecar drops the cached copy after the scanner noticed the .lrc was
// deleted. It never touches the filesystem.
func (s *Service) ForgetSidecar(ctx context.Context, trackID string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.st.ClearLyric(ctx, trackID)
}

// Clear removes the cached lyrics and the sidecar file (admin action).
func (s *Service) Clear(ctx context.Context, trackID string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if t, err := s.st.Track(ctx, trackID); err == nil && t.FilePath != "" {
		audio := filepath.Join(s.libraryDir, filepath.FromSlash(t.FilePath))
		for _, p := range libraryfs.SidecarLyricPaths(audio) {
			_ = os.Remove(p)
		}
	}
	return s.st.ClearLyric(ctx, trackID)
}

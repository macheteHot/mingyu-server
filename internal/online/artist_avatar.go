package online

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/plugin"
)

const (
	artistAvatarTimeout     = 10 * time.Second
	maxArtistAvatarBytes    = 12 << 20
	artistAvatarPreviewTTL  = 10 * time.Minute
	maxArtistAvatarPreviews = 20
	artistCoverBatch        = 20
	artistCoverRetry        = 7 * 24 * time.Hour
	artistAvatarCooldown    = "artist.avatar:"
)

// ArtistAvatarCandidate is one plugin-supplied artist portrait shown in the
// admin avatar picker. The image bytes stay in the core preview store so they
// can be displayed and written without calling the plugin again.
type ArtistAvatarCandidate struct {
	Source      string `json:"source"`
	SourceLabel string `json:"sourceLabel"`
}

// ArtistAvatarPreview is returned by PreviewArtistAvatars. The admin confirms
// one candidate with ApplyArtistAvatar using the same token.
type ArtistAvatarPreview struct {
	Token      string                  `json:"token"`
	ArtistID   string                  `json:"artistId"`
	ArtistName string                  `json:"artistName"`
	Candidates []ArtistAvatarCandidate `json:"candidates"`
}

type artistAvatarCandidate struct {
	sourceID    string
	sourceLabel string
	jpeg        []byte
}

type pendingArtistAvatarPreview struct {
	artistID   string
	candidates []artistAvatarCandidate
	expires    time.Time
}

type artistAvatarPlugin struct {
	id    string
	label string
	cfg   plugin.Config
}

var (
	errArtistAvatarCooling = errors.New("歌手头像插件冷却中")
	errArtistCoverExists   = errors.New("歌手已有头像")
)

// artistAvatarPlugins returns enabled, healthy plugins that declare
// artist.avatar in configured order.
func (s *Service) artistAvatarPlugins() []artistAvatarPlugin {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	seen := map[string]bool{}
	var out []artistAvatarPlugin
	add := func(id string, rt *pluginRuntime) {
		if rt == nil || rt.err != nil || rt.needsConfig || !rt.cfg.Enabled || !rt.manifest.Has(plugin.CapArtistAvatar) {
			return
		}
		label := strings.TrimSpace(rt.manifest.Label)
		if label == "" {
			label = rt.manifest.ID
		}
		if label == "" {
			label = id
		}
		out = append(out, artistAvatarPlugin{id: id, label: label, cfg: rt.cfg})
	}
	for _, id := range s.pluginOrder {
		if _, ok := s.pluginRuntimes[id]; !ok {
			continue
		}
		seen[id] = true
		add(id, s.pluginRuntimes[id])
	}
	var rest []string
	for id := range s.pluginRuntimes {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Strings(rest)
	for _, id := range rest {
		add(id, s.pluginRuntimes[id])
	}
	return out
}

func artistAvatarCooldownKey(id string) string { return artistAvatarCooldown + id }

// splitArtistAliases parses the free-form aliases field saved in artist
// profiles into the comma-separated list sent to plugins.
func splitArtistAliases(raw, name string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', '、', '\n', '\r', '|':
			return true
		}
		return false
	})
	seen := map[string]bool{}
	name = strings.TrimSpace(name)
	if name != "" {
		seen[strings.ToLower(name)] = true
	}
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		alias := strings.TrimSpace(field)
		if alias == "" {
			continue
		}
		key := strings.ToLower(alias)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, alias)
	}
	return out
}

func (s *Service) fetchArtistAvatar(ctx context.Context, p artistAvatarPlugin, name string, aliases []string) ([]byte, error) {
	key := artistAvatarCooldownKey(p.id)
	if s.cooledDown(key) {
		return nil, errArtistAvatarCooling
	}
	callCtx, cancel := context.WithTimeout(ctx, artistAvatarTimeout)
	defer cancel()
	resp, err := pluginClientFor(callCtx, s, p.cfg).ArtistAvatar(callCtx, name, aliases)
	if err != nil {
		if pe, ok := plugin.AsError(err); ok && pe.Code == "rate_limited" {
			retry := pe.RetryAfter
			if retry <= 0 {
				retry = 90
			}
			s.setCooldown(key, time.Duration(retry)*time.Second)
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxArtistAvatarBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("头像为空")
	}
	if len(data) > maxArtistAvatarBytes {
		return nil, errors.New("头像文件过大")
	}
	jpeg, err := libraryfs.CoverJPEG(data, 2048)
	if err != nil {
		return nil, fmt.Errorf("头像图片无效: %w", err)
	}
	return jpeg, nil
}

// PreviewArtistAvatars queries every eligible plugin for the artist's avatar
// and stores the normalized JPEG candidates under a short-lived token.
func (s *Service) PreviewArtistAvatars(ctx context.Context, artistID string) (ArtistAvatarPreview, error) {
	if s == nil || s.store == nil {
		return ArtistAvatarPreview{}, errors.New("曲库不可用")
	}
	artistID = strings.TrimSpace(artistID)
	if artistID == "" {
		return ArtistAvatarPreview{}, errors.New("歌手不存在")
	}
	stats, err := s.store.ArtistStats(ctx, artistID)
	if err != nil || strings.TrimSpace(stats.Name) == "" {
		return ArtistAvatarPreview{}, errors.New("歌手不存在")
	}
	name := strings.TrimSpace(stats.Name)
	aliases := splitArtistAliases(stats.Aliases, name)
	plugins := s.artistAvatarPlugins()
	if len(plugins) == 0 {
		return ArtistAvatarPreview{}, errors.New("没有支持歌手头像的插件（插件需声明 artist.avatar）")
	}

	results := make([][]byte, len(plugins))
	errs := make([]error, len(plugins))
	var wg sync.WaitGroup
	for i, p := range plugins {
		wg.Add(1)
		go func(i int, p artistAvatarPlugin) {
			defer wg.Done()
			results[i], errs[i] = s.fetchArtistAvatar(ctx, p, name, aliases)
		}(i, p)
	}
	wg.Wait()

	var candidates []artistAvatarCandidate
	for i, p := range plugins {
		if errs[i] != nil {
			if s.log != nil && ctx.Err() == nil && !errors.Is(errs[i], errArtistAvatarCooling) {
				s.log.Debug("artist avatar lookup failed", "plugin", p.id, "artist", name, "err", errs[i])
			}
			continue
		}
		candidates = append(candidates, artistAvatarCandidate{
			sourceID: p.id, sourceLabel: p.label, jpeg: results[i],
		})
	}
	if len(candidates) == 0 {
		if err := ctx.Err(); err != nil {
			return ArtistAvatarPreview{}, err
		}
		return ArtistAvatarPreview{}, errors.New("没有找到可用的歌手头像")
	}
	token, err := s.storeArtistAvatarPreview(pendingArtistAvatarPreview{
		artistID: artistID, candidates: candidates, expires: time.Now().Add(artistAvatarPreviewTTL),
	})
	if err != nil {
		return ArtistAvatarPreview{}, err
	}
	public := make([]ArtistAvatarCandidate, 0, len(candidates))
	for _, c := range candidates {
		public = append(public, ArtistAvatarCandidate{Source: c.sourceID, SourceLabel: c.sourceLabel})
	}
	return ArtistAvatarPreview{
		Token: token, ArtistID: artistID, ArtistName: name, Candidates: public,
	}, nil
}

func (s *Service) storeArtistAvatarPreview(p pendingArtistAvatarPreview) (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	if s.avatarPreviews == nil {
		s.avatarPreviews = map[string]pendingArtistAvatarPreview{}
	}
	now := time.Now()
	for k, v := range s.avatarPreviews {
		if now.After(v.expires) {
			delete(s.avatarPreviews, k)
		}
	}
	if len(s.avatarPreviews) >= maxArtistAvatarPreviews {
		var oldestKey string
		var oldest time.Time
		for k, v := range s.avatarPreviews {
			if oldestKey == "" || v.expires.Before(oldest) {
				oldestKey, oldest = k, v.expires
			}
		}
		delete(s.avatarPreviews, oldestKey)
	}
	s.avatarPreviews[token] = p
	return token, nil
}

func (s *Service) lookupArtistAvatarPreview(token string) (pendingArtistAvatarPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return pendingArtistAvatarPreview{}, errors.New("请先查找歌手头像")
	}
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	p, ok := s.avatarPreviews[token]
	if !ok {
		return pendingArtistAvatarPreview{}, errors.New("头像预览已过期，请重新查找")
	}
	if time.Now().After(p.expires) {
		delete(s.avatarPreviews, token)
		return pendingArtistAvatarPreview{}, errors.New("头像预览已过期，请重新查找")
	}
	return p, nil
}

func (s *Service) takeArtistAvatarPreview(token string) (pendingArtistAvatarPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return pendingArtistAvatarPreview{}, errors.New("请先查找歌手头像")
	}
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	p, ok := s.avatarPreviews[token]
	if !ok {
		return pendingArtistAvatarPreview{}, errors.New("头像预览已过期，请重新查找")
	}
	delete(s.avatarPreviews, token)
	if time.Now().After(p.expires) {
		return pendingArtistAvatarPreview{}, errors.New("头像预览已过期，请重新查找")
	}
	return p, nil
}

// ArtistAvatarCandidate returns the normalized JPEG bytes for one candidate in
// a preview. The preview token is not consumed so the browser can show all
// cards before the admin picks one.
func (s *Service) ArtistAvatarCandidate(token string, index int) ([]byte, error) {
	p, err := s.lookupArtistAvatarPreview(token)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(p.candidates) {
		return nil, errors.New("头像候选不存在")
	}
	return p.candidates[index].jpeg, nil
}

// ApplyArtistAvatar consumes a preview and writes the selected candidate as
// the artist's cover image. Manual choices overwrite any existing portrait.
func (s *Service) ApplyArtistAvatar(ctx context.Context, artistID, token string, selection int) error {
	if s == nil || s.store == nil {
		return errors.New("曲库不可用")
	}
	artistID = strings.TrimSpace(artistID)
	if artistID == "" {
		return errors.New("歌手不存在")
	}
	p, err := s.takeArtistAvatarPreview(token)
	if err != nil {
		return err
	}
	if p.artistID != artistID {
		return errors.New("预览与歌手不匹配，请重新查找")
	}
	if selection < 0 || selection >= len(p.candidates) {
		return errors.New("无效的头像候选，请重新查找")
	}
	if _, err := s.store.Artist(ctx, artistID); err != nil {
		return errors.New("歌手不存在")
	}
	return s.saveArtistAvatarLocked(ctx, artistID, p.candidates[selection].jpeg, true)
}

// saveArtistAvatarLocked stores a validated JPEG as the artist portrait. When
// force is false an already-set cover wins, so automatic backfill never
// overwrites a manual upload.
func (s *Service) saveArtistAvatarLocked(ctx context.Context, artistID string, jpeg []byte, force bool) error {
	s.artistCoverMu.Lock()
	defer s.artistCoverMu.Unlock()
	if !force {
		cur, err := s.store.Artist(ctx, artistID)
		if err != nil {
			return err
		}
		if cur.CoverArtID != "" {
			return errArtistCoverExists
		}
	}
	coversDir := libraryfs.CoversDir(s.dataDir)
	if err := libraryfs.SaveCover(coversDir, artistID, jpeg); err != nil {
		return err
	}
	if err := s.store.SetArtistCover(ctx, artistID); err != nil {
		_ = os.Remove(libraryfs.CoverPath(coversDir, artistID))
		return err
	}
	_ = s.store.ClearArtistCoverAttempt(ctx, artistID)
	return nil
}

func (s *Service) backfillOneArtistAvatar(ctx context.Context, plugins []artistAvatarPlugin, artistID, name string, aliases []string) bool {
	for _, p := range plugins {
		if ctx.Err() != nil {
			return false
		}
		data, err := s.fetchArtistAvatar(ctx, p, name, aliases)
		if err != nil {
			if s.log != nil && !errors.Is(err, errArtistAvatarCooling) {
				s.log.Debug("artist avatar backfill plugin failed", "plugin", p.id, "artist", name, "err", err)
			}
			continue
		}
		if err := s.saveArtistAvatarLocked(ctx, artistID, data, false); err != nil {
			if errors.Is(err, errArtistCoverExists) {
				return false
			}
			if s.log != nil {
				s.log.Warn("artist avatar save failed", "artist", artistID, "err", err)
			}
			continue
		}
		return true
	}
	return false
}

// BackfillArtistCovers fills missing artist portraits by asking plugins that
// declare artist.avatar. Failed lookups are recorded so retries wait a week.
func (s *Service) BackfillArtistCovers(ctx context.Context, limit int) int {
	_, filled := s.backfillArtistCoversPage(ctx, limit)
	return filled
}

func (s *Service) backfillArtistCoversPage(ctx context.Context, limit int) (processed, filled int) {
	if s == nil || s.store == nil {
		return 0, 0
	}
	plugins := s.artistAvatarPlugins()
	if len(plugins) == 0 {
		return 0, 0
	}
	if limit <= 0 || limit > 100 {
		limit = artistCoverBatch
	}
	retryBefore := time.Now().Add(-artistCoverRetry).UTC().Format(time.RFC3339)
	artists, err := s.store.ArtistsNeedingCovers(ctx, retryBefore)
	if err != nil {
		if s.log != nil {
			s.log.Warn("listing artists needing covers failed", "err", err)
		}
		return 0, 0
	}
	for i, a := range artists {
		if i >= limit || ctx.Err() != nil {
			break
		}
		name := strings.TrimSpace(a.Name)
		aliasesRaw := ""
		if stats, err := s.store.ArtistStats(ctx, a.ID); err == nil {
			if v := strings.TrimSpace(stats.Name); v != "" {
				name = v
			}
			aliasesRaw = stats.Aliases
		}
		if name == "" {
			continue
		}
		processed++
		if s.backfillOneArtistAvatar(ctx, plugins, a.ID, name, splitArtistAliases(aliasesRaw, name)) {
			filled++
			continue
		}
		if ctx.Err() == nil {
			_ = s.store.MarkArtistCoverAttempt(ctx, a.ID)
		}
	}
	return processed, filled
}

// NotifyArtistCovers wakes the portrait worker when new or cleaned artists
// enter the library so their portraits do not wait for the periodic sweep.
func (s *Service) NotifyArtistCovers() {
	if s == nil || s.artistCoverNotify == nil {
		return
	}
	select {
	case s.artistCoverNotify <- struct{}{}:
	default:
	}
}

// RunArtistCovers drains the artist portrait queue. There is no timetable:
// startup and new/renamed/cleaned artists wake the worker, which processes
// eligible missing portraits until the queue is empty.
func (s *Service) RunArtistCovers(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.NotifyArtistCovers()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.artistCoverNotify:
			for ctx.Err() == nil {
				processed, filled := s.backfillArtistCoversPage(ctx, artistCoverBatch)
				if filled > 0 && s.log != nil {
					s.log.Info("artist avatar backfill", "filled", filled)
				}
				if processed == 0 {
					break
				}
			}
		}
	}
}

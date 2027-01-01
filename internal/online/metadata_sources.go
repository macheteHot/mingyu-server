package online

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	keyMetadataOrder    = "clean.metadata.order"
	keyMetadataDisabled = "clean.metadata.disabled"
)

// MetadataSource describes one plugin that implements metadata.search.
type MetadataSource struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

type metadataPrefs struct {
	order    []string
	disabled map[string]bool
}

func (s *Service) loadMetadataPrefs(ctx context.Context) metadataPrefs {
	prefs := metadataPrefs{disabled: map[string]bool{}}
	if s.store == nil {
		return prefs
	}
	if raw, ok, err := s.store.Setting(ctx, keyMetadataOrder); err == nil && ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &prefs.order)
	}
	if raw, ok, err := s.store.Setting(ctx, keyMetadataDisabled); err == nil && ok && raw != "" {
		var disabled []string
		if json.Unmarshal([]byte(raw), &disabled) == nil {
			for _, id := range disabled {
				prefs.disabled[id] = true
			}
		}
	}
	return prefs
}

// MetadataSources lists available metadata.search plugins in saved priority
// order. Newly installed plugins are appended at the end.
func (s *Service) MetadataSources(ctx context.Context) []MetadataSource {
	prefs := s.loadMetadataPrefs(ctx)
	type item struct {
		src MetadataSource
	}
	var items []MetadataSource
	s.pluginMu.RLock()
	for _, rt := range s.pluginRuntimes {
		if rt.err != nil || rt.needsConfig || rt.manifest.ID == "" || !rt.cfg.Enabled || !rt.manifest.Has(plugin.CapMetadataSearch) {
			continue
		}
		items = append(items, MetadataSource{ID: rt.manifest.ID, Label: rt.manifest.Label})
	}
	s.pluginMu.RUnlock()
	byID := make(map[string]MetadataSource, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	out := make([]MetadataSource, 0, len(items))
	added := map[string]bool{}
	for _, id := range prefs.order {
		it, ok := byID[id]
		if !ok || added[id] {
			continue
		}
		added[id] = true
		it.Enabled = !prefs.disabled[id]
		out = append(out, it)
	}
	for _, it := range items {
		if added[it.ID] {
			continue
		}
		it.Enabled = !prefs.disabled[it.ID]
		out = append(out, it)
	}
	return out
}

// SaveMetadataSources persists the enabled flag and priority order.
func (s *Service) SaveMetadataSources(ctx context.Context, sources []MetadataSource) error {
	if s.store == nil {
		return fmt.Errorf("no store")
	}
	order := make([]string, 0, len(sources))
	disabled := make([]string, 0)
	seen := map[string]bool{}
	for _, src := range sources {
		id := strings.TrimSpace(src.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		order = append(order, id)
		if !src.Enabled {
			disabled = append(disabled, id)
		}
	}
	orderJSON, _ := json.Marshal(order)
	disabledJSON, _ := json.Marshal(disabled)
	if err := s.store.SetSetting(ctx, keyMetadataOrder, string(orderJSON)); err != nil {
		return err
	}
	return s.store.SetSetting(ctx, keyMetadataDisabled, string(disabledJSON))
}

func (s *Service) enabledMetadataSources(ctx context.Context) []MetadataSource {
	var out []MetadataSource
	for _, src := range s.MetadataSources(ctx) {
		if src.Enabled {
			out = append(out, src)
		}
	}
	return out
}

// metadataLookup asks enabled metadata plugins in priority order. Returns the
// best matching result, or false when no source is configured/enabled or none
// matches; callers skip metadata enrichment in that case.
func (s *Service) metadataLookup(ctx context.Context, t store.Track, artist, title, album string) (plugin.MetadataResult, string, bool) {
	if s == nil || s.store == nil {
		return plugin.MetadataResult{}, "", false
	}
	artist = strings.TrimSpace(artist)
	title = strings.TrimSpace(title)
	if title == "" {
		return plugin.MetadataResult{}, "", false
	}
	for _, src := range s.enabledMetadataSources(ctx) {
		rt := s.pluginRuntime(src.ID)
		if rt == nil || rt.err != nil || rt.needsConfig {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		results, err := pluginClientFor(callCtx, s, rt.cfg).MetadataSearch(callCtx, t.ID, title, artist, album, int(t.Duration+0.5), 5)
		cancel()
		if err != nil || len(results) == 0 {
			continue
		}
		bestScore := 0
		var best plugin.MetadataResult
		lt, la := strings.ToLower(title), strings.ToLower(artist)
		for _, r := range results {
			score := 0
			rtLower := strings.ToLower(strings.TrimSpace(r.Title))
			if rtLower == lt {
				score += 4
			} else if strings.Contains(rtLower, lt) || strings.Contains(lt, rtLower) {
				score += 1
			}
			if la != "" {
				ra := strings.ToLower(strings.TrimSpace(r.Artist))
				if ra == la {
					score += 3
				} else if strings.Contains(ra, la) || strings.Contains(la, ra) {
					score += 1
				}
			}
			if score > bestScore {
				bestScore, best = score, r
			}
		}
		if bestScore > 0 {
			return best, src.ID, true
		}
	}
	return plugin.MetadataResult{}, "", false
}

// metadataCandidates queries every enabled metadata source and returns all
// matches in source priority order. Force-clean previews show these so the
// admin can pick the right one when a source returns multiple matches.
func (s *Service) metadataCandidates(ctx context.Context, t store.Track, artist, title, album string) []CleanMetadataCandidate {
	out := []CleanMetadataCandidate{}
	if s == nil || s.store == nil {
		return out
	}
	artist = strings.TrimSpace(artist)
	title = strings.TrimSpace(title)
	album = strings.TrimSpace(album)
	if title == "" && artist == "" && album == "" {
		return out
	}
	for _, src := range s.enabledMetadataSources(ctx) {
		rt := s.pluginRuntime(src.ID)
		if rt == nil || rt.err != nil || rt.needsConfig {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		results, err := pluginClientFor(callCtx, s, rt.cfg).MetadataSearch(callCtx, t.ID, title, artist, album, int(t.Duration+0.5), 5)
		cancel()
		if err != nil {
			continue
		}
		label := strings.TrimSpace(src.Label)
		if label == "" {
			label = src.ID
		}
		for _, r := range results {
			ct := clampRunes(strings.TrimSpace(r.Title), 200)
			ca := clampRunes(strings.TrimSpace(r.Artist), 200)
			if ct == "" && ca == "" {
				continue
			}
			cy := r.Year
			if cy < 0 || cy > 2100 {
				cy = 0
			}
			trackNo, discNo := r.TrackNumber, r.DiscNumber
			if trackNo < 0 || trackNo > 9999 {
				trackNo = 0
			}
			if discNo < 0 || discNo > 9999 {
				discNo = 0
			}
			dur := r.Duration
			if dur < 0 || dur > 86400 {
				dur = 0
			}
			out = append(out, CleanMetadataCandidate{
				Source:      src.ID,
				SourceLabel: label,
				ID:          clampRunes(strings.TrimSpace(r.ID), 200),
				Title:       ct,
				Artist:      ca,
				Album:       clampRunes(strings.TrimSpace(r.Album), 200),
				AlbumArtist: clampRunes(strings.TrimSpace(r.AlbumArtist), 200),
				Year:        cy,
				TrackNumber: trackNo,
				DiscNumber:  discNo,
				Duration:    dur,
				Genre:       clampRunes(strings.TrimSpace(r.Genre), 200),
				Label:       clampRunes(strings.TrimSpace(r.Label), 200),
				ISRC:        clampRunes(strings.TrimSpace(r.ISRC), 64),
				UPC:         clampRunes(strings.TrimSpace(r.UPC), 64),
				Language:    clampRunes(strings.TrimSpace(r.Language), 64),
				PageURL:     clampRunes(strings.TrimSpace(r.PageURL), 1000),
				CoverURL:    strings.TrimSpace(r.CoverURL),
				Lyrics:      clampRunes(strings.TrimSpace(r.Lyrics), 20000),
			})
			if len(out) >= 30 {
				return out
			}
		}
	}
	return out
}

// FetchMetadataCover downloads a metadata result cover through the source's
// proxy settings and returns normalized JPEG bytes for admin previews.
func (s *Service) FetchMetadataCover(ctx context.Context, sourceID, rawURL string) ([]byte, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("missing cover url")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("invalid cover url")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.httpClientForSource(reqCtx, strings.TrimSpace(sourceID), 15*time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cover HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil || len(data) == 0 {
		return nil, errors.New("cover is empty")
	}
	return libraryfs.CoverJPEG(data, 2048)
}

// saveMetadataCover downloads a metadata plugin's cover URL and stores it as
// the album cover unless the admin uploaded a custom cover.
func (s *Service) saveMetadataCover(ctx context.Context, sourceID, albumID, rawURL string) {
	if s == nil || s.store == nil || albumID == "" || strings.TrimSpace(rawURL) == "" {
		return
	}
	if s.store.AlbumCoverKind(ctx, albumID) == store.CoverUpload {
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.httpClientForSource(reqCtx, sourceID, 20*time.Second).Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil || len(data) == 0 {
		return
	}
	jpeg, err := libraryfs.CoverJPEG(data, 2048)
	if err != nil {
		return
	}
	coversDir := libraryfs.CoversDir(s.dataDir)
	if err := libraryfs.SaveCover(coversDir, albumID, jpeg); err != nil {
		s.log.Warn("metadata cover save failed", "album", albumID, "err", err)
		return
	}
	if err := s.store.SetAlbumCoverKind(ctx, albumID, store.CoverPlugin); err != nil {
		s.log.Warn("metadata cover kind", "album", albumID, "err", err)
	}
}

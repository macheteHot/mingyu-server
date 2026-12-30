package lyric

import (
	"context"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

type pluginProvider struct {
	cfg      plugin.Config
	label    string
	proxyFor func(ctx context.Context, name string) string
}

func (p *pluginProvider) Name() string { return p.cfg.ID }

func (p *pluginProvider) Search(ctx context.Context, q Query, limit int) ([]Result, error) {
	proxy := ""
	if p.proxyFor != nil {
		proxy = p.proxyFor(ctx, p.cfg.ID)
	}
	client := plugin.NewClient(p.cfg, proxy).WithTimeout(20 * time.Second)
	items, err := client.LyricsSearch(ctx, q.SongID, q.Title, q.Artist, q.Album, q.Duration, limit)
	if err != nil {
		if pe, ok := plugin.AsError(err); ok && pe.Code == "rate_limited" {
			wait := time.Duration(pe.RetryAfter) * time.Second
			if wait <= 0 {
				wait = 10 * time.Minute
			}
			return nil, &RateLimitError{Provider: p.cfg.ID, RetryAfter: wait, Err: err}
		}
		return nil, err
	}
	out := make([]Result, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.Content) == "" {
			continue
		}
		out = append(out, Result{
			Source:   p.cfg.ID,
			RemoteID: it.ID,
			Title:    it.Title,
			Artist:   it.Artist,
			Album:    it.Album,
			Duration: it.Duration,
			Synced:   it.Synced,
			Content:  it.Content,
			Provider: p.cfg.ID,
		})
	}
	return out, nil
}

// ReloadPlugins rebuilds the lyrics providers contributed by HTTP plugins.
func (s *Service) ReloadPlugins(ctx context.Context) {
	if s.st == nil {
		return
	}
	configs, err := plugin.LoadConfigs(ctx, s.st)
	if err != nil {
		if s.log != nil {
			s.log.Warn("loading lyric plugins failed", "err", err)
		}
		return
	}
	var providers []Provider
	for _, cfg := range configs {
		if !cfg.Enabled || strings.TrimSpace(cfg.BaseURL) == "" {
			continue
		}
		proxy := sourcecfg.ProxyFor(ctx, s.st, cfg.ID)
		client := plugin.NewClient(cfg, proxy).WithTimeout(12 * time.Second)
		m, err := client.Manifest(ctx)
		if err != nil {
			if s.log != nil {
				s.log.Warn("lyric plugin unavailable", "plugin", cfg.ID, "err", err)
			}
			continue
		}
		if !m.Has(plugin.CapLyricsSearch) {
			continue
		}
		if s.log != nil {
			s.log.Info("lyric plugin loaded", "plugin", m.ID, "label", m.Label)
		}
		providers = append(providers, &pluginProvider{
			cfg:   cfg,
			label: m.Label,
			proxyFor: func(ctx context.Context, name string) string {
				return sourcecfg.ProxyFor(ctx, s.st, name)
			},
		})
	}
	s.pluginMu.Lock()
	s.pluginProviders = providers
	s.pluginMu.Unlock()
}

// IsProvider reports whether name is a configured online lyrics provider.
func (s *Service) IsProvider(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	for _, p := range s.pluginProviders {
		if p.Name() == name {
			return true
		}
	}
	return false
}

package online

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/plugin"
	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

type pluginRuntime struct {
	cfg      plugin.Config
	manifest plugin.Manifest
	err      error
	source   *pluginSource
}

type PluginInfo struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Prefix       string   `json:"prefix"`
	Aliases      []string `json:"aliases,omitempty"`
	BaseURL      string   `json:"baseUrl"`
	TokenSet     bool     `json:"tokenSet"`
	Enabled      bool     `json:"enabled"`
	Capabilities []string `json:"capabilities"`
	URLPatterns  []string `json:"urlPatterns,omitempty"`
	SettingsURL  string   `json:"settingsUrl,omitempty"`
	Healthy      bool     `json:"healthy"`
	Status       string   `json:"status,omitempty"`
	Error        string   `json:"error,omitempty"`
}

type pluginSource struct {
	svc      *Service
	def      sourcecfg.Definition
	manifest plugin.Manifest
	cfg      plugin.Config

	metaMu sync.Mutex
	metas  map[string]plugin.Track
}

func (p *pluginSource) rawClient(ctx context.Context) *plugin.Client {
	return plugin.NewClient(p.cfg, p.svc.proxyForSource(ctx, p.def.Name))
}

// client retries any pending source.stored notifications once before making a
// new request to the plugin. Notifications that already succeeded are never
// retried again.
func (p *pluginSource) client(ctx context.Context) *plugin.Client {
	p.retryPendingStored(ctx)
	return p.rawClient(ctx)
}

func (p *pluginSource) retryPendingStored(ctx context.Context) {
	if p.svc == nil || !p.manifest.Has(plugin.CapSourceStored) {
		return
	}
	for _, id := range p.svc.pendingStoredIDs(p.def.Name) {
		if err := p.notifyStored(ctx, id); err != nil {
			if p.svc.log != nil {
				p.svc.log.Debug("retry source.stored failed", "source", p.def.Name, "id", id, "err", textutil.FirstLine(err.Error()))
			}
			continue
		}
		p.svc.markStoredDone(p.def.Name, id)
	}
}

func (p *pluginSource) remember(t plugin.Track) {
	if t.ID == "" {
		return
	}
	p.metaMu.Lock()
	defer p.metaMu.Unlock()
	if p.metas == nil {
		p.metas = map[string]plugin.Track{}
	}
	if len(p.metas) > 512 {
		p.metas = map[string]plugin.Track{}
	}
	p.metas[t.ID] = t
}

func (p *pluginSource) cached(id string) (plugin.Track, bool) {
	p.metaMu.Lock()
	defer p.metaMu.Unlock()
	t, ok := p.metas[id]
	return t, ok
}

func (p *pluginSource) toTrack(t plugin.Track) Track {
	p.remember(t)
	dur := t.Duration
	if dur < 0 {
		dur = 0
	}
	return Track{
		Source:      p.def.Name,
		Prefix:      p.def.Prefix,
		ID:          t.ID,
		Title:       strings.TrimSpace(t.Title),
		Uploader:    strings.TrimSpace(t.Artist),
		Album:       strings.TrimSpace(t.Album),
		Duration:    dur,
		Description: t.Description,
	}
}

func (p *pluginSource) Def() sourcecfg.Definition { return p.def }
func (p *pluginSource) Validate(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 4096 {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
func (p *pluginSource) ParseURL(string) (string, bool) { return "", false }
func (p *pluginSource) PageURL(id string) string {
	if t, ok := p.cached(id); ok {
		return t.PageURL
	}
	return ""
}

func (p *pluginSource) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	if !p.manifest.Has(plugin.CapSourceSearch) {
		return nil, fmt.Errorf("plugin: unsupported: %s has no source.search", p.def.Name)
	}
	if limit <= 0 {
		limit = 10
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tracks, err := p.client(ctx).Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Track, 0, len(tracks))
	for _, t := range tracks {
		if strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.Title) == "" {
			continue
		}
		out = append(out, p.toTrack(t))
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (p *pluginSource) Meta(ctx context.Context, id string) (Track, error) {
	if !p.manifest.Has(plugin.CapSourceMeta) {
		if t, ok := p.cached(id); ok {
			return p.toTrack(t), nil
		}
		return Track{}, fmt.Errorf("plugin: unsupported: %s has no source.meta", p.def.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	t, err := p.client(ctx).Meta(ctx, id)
	if err != nil {
		return Track{}, err
	}
	if strings.TrimSpace(t.ID) == "" {
		t.ID = id
	}
	if strings.TrimSpace(t.Title) == "" {
		return Track{}, errors.New("plugin: meta returned empty title")
	}
	return p.toTrack(t), nil
}

func (p *pluginSource) ResolveInfo(ctx context.Context, id string) (ResolveResult, error) {
	if !p.manifest.Has(plugin.CapSourceResolve) {
		return ResolveResult{}, fmt.Errorf("plugin: unsupported: %s has no source.resolve", p.def.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := p.client(ctx).Resolve(ctx, id)
	if err != nil {
		return ResolveResult{}, err
	}
	out := ResolveResult{URL: res.URL, Headers: res.Headers}
	if res.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, res.ExpiresAt); err == nil {
			out.ExpiresAt = t
		}
	}
	return out, nil
}

func (p *pluginSource) Resolve(ctx context.Context, id string) (string, error) {
	res, err := p.ResolveInfo(ctx, id)
	return res.URL, err
}

func (p *pluginSource) Pipe(ctx context.Context, w io.Writer, id string) error {
	if !p.manifest.Has(plugin.CapSourceStream) {
		return fmt.Errorf("plugin: unsupported: %s has no source.stream", p.def.Name)
	}
	resp, err := p.client(ctx).OpenStream(ctx, id, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	return err
}

func (p *pluginSource) Download(ctx context.Context, id, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var resolveErr error
	if p.manifest.Has(plugin.CapSourceResolve) {
		if err := p.downloadResolved(ctx, id, dir); err == nil {
			return nil
		} else {
			resolveErr = err
		}
	}
	if p.manifest.Has(plugin.CapSourceStream) {
		if err := p.downloadStream(ctx, id, dir); err == nil {
			return nil
		} else if resolveErr != nil {
			return errors.Join(resolveErr, err)
		} else {
			return err
		}
	}
	if resolveErr != nil {
		return resolveErr
	}
	return fmt.Errorf("plugin: unsupported: %s has no source.resolve or source.stream", p.def.Name)
}

func (p *pluginSource) downloadResolved(ctx context.Context, id, dir string) error {
	res, err := p.ResolveInfo(ctx, id)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range res.Headers {
		req.Header.Set(k, v)
	}
	resp, err := p.svc.httpClientForSource(ctx, p.def.Name, 0).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("resolved audio returned HTTP %d", resp.StatusCode)
	}
	ext := audioExt(resp.Header.Get("Content-Type"), res.URL)
	return writeDownloadedFile(resp.Body, dir, ext)
}

func (p *pluginSource) downloadStream(ctx context.Context, id, dir string) error {
	resp, err := p.client(ctx).OpenStream(ctx, id, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	ext := audioExt(resp.Header.Get("Content-Type"), "")
	return writeDownloadedFile(resp.Body, dir, ext)
}

func writeDownloadedFile(r io.Reader, dir, ext string) error {
	tmp := filepath.Join(dir, ".audio.part")
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "audio"+ext))
}

func audioExt(contentType, rawURL string) string {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch ct {
	case "audio/webm", "video/webm":
		return ".webm"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/mp4", "audio/aac", "video/mp4":
		return ".m4a"
	}
	if u, err := url.Parse(rawURL); err == nil {
		if ext := strings.ToLower(filepath.Ext(u.Path)); media.IsAudio(ext) {
			return ext
		}
	}
	return ".m4a"
}

func (p *pluginSource) FetchThumbnail(ctx context.Context, id, destBase string) error {
	if err := os.MkdirAll(filepath.Dir(destBase), 0o755); err != nil {
		return err
	}
	var (
		resp *http.Response
		err  error
	)
	if p.manifest.Has(plugin.CapSourceThumbnail) {
		resp, err = p.client(ctx).Thumbnail(ctx, id)
	} else {
		coverURL := ""
		if t, ok := p.cached(id); ok {
			coverURL = t.CoverURL
		} else if p.manifest.Has(plugin.CapSourceMeta) {
			if t, metaErr := p.Meta(ctx, id); metaErr == nil {
				if st, ok := p.cached(id); ok {
					coverURL = st.CoverURL
				}
				_ = t
			}
		}
		if coverURL == "" {
			return fmt.Errorf("plugin: no thumbnail for %s", id)
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, coverURL, nil)
		if reqErr != nil {
			return reqErr
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err = p.svc.httpClientForSource(ctx, p.def.Name, 30*time.Second).Do(req)
		if err == nil && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
			resp.Body.Close()
			err = fmt.Errorf("cover returned HTTP %d", resp.StatusCode)
		}
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	ext := imageExt(resp.Header.Get("Content-Type"))
	f, err := os.Create(destBase + ext)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxCover = 12 << 20
	if _, err := io.Copy(f, io.LimitReader(resp.Body, maxCover)); err != nil {
		return err
	}
	return nil
}

func imageExt(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0])) {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

// Artwork returns the cover URL from track metadata so the download pipeline
// can fetch and convert it like a built-in source.
func (p *pluginSource) Artwork(ctx context.Context, id string) (string, error) {
	if t, ok := p.cached(id); ok && t.CoverURL != "" {
		return t.CoverURL, nil
	}
	if !p.manifest.Has(plugin.CapSourceMeta) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	t, err := p.client(ctx).Meta(ctx, id)
	if err != nil {
		return "", err
	}
	p.remember(t)
	return t.CoverURL, nil
}

// Lyrics implements LyricProvider for plugins that ship lyrics with the track.
func (p *pluginSource) notifyStored(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.rawClient(ctx).NotifyStored(ctx, id)
}

func (p *pluginSource) NotifyStored(ctx context.Context, id string) error {
	if !p.manifest.Has(plugin.CapSourceStored) {
		return nil
	}
	return p.notifyStored(ctx, id)
}

func (p *pluginSource) Lyrics(ctx context.Context, id string) (string, error) {
	if !p.manifest.Has(plugin.CapSourceLyrics) {
		return "", fmt.Errorf("plugin: unsupported: %s has no source.lyrics", p.def.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := p.client(ctx).SourceLyrics(ctx, id)
	if err != nil {
		return "", err
	}
	return res.Content, nil
}

// ---------------------------------------------------------------------------
// registry / admin
// ---------------------------------------------------------------------------

func (s *Service) logPlugin(msg string, args ...any) {
	if s.log != nil {
		s.log.Info(msg, args...)
	}
}

func pluginClientFor(ctx context.Context, s *Service, cfg plugin.Config) *plugin.Client {
	return plugin.NewClient(cfg, s.proxyForSource(ctx, cfg.ID))
}

// ReloadPlugins re-reads plugin configs, fetches manifests, and rebuilds the
// HTTP source definitions and chains. Failures are isolated per plugin.
func (s *Service) ReloadPlugins(ctx context.Context) {
	if s.store == nil {
		return
	}
	configs, err := plugin.LoadConfigs(ctx, s.store)
	if err != nil {
		if s.log != nil {
			s.log.Warn("loading plugin configs failed", "err", err)
		}
		return
	}

	runtimes := make(map[string]*pluginRuntime, len(configs))
	var order []string
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, cfg := range configs {
		cfg.ID = strings.TrimSpace(cfg.ID)
		cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
		if cfg.ID == "" || cfg.BaseURL == "" {
			continue
		}
		order = append(order, cfg.ID)
		wg.Add(1)
		go func(cfg plugin.Config) {
			defer wg.Done()
			rt := &pluginRuntime{cfg: cfg}
			discoverCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			m, mErr := pluginClientFor(discoverCtx, s, cfg).Manifest(discoverCtx)
			if mErr != nil {
				rt.err = mErr
			} else {
				rt.manifest = m
				if cfg.ID != "" && m.ID != cfg.ID {
					rt.err = fmt.Errorf("manifest id %q does not match configured id %q", m.ID, cfg.ID)
				} else {
					healthCtx, healthCancel := context.WithTimeout(ctx, 5*time.Second)
					if hErr := pluginClientFor(healthCtx, s, cfg).Health(healthCtx); hErr != nil {
						rt.err = fmt.Errorf("health check failed: %w", hErr)
					}
					healthCancel()
				}
			}
			mu.Lock()
			runtimes[cfg.ID] = rt
			mu.Unlock()
		}(cfg)
	}
	wg.Wait()

	// Validate uniqueness against the other manifests. The first configured
	// plugin wins a conflicting prefix/alias.
	usedNames := map[string]bool{"local": true, "hint": true}
	usedPrefixes := map[string]bool{}
	var defs []sourcecfg.Definition
	for _, id := range order {
		rt := runtimes[id]
		if rt == nil {
			continue
		}
		m := rt.manifest
		if rt.err != nil {
			continue
		}
		if usedNames[strings.ToLower(m.ID)] {
			rt.err = fmt.Errorf("plugin id %q conflicts with an existing source", m.ID)
			continue
		}
		conflict := ""
		if usedPrefixes[strings.ToLower(m.Prefix)] {
			conflict = fmt.Sprintf("prefix %q is already in use", m.Prefix)
		}
		checkAliases := append([]string(nil), m.Aliases...)
		if conflict == "" {
			for _, a := range checkAliases {
				a = strings.ToLower(strings.TrimSpace(a))
				if a == "" {
					continue
				}
				if usedPrefixes[a] {
					conflict = fmt.Sprintf("alias %q is already in use", a)
					break
				}
			}
		}
		if conflict != "" {
			rt.err = errors.New(conflict)
			continue
		}
		usedNames[strings.ToLower(m.ID)] = true
		usedPrefixes[strings.ToLower(m.Prefix)] = true
		for _, a := range checkAliases {
			a = strings.ToLower(strings.TrimSpace(a))
			if a != "" {
				usedPrefixes[a] = true
			}
		}
		hasSource := false
		for _, c := range m.Capabilities {
			if strings.HasPrefix(c, "source.") {
				hasSource = true
				break
			}
		}
		if !hasSource || !rt.cfg.Enabled {
			continue
		}
		linkOnly := !m.Has(plugin.CapSourceSearch)
		def := sourcecfg.Definition{
			Name:        m.ID,
			Label:       m.Label,
			Prefix:      m.Prefix,
			Aliases:     append([]string(nil), m.Aliases...),
			URLPatterns: append([]string(nil), m.URLPatterns...),
			LinkOnly:    linkOnly,
			Plugin:      true,
		}
		rt.source = &pluginSource{
			svc:      s,
			def:      def,
			manifest: m,
			cfg:      rt.cfg,
			metas:    map[string]plugin.Track{},
		}
		defs = append(defs, def)
	}

	sourcecfg.SetDynamic(defs)
	if s.store != nil {
		var pairs []store.SourcePrefix
		for _, def := range defs {
			pairs = append(pairs, store.SourcePrefix{Prefix: def.Prefix, OriginType: def.Name, Primary: true})
			for _, a := range def.Aliases {
				if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
					pairs = append(pairs, store.SourcePrefix{Prefix: a, OriginType: def.Name})
				}
			}
		}
		if err := s.store.SyncSourcePrefixes(ctx, pairs); err != nil && s.log != nil {
			s.log.Warn("syncing source prefixes failed", "err", err)
		}
	}

	s.pluginMu.Lock()
	defer s.pluginMu.Unlock()
	for name, chain := range s.sources {
		if chain.Def().Plugin {
			delete(s.sources, name)
		}
	}
	for prefix, chain := range s.byPrefix {
		if chain.Def().Plugin {
			delete(s.byPrefix, prefix)
		}
	}
	s.pluginRuntimes = runtimes
	for _, def := range defs {
		rt := runtimes[def.Name]
		if rt == nil || rt.source == nil {
			continue
		}
		chain := newChain(rt.source, rt.source)
		s.sources[def.Name] = chain
		s.byPrefix[def.Prefix] = chain
		for _, a := range def.Aliases {
			if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
				s.byPrefix[a] = chain
			}
		}
	}
	for _, id := range order {
		rt := runtimes[id]
		if rt == nil {
			continue
		}
		if rt.err != nil {
			if s.log != nil {
				s.log.Warn("plugin unavailable", "plugin", id, "err", rt.err)
			}
		} else {
			s.logPlugin("plugin loaded", "plugin", rt.manifest.ID, "label", rt.manifest.Label,
				"prefix", rt.manifest.Prefix, "capabilities", rt.manifest.Capabilities)
		}
	}
}

// PluginInfos lists installed plugins with manifest and error state.
func (s *Service) PluginInfos() []PluginInfo {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	out := make([]PluginInfo, 0, len(s.pluginRuntimes))
	for _, rt := range s.pluginRuntimes {
		info := PluginInfo{
			ID:           rt.cfg.ID,
			BaseURL:      rt.cfg.BaseURL,
			TokenSet:     rt.cfg.Token != "",
			Enabled:      rt.cfg.Enabled,
			Label:        rt.cfg.ID,
			Capabilities: []string{},
		}
		if rt.manifest.ID != "" {
			info.ID = rt.manifest.ID
			info.Label = rt.manifest.Label
			info.Prefix = rt.manifest.Prefix
			info.Aliases = rt.manifest.Aliases
			info.Capabilities = rt.manifest.Capabilities
			info.URLPatterns = rt.manifest.URLPatterns
			info.SettingsURL = rt.manifest.SettingsURL
		}
		if rt.err != nil {
			info.Error = rt.err.Error()
			info.Status = "error"
		} else {
			info.Healthy = true
			info.Status = "ok"
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// PluginTarget returns the config and manifest for the settings UI proxy.
func (s *Service) PluginTarget(id string) (plugin.Config, plugin.Manifest, bool) {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	rt, ok := s.pluginRuntimes[id]
	if !ok || rt.err != nil {
		return plugin.Config{}, plugin.Manifest{}, false
	}
	return rt.cfg, rt.manifest, true
}

// UpsertPlugin validates the manifest, stores the config and reloads plugins.
// When editing an existing plugin an empty token keeps the stored token.
func (s *Service) UpsertPlugin(ctx context.Context, editID, baseURL, token string, enabled bool) (PluginInfo, error) {
	if s.store == nil {
		return PluginInfo{}, errors.New("no store")
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return PluginInfo{}, errors.New("base_url is required")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return PluginInfo{}, errors.New("base_url must be an http(s) URL")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return PluginInfo{}, errors.New("base_url must not include a query or fragment")
	}
	basePath := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(strings.ToLower(basePath), "/v1") {
		return PluginInfo{}, errors.New("base_url must not include /v1; use the path prefix before /v1 (for example https://example.com/mingyu)")
	}
	u.Path = basePath
	baseURL = strings.TrimRight(u.String(), "/")
	configs, err := plugin.LoadConfigs(ctx, s.store)
	if err != nil {
		return PluginInfo{}, err
	}
	editID = strings.TrimSpace(editID)
	if editID != "" && token == "" {
		for _, cfg := range configs {
			if cfg.ID == editID {
				token = cfg.Token
				break
			}
		}
	}
	candidate := plugin.Config{BaseURL: baseURL, Token: strings.TrimSpace(token), Enabled: enabled}
	discoverCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	clientCfg := candidate
	clientCfg.ID = editID
	m, err := pluginClientFor(discoverCtx, s, clientCfg).Manifest(discoverCtx)
	if err != nil {
		return PluginInfo{}, fmt.Errorf("reading manifest: %w", err)
	}
	if editID != "" && m.ID != editID {
		return PluginInfo{}, fmt.Errorf("manifest id %q does not match edited plugin %q", m.ID, editID)
	}
	candidate.ID = m.ID
	// Reject conflicts with other installed plugins.
	usedNames := map[string]bool{"local": true, "hint": true}
	usedPrefixes := map[string]bool{}
	for _, cfg := range configs {
		if cfg.ID == editID {
			continue
		}
		rt := s.pluginRuntime(cfg.ID)
		if rt == nil || rt.err != nil {
			usedNames[strings.ToLower(cfg.ID)] = true
			continue
		}
		usedNames[strings.ToLower(rt.manifest.ID)] = true
		usedPrefixes[strings.ToLower(rt.manifest.Prefix)] = true
		for _, a := range rt.manifest.Aliases {
			usedPrefixes[strings.ToLower(a)] = true
		}
	}
	if usedNames[strings.ToLower(m.ID)] {
		return PluginInfo{}, fmt.Errorf("plugin id %q is already in use", m.ID)
	}
	if usedPrefixes[strings.ToLower(m.Prefix)] {
		return PluginInfo{}, fmt.Errorf("prefix %q is already in use", m.Prefix)
	}
	for _, a := range m.Aliases {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" {
			continue
		}
		if usedPrefixes[a] {
			return PluginInfo{}, fmt.Errorf("alias %q is already in use", a)
		}
		usedPrefixes[a] = true
	}
	replaced := false
	for i := range configs {
		if configs[i].ID == m.ID {
			configs[i] = candidate
			replaced = true
			break
		}
	}
	if !replaced {
		configs = append(configs, candidate)
	}
	if err := plugin.SaveConfigs(ctx, s.store, configs); err != nil {
		return PluginInfo{}, err
	}
	s.ReloadPlugins(ctx)
	for _, info := range s.PluginInfos() {
		if info.ID == m.ID {
			return info, nil
		}
	}
	return PluginInfo{ID: m.ID, Label: m.Label, BaseURL: baseURL, Enabled: enabled}, nil
}

func (s *Service) pluginRuntime(id string) *pluginRuntime {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	return s.pluginRuntimes[id]
}

// CheckPlugin runs the plugin's configured health check URL and records the
// result so the admin list can reflect it immediately.
func (s *Service) CheckPlugin(ctx context.Context, id string) error {
	s.pluginMu.RLock()
	rt, ok := s.pluginRuntimes[id]
	if !ok {
		s.pluginMu.RUnlock()
		return errors.New("plugin not found")
	}
	cfg := rt.cfg
	s.pluginMu.RUnlock()
	checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err := pluginClientFor(checkCtx, s, cfg).Health(checkCtx)
	s.pluginMu.Lock()
	if cur, ok := s.pluginRuntimes[id]; ok {
		if err != nil {
			cur.err = fmt.Errorf("health check failed: %w", err)
		} else if cur.err != nil && strings.HasPrefix(cur.err.Error(), "health check failed:") {
			cur.err = nil
		}
	}
	s.pluginMu.Unlock()
	return err
}

// DeletePlugin removes a plugin config and reloads.
func (s *Service) DeletePlugin(ctx context.Context, id string) error {
	if s.store == nil {
		return errors.New("no store")
	}
	configs, err := plugin.LoadConfigs(ctx, s.store)
	if err != nil {
		return err
	}
	out := configs[:0]
	found := false
	for _, cfg := range configs {
		if cfg.ID == id {
			found = true
			continue
		}
		out = append(out, cfg)
	}
	if !found {
		return errors.New("plugin not found")
	}
	if err := plugin.SaveConfigs(ctx, s.store, out); err != nil {
		return err
	}
	s.ReloadPlugins(ctx)
	return nil
}

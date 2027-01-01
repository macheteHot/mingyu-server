package online

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/plugin"
)

// SetPluginKey configures the key used to encrypt password fields in plugin
// config_schema values at rest, then reloads plugins so stored configs are
// decrypted with the new key.
func (s *Service) SetPluginKey(key []byte) {
	if s == nil {
		return
	}
	s.pluginMu.Lock()
	s.pluginKey = append([]byte(nil), key...)
	s.pluginMu.Unlock()
	s.ReloadPlugins(context.Background())
}

func (s *Service) pluginSecretKey() []byte {
	s.pluginMu.RLock()
	defer s.pluginMu.RUnlock()
	return s.pluginKey
}

func (s *Service) pluginHealthResult(ctx context.Context, cfg plugin.Config) (plugin.HealthResult, error) {
	hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return pluginClientFor(hctx, s, cfg).HealthStatus(hctx)
}

// initAndCheckPlugin calls POST /v1/init with the effective config, then checks
// health. If health reports uninitialized it initializes once more and checks
// again; a second failure means the plugin is unavailable.
func (s *Service) initAndCheckPlugin(ctx context.Context, cfg plugin.Config, values map[string]any) error {
	clientCfg := cfg
	clientCfg.Config = values
	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	ierr := pluginClientFor(initCtx, s, clientCfg).Init(initCtx, values)
	cancel()
	if ierr != nil {
		return fmt.Errorf("plugin init failed: %w", ierr)
	}
	for attempt := 0; attempt < 2; attempt++ {
		res, herr := s.pluginHealthResult(ctx, clientCfg)
		if herr != nil {
			return fmt.Errorf("health check failed: %w", herr)
		}
		if res.OK {
			return nil
		}
		if attempt == 0 && res.Reason == plugin.HealthReasonUninitialized {
			initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			ierr := pluginClientFor(initCtx, s, clientCfg).Init(initCtx, values)
			cancel()
			if ierr != nil {
				return fmt.Errorf("plugin init failed: %w", ierr)
			}
			continue
		}
		msg := strings.TrimSpace(res.Message)
		if msg == "" {
			if res.Reason == plugin.HealthReasonUninitialized {
				msg = "plugin still uninitialized after init"
			} else {
				msg = "plugin health check returned ok=false"
			}
		}
		return fmt.Errorf("health check failed: %s", msg)
	}
	return nil
}

// preparePluginConfig decrypts and validates stored config_schema values and
// runs init/health. A plugin whose required config is missing is reported as
// needsConfig instead of an error; the admin UI shows the reminder and form.
func (s *Service) preparePluginConfig(ctx context.Context, cfg plugin.Config, m plugin.Manifest) (runtimeCfg plugin.Config, needsConfig bool, missing []string, err error) {
	runtimeCfg = cfg
	if !m.HasConfigSchema() {
		res, herr := s.pluginHealthResult(ctx, cfg)
		if herr != nil {
			return runtimeCfg, false, nil, fmt.Errorf("health check failed: %w", herr)
		}
		if !res.OK {
			if res.Reason == plugin.HealthReasonUninitialized {
				return runtimeCfg, true, nil, nil
			}
			msg := strings.TrimSpace(res.Message)
			if msg == "" {
				msg = "plugin health check returned ok=false"
			}
			return runtimeCfg, false, nil, fmt.Errorf("health check failed: %s", msg)
		}
		return runtimeCfg, false, nil, nil
	}
	plain, derr := plugin.DecryptConfig(m.ConfigSchema, cfg.Config, s.pluginSecretKey())
	if derr != nil {
		return runtimeCfg, false, nil, derr
	}
	effective, miss := plugin.EffectiveConfig(m.ConfigSchema, plain)
	runtimeCfg.Config = effective
	if len(miss) > 0 {
		return runtimeCfg, true, miss, nil
	}
	if ierr := s.initAndCheckPlugin(ctx, runtimeCfg, effective); ierr != nil {
		return runtimeCfg, false, nil, ierr
	}
	return runtimeCfg, false, nil, nil
}

// UpdatePluginConfig validates admin input against the manifest config_schema,
// calls POST /v1/init before persisting, and encrypts password fields at rest.
func (s *Service) UpdatePluginConfig(ctx context.Context, id string, input map[string]any) (PluginInfo, error) {
	if s.store == nil {
		return PluginInfo{}, errors.New("no store")
	}
	id = strings.TrimSpace(id)
	s.pluginMu.RLock()
	rt, ok := s.pluginRuntimes[id]
	var manifest plugin.Manifest
	if ok {
		manifest = rt.manifest
	}
	s.pluginMu.RUnlock()
	if !ok || manifest.ID == "" {
		return PluginInfo{}, errors.New("plugin not found")
	}
	if !manifest.HasConfigSchema() {
		return PluginInfo{}, errors.New("plugin does not declare config_schema")
	}
	configs, err := plugin.LoadConfigs(ctx, s.store)
	if err != nil {
		return PluginInfo{}, err
	}
	idx := -1
	for i := range configs {
		if configs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return PluginInfo{}, errors.New("plugin not found")
	}
	storedPlain, err := plugin.DecryptConfig(manifest.ConfigSchema, configs[idx].Config, s.pluginSecretKey())
	if err != nil {
		return PluginInfo{}, err
	}
	values, err := plugin.ApplyConfigInput(manifest.ConfigSchema, storedPlain, input)
	if err != nil {
		return PluginInfo{}, err
	}
	initCfg := configs[idx]
	initCfg.Config = values
	if err := s.initAndCheckPlugin(ctx, initCfg, values); err != nil {
		return PluginInfo{}, err
	}
	enc, err := plugin.EncryptConfig(manifest.ConfigSchema, values, s.pluginSecretKey())
	if err != nil {
		return PluginInfo{}, err
	}
	configs[idx].Config = enc
	if err := plugin.SaveConfigs(ctx, s.store, configs); err != nil {
		return PluginInfo{}, err
	}
	s.ReloadPlugins(ctx)
	for _, info := range s.PluginInfos() {
		if info.ID == id {
			return info, nil
		}
	}
	return PluginInfo{}, errors.New("plugin not found after save")
}

func (s *Service) pluginInfoFor(rt *pluginRuntime) PluginInfo {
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
		info.ConfigSchema = rt.manifest.ConfigSchema
		if len(rt.manifest.ConfigSchema) > 0 {
			values, missing := plugin.EffectiveConfig(rt.manifest.ConfigSchema, rt.cfg.Config)
			view := map[string]any{}
			var secrets []string
			for _, f := range rt.manifest.ConfigSchema {
				v, ok := values[f.Key]
				if !ok {
					continue
				}
				if f.Type == plugin.ConfigTypePassword {
					if str, ok := v.(string); ok && strings.TrimSpace(str) != "" {
						secrets = append(secrets, f.Key)
					}
					continue
				}
				view[f.Key] = v
			}
			if len(view) > 0 {
				info.Config = view
			}
			if len(secrets) > 0 {
				info.ConfigSecrets = secrets
			}
			if len(rt.missingConfig) > 0 {
				info.MissingConfig = append([]string(nil), rt.missingConfig...)
			} else if len(missing) > 0 {
				info.MissingConfig = missing
			}
		}
	}
	switch {
	case rt.needsConfig:
		info.Status = "needs_config"
		info.Healthy = false
	case rt.err != nil:
		info.Error = rt.err.Error()
		info.Status = "error"
	default:
		info.Healthy = true
		info.Status = "ok"
	}
	return info
}

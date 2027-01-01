package web

import (
	"io"
	"net/http"
	"net/url"
	"strings"
)

// handlePlugins lists, installs and updates HTTP plugins.
// Path: /api/admin/plugins
func (s *Server) handlePlugins(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"plugins": s.online.PluginInfos()})
	case http.MethodPost:
		var body struct {
			EditID  string `json:"editId"`
			BaseURL string `json:"baseUrl"`
			Token   string `json:"token"`
			Enabled *bool  `json:"enabled"`
		}
		if err := jsonDecode(w, r, 64<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		enabled := true
		if body.Enabled != nil {
			enabled = *body.Enabled
		}
		info, err := s.online.UpsertPlugin(r.Context(), body.EditID, body.BaseURL, body.Token, enabled)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.reloadLyricPlugins(r)
		writeJSON(w, http.StatusOK, map[string]any{"plugin": info, "plugins": s.online.PluginInfos()})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handlePluginsRefresh re-fetches every configured plugin's manifest and
// health so capability changes take effect without restarting the core.
func (s *Server) handlePluginsRefresh(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	s.online.ReloadPlugins(r.Context())
	s.reloadLyricPlugins(r)
	writeJSON(w, http.StatusOK, map[string]any{"plugins": s.online.PluginInfos()})
}

// handlePlugin deletes one plugin. Path: /api/admin/plugins/{id}
func (s *Server) handlePlugin(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.online == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/plugins/"), "/")
	if rest == "" || strings.Contains(rest, "//") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such endpoint"})
		return
	}
	if id, action, hasAction := strings.Cut(rest, "/"); hasAction {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		switch action {
		case "check":
			err := s.online.CheckPlugin(r.Context(), id)
			resp := map[string]any{"ok": err == nil, "plugins": s.online.PluginInfos()}
			if err != nil {
				resp["error"] = err.Error()
			}
			writeJSON(w, http.StatusOK, resp)
			return
		case "config":
			var body struct {
				Config map[string]any `json:"config"`
			}
			if err := jsonDecode(w, r, 256<<10, &body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			info, err := s.online.UpdatePluginConfig(r.Context(), id, body.Config)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			s.reloadLyricPlugins(r)
			writeJSON(w, http.StatusOK, map[string]any{"plugin": info, "plugins": s.online.PluginInfos()})
			return
		case "enabled":
			var body struct {
				Enabled *bool `json:"enabled"`
			}
			if err := jsonDecode(w, r, 4096, &body); err != nil || body.Enabled == nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enabled is required"})
				return
			}
			if err := s.online.SetPluginEnabled(r.Context(), id, *body.Enabled); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			s.reloadLyricPlugins(r)
			writeJSON(w, http.StatusOK, map[string]any{"plugins": s.online.PluginInfos()})
			return
		default:
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such endpoint"})
			return
		}
	}
	id := rest
	if r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if err := s.online.DeletePlugin(r.Context(), id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.reloadLyricPlugins(r)
	writeJSON(w, http.StatusOK, map[string]any{"plugins": s.online.PluginInfos()})
}

func (s *Server) reloadLyricPlugins(r *http.Request) {
	if s.lyrics != nil {
		s.lyrics.ReloadPlugins(r.Context())
	}
}

// handlePluginUI reverse-proxies a plugin's own settings page under
// /plugins/<id>/... so the plugin stays on the private network and the admin
// session is checked by the core. The plugin token is injected server-side.
func (s *Server) handlePluginUI(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if s.online == nil {
		http.Error(w, "online service unavailable", http.StatusServiceUnavailable)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/plugins/")
	id, suffix, _ := strings.Cut(rest, "/")
	cfg, manifest, ok := s.online.PluginTarget(id)
	if !ok || strings.TrimSpace(manifest.SettingsURL) == "" {
		http.NotFound(w, r)
		return
	}
	base, err := url.Parse(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil {
		http.Error(w, "invalid plugin target", http.StatusBadGateway)
		return
	}
	settings, err := url.Parse(manifest.SettingsURL)
	if err != nil {
		http.Error(w, "invalid plugin settings_url", http.StatusBadGateway)
		return
	}
	target := *base
	if settings.IsAbs() {
		target = *settings
	} else {
		target.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(settings.Path, "/")
		target.RawQuery = settings.RawQuery
	}
	target.Path = strings.TrimRight(target.Path, "/")
	if suffix != "" {
		target.Path += "/" + suffix
	}
	if strings.HasSuffix(r.URL.Path, "/") && !strings.HasSuffix(target.Path, "/") {
		target.Path += "/"
	}
	target.RawQuery = r.URL.RawQuery

	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		http.Error(w, "invalid plugin request", http.StatusBadGateway)
		return
	}
	for k, values := range r.Header {
		switch strings.ToLower(k) {
		case "cookie", "authorization", "host", "connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
			continue
		}
		for _, v := range values {
			outReq.Header.Add(k, v)
		}
	}
	if cfg.Token != "" {
		outReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	client := &http.Client{
		Timeout: 0,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(outReq)
	if err != nil {
		http.Error(w, "plugin settings page unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, values := range resp.Header {
		switch strings.ToLower(k) {
		case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade", "set-cookie":
			continue
		}
		for _, v := range values {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

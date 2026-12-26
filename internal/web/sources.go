package web

import (
	"context"
	"net/http"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

type sourceView struct {
	Name         string   `json:"name"`
	Label        string   `json:"label"`
	Prefix       string   `json:"prefix"`
	Enabled      bool     `json:"enabled"`
	Default      bool     `json:"default"`
	Proxy        string   `json:"proxy"`
	LinkOnly     bool     `json:"linkOnly"`
	Plugin       bool     `json:"plugin,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	SettingsURL  string   `json:"settingsUrl,omitempty"`
}

type sourcesView struct {
	Sources   []sourceView `json:"sources"`
	PerSource int          `json:"perSource"`
	RankMode  string       `json:"rankMode"`
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.sourcesView(r.Context()))
	case http.MethodPost:
		var body struct {
			Sources []struct {
				Name    string  `json:"name"`
				Enabled bool    `json:"enabled"`
				Proxy   *string `json:"proxy"`
			} `json:"sources"`
			Default   string `json:"default"`
			PerSource int    `json:"perSource"`
			RankMode  string `json:"rankMode"`
		}
		if err := jsonDecode(w, r, 64<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		cfg := sourcecfg.Load(r.Context(), s.store)
		for _, in := range body.Sources {
			if _, ok := sourcecfg.ByName(in.Name); !ok {
				continue
			}
			cfg.Enabled[in.Name] = in.Enabled
			if in.Proxy != nil {
				norm, err := sourcecfg.NormalizeProxy(*in.Proxy)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				cfg.Proxy[in.Name] = norm
			}
		}
		if body.Default != "" {
			if _, ok := sourcecfg.ByName(body.Default); !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "未知音源"})
				return
			}
			cfg.Default = body.Default
		}
		if body.PerSource > 0 {
			cfg.PerSource = body.PerSource
		}
		if body.RankMode != "" {
			cfg.RankMode = body.RankMode
		}
		if err := sourcecfg.Save(r.Context(), s.store, cfg); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save"})
			return
		}
		writeJSON(w, http.StatusOK, s.sourcesView(r.Context()))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) sourcesView(ctx context.Context) sourcesView {
	cfg := sourcecfg.Load(ctx, s.store)
	view := sourcesView{Sources: []sourceView{}, PerSource: cfg.PerSource, RankMode: cfg.RankMode}
	for _, def := range cfg.Ordered() {
		item := sourceView{
			Name:     def.Name,
			Label:    def.Label,
			Prefix:   def.Prefix,
			Enabled:  cfg.Enabled[def.Name],
			Default:  cfg.Default == def.Name,
			Proxy:    cfg.Proxy[def.Name],
			LinkOnly: def.LinkOnly,
			Plugin:   def.Plugin,
		}
		if def.Plugin && s.online != nil {
			if _, manifest, ok := s.online.PluginTarget(def.Name); ok {
				item.Capabilities = manifest.Capabilities
				if manifest.SettingsURL != "" {
					item.SettingsURL = "/plugins/" + def.Name + "/"
				}
			}
		}
		view.Sources = append(view.Sources, item)
	}
	return view
}

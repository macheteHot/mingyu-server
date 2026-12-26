// Package sourcecfg holds which music sources are enabled, the default source,
// per-source proxies and the per-source search budget.
package sourcecfg

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/macheteHot/mingyu-server/internal/store"
)

type Definition struct {
	Name   string // stored as track.origin_type
	Label  string
	Prefix string // virtual id prefix, e.g. yt
	// LinkOnly sources have no text search: they are reached only by a
	// prefix:id reference, so text searches skip them.
	LinkOnly bool
	// Aliases are extra search prefixes accepted for this source.
	Aliases []string
	// URLPatterns lists host patterns this source accepts ("*" = any URL).
	URLPatterns []string
	// Plugin marks a source contributed by an HTTP plugin.
	Plugin bool
}

var (
	dynamicMu sync.RWMutex
	dynamic   []Definition
)

// SetDynamic replaces the plugin-provided source definitions.
func SetDynamic(defs []Definition) {
	dynamicMu.Lock()
	defer dynamicMu.Unlock()
	dynamic = append([]Definition(nil), defs...)
}

// Dynamic returns a copy of the plugin-provided definitions.
func Dynamic() []Definition {
	dynamicMu.RLock()
	defer dynamicMu.RUnlock()
	return append([]Definition(nil), dynamic...)
}

// All returns the plugin-provided source definitions.
func All() []Definition {
	dynamicMu.RLock()
	defer dynamicMu.RUnlock()
	return append([]Definition(nil), dynamic...)
}

func isDynamicDef(name string) bool {
	dynamicMu.RLock()
	defer dynamicMu.RUnlock()
	for _, d := range dynamic {
		if d.Name == name {
			return true
		}
	}
	return false
}

type Settings struct {
	Enabled map[string]bool
	// Default is the starred source: it orders first in searches, ranking
	// prompts and the first-source fallback.
	Default   string
	Proxy     map[string]string // source name -> proxy URL, empty = direct
	PerSource int
	RankMode  string // "llm" or "order"
}

func Default() Settings {
	return Settings{
		Enabled:   map[string]bool{},
		Proxy:     map[string]string{},
		PerSource: 10,
		RankMode:  "llm",
	}
}

func ByName(name string) (Definition, bool) {
	for _, d := range All() {
		if d.Name == name {
			return d, true
		}
	}
	return Definition{}, false
}

// ByPrefix resolves a source prefix or alias. Matching is case-insensitive.
func ByPrefix(prefix string) (Definition, bool) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if prefix == "" {
		return Definition{}, false
	}
	for _, d := range All() {
		if d.Prefix == prefix {
			return d, true
		}
		for _, a := range d.Aliases {
			if strings.ToLower(a) == prefix {
				return d, true
			}
		}
	}
	return Definition{}, false
}

// ByNameOrAlias resolves a source name, prefix or alias.
func ByNameOrAlias(v string) (Definition, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return Definition{}, false
	}
	for _, d := range All() {
		if strings.ToLower(d.Name) == v {
			return d, true
		}
	}
	return ByPrefix(v)
}

const (
	keyDefault   = "source.default"
	keyPerSource = "search.persource"
	keyRankMode  = "search.rankmode"
)

func Load(ctx context.Context, st *store.Store) Settings {
	s := Default()
	get := func(k string) string {
		v, _, _ := st.Setting(ctx, k)
		return v
	}
	for _, d := range All() {
		if _, known := s.Enabled[d.Name]; !known {
			s.Enabled[d.Name] = true
		}
		if v := get("source." + d.Name + ".enabled"); v == "1" || v == "0" {
			s.Enabled[d.Name] = v == "1"
		}
		if v := get(ProxyKey(d.Name)); v != "" {
			if norm, err := NormalizeProxy(v); err == nil && norm != "" {
				s.Proxy[d.Name] = norm
			}
		}
	}
	if v := get(keyDefault); v != "" {
		if _, ok := ByName(v); ok {
			s.Default = v
		}
	} else {
		// Migrate the old explicit order: the lowest order was the first source.
		bestSet := false
		bestOrder := 0
		for _, d := range All() {
			v := get("source." + d.Name + ".order")
			if v == "" {
				continue
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				continue
			}
			if !bestSet || n < bestOrder {
				bestSet = true
				bestOrder = n
				s.Default = d.Name
			}
		}
	}
	if v := get(keyPerSource); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 25 {
			s.PerSource = n
		}
	}
	if v := get(keyRankMode); v == "llm" || v == "order" {
		s.RankMode = v
	}
	return s
}

// Preferred returns an empty name for automatic selection, including when an
// administrator has disabled the user's preferred source since it was saved.
func (s Settings) Preferred(ctx context.Context, st *store.Store, user string) string {
	if user != "" {
		name, _, _ := st.Setting(ctx, "search.source."+user)
		if d, ok := ByName(name); ok && !d.LinkOnly && s.Enabled[name] {
			return name
		}
	}
	return ""
}

func SetPreferred(ctx context.Context, st *store.Store, user, name string) error {
	if name != "" {
		d, ok := ByName(name)
		if !ok || d.LinkOnly || !Load(ctx, st).Enabled[name] {
			return errors.New("音源不可用")
		}
	}
	return st.SetSetting(ctx, "search.source."+user, name)
}

func Save(ctx context.Context, st *store.Store, s Settings) error {
	if _, ok := ByName(s.Default); !ok {
		s.Default = ""
	}
	defs := All()
	proxies := make(map[string]string, len(defs))
	for _, d := range defs {
		norm, err := NormalizeProxy(s.Proxy[d.Name])
		if err != nil {
			return err
		}
		proxies[d.Name] = norm
	}
	for _, d := range defs {
		enabled := "0"
		if s.Enabled[d.Name] {
			enabled = "1"
		}
		if err := st.SetSetting(ctx, "source."+d.Name+".enabled", enabled); err != nil {
			return err
		}
		if err := st.SetSetting(ctx, ProxyKey(d.Name), proxies[d.Name]); err != nil {
			return err
		}
	}
	if err := st.SetSetting(ctx, keyDefault, s.Default); err != nil {
		return err
	}
	if s.PerSource <= 0 || s.PerSource > 25 {
		s.PerSource = 10
	}
	if s.RankMode != "llm" && s.RankMode != "order" {
		s.RankMode = "order"
	}
	if err := st.SetSetting(ctx, keyPerSource, strconv.Itoa(s.PerSource)); err != nil {
		return err
	}
	return st.SetSetting(ctx, keyRankMode, s.RankMode)
}

// Ordered returns the source definitions with the default source first and the
// rest in their fixed definition order.
func (s Settings) Ordered() []Definition {
	defs := All()
	sort.SliceStable(defs, func(i, j int) bool {
		return defs[i].Name == s.Default && defs[j].Name != s.Default
	})
	return defs
}

// EnabledOrdered returns the enabled source names, default source first.
// Sources without a text search (link-only) are excluded: they never contribute
// search results, so they do not belong in ranking prompts either.
func (s Settings) EnabledOrdered() []string {
	var names []string
	for _, d := range s.Ordered() {
		if d.LinkOnly {
			continue
		}
		if s.Enabled[d.Name] {
			names = append(names, d.Name)
		}
	}
	return names
}

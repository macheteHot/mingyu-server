package online

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

// urlInText is deliberately ASCII-only so Chinese prose that follows a pasted
// link is not swallowed into the URL.
var urlInText = regexp.MustCompile(`https?://[A-Za-z0-9][A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]*`)

// extractURL returns the first http(s) URL in text, whether the text is only a
// URL or a sentence containing one.
func extractURL(text string) (string, bool) {
	m := urlInText.FindString(text)
	if m == "" {
		return "", false
	}
	m = strings.TrimRight(m, `.,;:!?)]}'"，。；：！？）】》`)
	u, err := url.Parse(m)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	return m, true
}

// matchURLSource routes a pasted URL to the most specific enabled plugin that
// declares a matching url_patterns entry. A host pattern matches the host and
// its subdomains; "*" matches any URL and only wins when no specific pattern
// matches. Ties follow the configured source priority order.
func (s *Service) matchURLSource(ctx context.Context, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", false
	}
	cfg := sourcecfg.Load(ctx, s.store)
	bestPrefix := ""
	bestScore := 0
	for _, def := range cfg.Ordered() {
		if !cfg.Enabled[def.Name] {
			continue
		}
		src := s.sourceByPrefix(def.Prefix)
		if src == nil {
			continue
		}
		for _, pattern := range src.Def().URLPatterns {
			pattern = strings.ToLower(strings.TrimSpace(pattern))
			if pattern == "" {
				continue
			}
			score := 0
			switch {
			case pattern == "*":
				score = 1
			default:
				p := strings.TrimPrefix(pattern, "*.")
				p = strings.TrimSuffix(p, "/")
				if p == "" {
					continue
				}
				if host == p {
					score = 100 + len(p)
				} else if strings.HasSuffix(host, "."+p) {
					score = 50 + len(p)
				}
			}
			if score > bestScore {
				bestScore = score
				bestPrefix = def.Prefix
			}
		}
	}
	if bestScore == 0 {
		return "", false
	}
	return bestPrefix, true
}

// directMatchURL handles a pasted URL, routing it to the best matching plugin
// and resolving it to the plugin's canonical locator when supported.
func (s *Service) directMatchURL(ctx context.Context, query string) ([]Track, bool) {
	raw, ok := extractURL(query)
	if !ok {
		return nil, false
	}
	prefix, ok := s.matchURLSource(ctx, raw)
	if !ok {
		return nil, false
	}
	return s.directMatchPrefix(ctx, prefix, raw)
}

func looksLikeURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// canonicalSourceID normalizes a pasted URL to the source's stable locator
// when the backend supports source.resolve. On failure it keeps the original
// value so legacy meta(URL) routing still works.
func (s *Service) canonicalSourceID(ctx context.Context, prefix, id string) string {
	id = strings.TrimSpace(id)
	if id == "" || !looksLikeURL(id) {
		return id
	}
	src := s.sourceByPrefix(prefix)
	if src == nil {
		return id
	}
	locator, err := src.ResolveURL(ctx, id)
	if err != nil || strings.TrimSpace(locator) == "" {
		if s.log != nil {
			s.log.Debug("source resolve failed", "prefix", prefix, "url", id, "err", err)
		}
		return id
	}
	return strings.TrimSpace(locator)
}

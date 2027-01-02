package textutil

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	artistFeatDelimiters = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring|with|\+|x)\s+`)
	artistFeatParen      = regexp.MustCompile(`(?i)[\(（\[【]\s*(?:feat\.?|ft\.?|featuring|with)\s+([^\)）\]】]+)[\)）\]】]`)
	artistHardDelimiters = regexp.MustCompile(`[、，；;＆×／]`)
)

// ArtistParts preserves display spelling and splits artist credits into
// individual performers. Chinese names split on common separators; Latin
// names keep ambiguous comma/ampersand bands (Simon & Garfunkel, Earth, Wind &
// Fire) and bare-letter slashes (AC/DC) intact unless the slash has spacing or
// one side is multi-word.
func ArtistParts(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	// "(Feat. 周杰伦)", "（feat. 郭富城 蔡依林）" and similar parenthetical
	// credits are separate performers, not part of the primary artist name.
	var featured []string
	for {
		match := artistFeatParen.FindStringSubmatch(name)
		if match == nil {
			break
		}
		if inner := strings.TrimSpace(match[1]); inner != "" {
			featured = append(featured, inner)
		}
		name = strings.TrimSpace(artistFeatParen.ReplaceAllString(name, " "))
	}
	if name == "" && len(featured) > 0 {
		name = strings.Join(featured, "、")
		featured = nil
	}
	hasHan := strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Han, r) })
	// Space-separated CJK names like "孙露 雷婷 张玮伽" are collaboration
	// credits; keep Latin names such as "Alan Walker" intact.
	if fields := strings.Fields(name); len(fields) > 1 {
		allHan := true
		for _, field := range fields {
			if !strings.ContainsFunc(field, func(r rune) bool { return unicode.Is(unicode.Han, r) }) ||
				strings.ContainsFunc(field, func(r rune) bool { return unicode.Is(unicode.Latin, r) }) {
				allHan = false
				break
			}
		}
		if allHan {
			out := dedupeArtistParts(fields)
			for _, feat := range featured {
				out = append(out, ArtistParts(feat)...)
			}
			return dedupeArtistParts(out)
		}
	}
	if hasHan {
		name = strings.ReplaceAll(name, "/", "、")
	}
	// Pull Latin-only comma/ampersand/slash pieces through conservatively.
	var normalized []string
	for _, chunk := range artistFeatDelimiters.Split(name, -1) {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		if hasHan {
			normalized = append(normalized, chunk)
			continue
		}
		normalized = append(normalized, splitLatinArtistChunk(chunk)...)
	}
	var out []string
	for _, chunk := range normalized {
		for _, part := range artistHardDelimiters.Split(chunk, -1) {
			part = strings.TrimSpace(part)
			// A Latin-only chunk containing '&' or ',' is preserved as a band.
			if part != "" {
				out = append(out, part)
			}
		}
	}
	// Chinese & comma are hard separators only when the credit contains Han.
	if hasHan {
		var expanded []string
		for _, chunk := range out {
			chunk = strings.ReplaceAll(chunk, "&", "、")
			chunk = strings.ReplaceAll(chunk, "＆", "、")
			for _, part := range strings.FieldsFunc(chunk, func(r rune) bool {
				return r == '、' || r == '，' || r == ',' || r == '&'
			}) {
				if v := strings.TrimSpace(part); v != "" {
					expanded = append(expanded, v)
				}
			}
		}
		out = expanded
	}
	for _, feat := range featured {
		out = append(out, ArtistParts(feat)...)
	}
	return dedupeArtistParts(out)
}

func dedupeArtistParts(parts []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(strings.Trim(part, " -–—|·"))
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, part)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func splitLatinArtistChunk(chunk string) []string {
	if !strings.ContainsAny(chunk, "/&,;") {
		return []string{chunk}
	}
	// A comma or ampersand in an all-Latin credit is usually part of one band
	// name; only split on slash when there is whitespace on either side or a
	// multi-word side (e.g. "Jay-Z/Linkin Park").
	var out []string
	for _, part := range strings.Split(chunk, "/") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	if len(out) <= 1 {
		return []string{chunk}
	}
	// AC/DC and similarly compact tokens stay together.
	compact := true
	for _, part := range out {
		if strings.ContainsFunc(part, unicode.IsSpace) {
			compact = false
			break
		}
	}
	if compact {
		return []string{chunk}
	}
	return out
}

func MusicKey(v string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, Simplify(v))
}

// ArtistKey compares complete credits as a set. Keep artist boundaries so
// two soloists cannot collide with one longer name. Never use as a label.
func ArtistKey(name string) string {
	var keys []string
	for _, part := range ArtistParts(name) {
		if k := MusicKey(part); k != "" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return strings.Join(slices.Compact(keys), "&")
}

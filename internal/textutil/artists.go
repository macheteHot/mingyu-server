package textutil

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var artistDelimiters = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|featuring|x)\s+|[&＆、，,;；×／]|\s+/\s+`)

// ArtistParts preserves display spelling. A bare slash between Latin letters
// may be part of a band name such as AC/DC.
func ArtistParts(name string) []string {
	name = strings.TrimSpace(name)
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		name = strings.ReplaceAll(name, "/", "、")
	}
	var out []string
	for _, part := range artistDelimiters.Split(name, -1) {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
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

package scanner

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// embeddedLyrics returns lyrics carried in the file's own tags: ID3 USLT/SYLT,
// Vorbis LYRICS, or the "lyrics-XXX" description some Chinese rippers write.
// ffprobe exposes them as plain tag keys.
func embeddedLyrics(tags map[string]string) string {
	for _, key := range []string{"syncedlyrics", "unsyncedlyrics", "lyrics"} {
		if text := lyricTagValue(tags[key]); text != "" {
			return text
		}
	}
	// Other keys such as "lyrics-eng" or "lyrics-XXX" carry the same text.
	keys := make([]string, 0, 4)
	for key := range tags {
		if strings.HasPrefix(key, "lyrics") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if text := lyricTagValue(tags[key]); text != "" {
			return text
		}
	}
	return ""
}

// lyricTagValue trims and caps a tag value. The cut is moved to a rune boundary
// so the result stays valid UTF-8.
func lyricTagValue(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	const limit = 128 << 10
	if len(text) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return text
}

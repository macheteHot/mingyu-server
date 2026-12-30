package lyric

import (
	"strings"
)

// SplitLayers separates stored lyrics into the main layer and a translation
// layer. Two shapes are understood:
//
//   - our merged LRC: an original line followed by a translation line with the
//     same timestamp;
//   - plain bilingual text: alternating original/translation lines.
//
// Lines are only treated as pairs when their scripts differ, so two genuine
// lines that happen to start at the same time stay in the main layer. synced
// reports whether the main layer carries timestamps.
func SplitLayers(content string) (main, translation []Line, synced bool) {
	timed := Lines(content)
	if len(timed) > 0 {
		main = make([]Line, 0, len(timed))
		for i := 0; i < len(timed); i++ {
			current := timed[i]
			if i+1 < len(timed) && timed[i+1].Start == current.Start &&
				scriptDiffers(current.Value, timed[i+1].Value) {
				main = append(main, current)
				translation = append(translation, timed[i+1])
				i++
				continue
			}
			main = append(main, current)
		}
		if len(translation) == 0 {
			translation = nil
		}
		return main, translation, true
	}

	texts := plainLines(content)
	for i := 0; i < len(texts); i++ {
		if i+1 < len(texts) && scriptDiffers(texts[i], texts[i+1]) {
			main = append(main, Line{Value: texts[i]})
			translation = append(translation, Line{Value: texts[i+1]})
			i++
			continue
		}
		main = append(main, Line{Value: texts[i]})
	}
	if len(translation) == 0 {
		translation = nil
	}
	return main, translation, false
}

// plainLines returns the non-empty text lines of untimed lyrics, dropping LRC
// metadata such as [ti:].
func plainLines(content string) []string {
	var out []string
	for _, raw := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || isMetaLine(trimmed) {
			continue
		}
		_, text := splitStamps(trimmed)
		if text == "" || isCreditLine(text) {
			continue
		}
		out = append(out, text)
	}
	return out
}

// MainLyrics strips translation lines while keeping the original text, LRC
// metadata and timing untouched. This is the fallback for clients that only
// understand one layer (the legacy getLyrics call).
func MainLyrics(content string) string {
	raw := strings.Split(strings.TrimRight(content, "\n"), "\n")
	out := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		line := raw[i]
		if prefix, text, ok := lineText(line); ok && i+1 < len(raw) {
			if nextPrefix, nextText, nextOK := lineText(raw[i+1]); nextOK &&
				prefix == nextPrefix && scriptDiffers(text, nextText) {
				// Skip the companion translation line.
				i++
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n") + "\n"
}

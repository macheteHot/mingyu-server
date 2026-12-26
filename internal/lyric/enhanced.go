package lyric

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// enhancedWordTag matches the inline timestamp used by enhanced LRC:
// [00:12.34]<00:12.34>字<00:12.56>词
var enhancedWordTag = regexp.MustCompile(`<(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?>`)

func stampPartsMs(minStr, secStr, fracStr string) int64 {
	min, _ := strconv.ParseInt(minStr, 10, 64)
	sec, _ := strconv.ParseInt(secStr, 10, 64)
	var ms int64
	switch len(fracStr) {
	case 1:
		ms, _ = strconv.ParseInt(fracStr, 10, 64)
		ms *= 100
	case 2:
		ms, _ = strconv.ParseInt(fracStr, 10, 64)
		ms *= 10
	case 3:
		ms, _ = strconv.ParseInt(fracStr, 10, 64)
	}
	return (min*60+sec)*1000 + ms
}

// parseEnhancedLRC parses line-level LRC with inline <mm:ss.xx> tags for each
// character/word. The returned LRC is plain line-level LRC; per-unit timings are
// kept in ParsedLyrics.Words and stored in lyric.word_timing.
func parseEnhancedLRC(raw string) (ParsedLyrics, error) {
	type parsedLine struct {
		line    Line
		words   []Word
		text    string
		lineEnd int64
		hasEnd  bool
	}
	var pending []parsedLine
	for _, rawLine := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(rawLine)
		if trim == "" || isMetaLine(trim) {
			continue
		}
		if loc := lrcStamp.FindStringSubmatchIndex(trim); loc == nil || loc[0] != 0 {
			continue
		}
		prefix, rest := splitStamps(trim)
		if strings.TrimSpace(rest) == "" {
			continue
		}
		lineMatches := lrcStamp.FindAllStringSubmatchIndex(prefix, -1)
		if len(lineMatches) == 0 {
			continue
		}
		lm := lrcStamp.FindStringSubmatch(prefix)
		if lm == nil {
			continue
		}
		lineStart := stampPartsMs(lm[1], lm[2], lm[3])
		_ = lineMatches
		tags := enhancedWordTag.FindAllStringSubmatchIndex(rest, -1)
		if len(tags) == 0 {
			continue
		}
		// Text before the first inline tag carries any speaker label such as
		// [Singer A]. Keep it in the line text and attach it to the first timed
		// unit so word timing still aligns with the stored LRC.
		leading := ""
		if tags[0][0] > 0 {
			leading = strings.TrimSpace(rest[:tags[0][0]])
		}
		var words []Word
		var text strings.Builder
		var lineEnd int64
		hasEnd := false
		for i, pos := range tags {
			tm := enhancedWordTag.FindStringSubmatch(rest[pos[0]:pos[1]])
			if tm == nil {
				continue
			}
			start := stampPartsMs(tm[1], tm[2], tm[3])
			end := len(rest)
			if i+1 < len(tags) {
				end = tags[i+1][0]
			}
			segment := rest[pos[1]:end]
			if i == 0 && leading != "" {
				segment = leading + segment
			}
			if strings.TrimSpace(segment) == "" {
				// A trailing empty tag marks the end of the final sustained
				// syllable: <...>来<00:32.50>
				if i == len(tags)-1 && len(words) > 0 {
					lineEnd = start
					hasEnd = true
				}
				continue
			}
			text.WriteString(segment)
			words = append(words, Word{Start: start, Text: segment})
		}
		value := strings.TrimSpace(text.String())
		if value == "" || len(words) == 0 {
			continue
		}
		pending = append(pending, parsedLine{
			line:    Line{Start: lineStart, Value: value},
			words:   words,
			text:    value,
			lineEnd: lineEnd,
			hasEnd:  hasEnd,
		})
	}
	if len(pending) == 0 {
		return ParsedLyrics{}, errors.New("未找到逐字时间轴")
	}
	lines := make([]Line, 0, len(pending))
	timing := make([]WordLine, 0, len(pending))
	for i, item := range pending {
		nextLineStart := int64(-1)
		if i+1 < len(pending) {
			nextLineStart = pending[i+1].line.Start
		}
		for j := range item.words {
			if j+1 < len(item.words) {
				end := item.words[j+1].Start
				if end <= item.words[j].Start {
					end = item.words[j].Start + 1
				}
				item.words[j].End = end
				continue
			}
			// Use an explicit trailing end tag when present. Otherwise keep the
			// last syllable of the line alive until the next line starts (or a
			// bounded fallback for long interludes) so sustained tails are not
			// cut off early.
			end := item.words[j].Start + 3000
			if item.hasEnd && item.lineEnd > item.words[j].Start {
				end = item.lineEnd
			} else if nextLineStart > item.words[j].Start {
				next := nextLineStart
				if next-item.words[j].Start > 8000 {
					next = item.words[j].Start + 8000
				}
				end = next
			}
			if end <= item.words[j].Start {
				end = item.words[j].Start + 1
			}
			item.words[j].End = end
		}
		aligned := alignWords(item.line.Value, item.words)
		if len(aligned) == 0 {
			continue
		}
		lines = append(lines, item.line)
		timing = append(timing, WordLine{Start: item.line.Start, Words: aligned})
	}
	if len(timing) == 0 {
		return ParsedLyrics{}, errors.New("未找到逐字时间轴")
	}
	return ParsedLyrics{
		Words:  timing,
		LRC:    layersToLRC(lines, nil, true),
		Synced: true,
		Format: "lrc",
	}, nil
}

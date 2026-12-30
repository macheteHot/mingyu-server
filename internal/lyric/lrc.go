// Package lyric resolves lyrics for library tracks, stores them as an .lrc
// sidecar next to the audio file, and keeps a queryable copy in SQLite.
package lyric

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Line is one lyric line with its start offset in milliseconds.
type Line struct {
	Start int64  `json:"start"`
	Value string `json:"value"`
}

// lrcStamp matches one LRC timestamp: [mm:ss], [mm:ss.xx] or [mm:ss.xxx]. The
// fraction may also be separated by a colon, which some editors write.
var lrcStamp = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)

// IsSynced reports whether the text carries LRC timestamps.
func IsSynced(content string) bool {
	return lrcStamp.MatchString(content)
}

// Normalize cleans line endings and a possible BOM, and reports whether the
// result is timed. It always ends with a single newline so the sidecar is
// friendly to diffing and to players that read line by line.
func Normalize(content string) (string, bool) {
	s := strings.TrimPrefix(content, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	return s + "\n", IsSynced(s)
}

// Lines converts LRC text into timed lines. Untimed lines (plain lyrics and
// metadata such as [ti:...]) are skipped; callers that need plain text should
// keep the raw content instead.
func Lines(content string) []Line {
	var out []Line
	for _, raw := range strings.Split(content, "\n") {
		matches := lrcStamp.FindAllStringSubmatchIndex(raw, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(raw[matches[len(matches)-1][1]:])
		if text == "" || isMetaLine(text) || isCreditLine(text) {
			continue
		}
		for _, m := range matches {
			min, _ := strconv.Atoi(raw[m[2]:m[3]])
			sec, _ := strconv.Atoi(raw[m[4]:m[5]])
			ms := 0
			if m[6] >= 0 {
				frac := raw[m[6]:m[7]]
				switch len(frac) {
				case 1:
					ms, _ = strconv.Atoi(frac)
					ms *= 100
				case 2:
					ms, _ = strconv.Atoi(frac)
					ms *= 10
				default:
					ms, _ = strconv.Atoi(frac[:3])
				}
			}
			out = append(out, Line{
				Start: int64(min*60+sec)*1000 + int64(ms),
				Value: text,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// PlainLine is the fallback for providers that only have untimed text: one
// line at offset zero, with the raw text trimmed.
func PlainLine(content string) Line {
	return Line{Start: 0, Value: strings.TrimSpace(content)}
}

// lrcOffsetLine matches a whole-line LRC offset metadata entry, used when
// rewriting the stored adjustment without touching any timestamp.
var lrcOffsetLine = regexp.MustCompile(`(?i)^\[offset:\s*([+-]?\d+)\s*\]$`)

var lrcOffsetTag = regexp.MustCompile(`(?i)\[offset:\s*([+-]?\d+)\s*\]`)

// OffsetMs returns the stored LRC [offset:...] adjustment in milliseconds.
// Positive values make lyrics appear later relative to the base timestamps.
func OffsetMs(content string) int64 {
	m := lrcOffsetTag.FindStringSubmatch(content)
	if len(m) != 2 {
		return 0
	}
	v, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// AddOffset accumulates deltaMs into the stored LRC [offset:...] metadata
// instead of moving timestamps. An existing sustained tag is updated in place;
// without one the tag is prepended. A zero total removes the tag.
func AddOffset(content string, deltaMs int) string {
	if deltaMs == 0 {
		return content
	}
	total := OffsetMs(content) + int64(deltaMs)
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines)+1)
	replaced := false
	for _, line := range lines {
		if lrcOffsetLine.MatchString(strings.TrimSpace(line)) {
			if !replaced {
				replaced = true
				if total != 0 {
					out = append(out, fmt.Sprintf("[offset:%+d]", total))
				}
			}
			continue
		}
		out = append(out, line)
	}
	if !replaced && total != 0 {
		out = append([]string{fmt.Sprintf("[offset:%+d]", total)}, out...)
	}
	return strings.Join(out, "\n")
}

// ShiftLRC moves every timestamp by deltaMs milliseconds, clamping at zero.
// Text and line order are untouched; fractions are rewritten as centiseconds,
// the format every player understands. Metadata tags such as [ti:…] or
// [ar:…] do not match the stamp pattern and are kept as they are.
func ShiftLRC(content string, deltaMs int) string {
	if deltaMs == 0 {
		return content
	}
	return lrcStamp.ReplaceAllStringFunc(content, func(stamp string) string {
		m := lrcStamp.FindStringSubmatch(stamp)
		min, _ := strconv.Atoi(m[1])
		sec, _ := strconv.Atoi(m[2])
		ms := 0
		if m[3] != "" {
			frac := m[3]
			switch len(frac) {
			case 1:
				ms, _ = strconv.Atoi(frac)
				ms *= 100
			case 2:
				ms, _ = strconv.Atoi(frac)
				ms *= 10
			default:
				ms, _ = strconv.Atoi(frac[:3])
			}
		}
		total := (min*60+sec)*1000 + ms + deltaMs
		// Round to the centisecond grid so repeated adjustments cannot drift.
		if total >= 0 {
			total = (total + 5) / 10 * 10
		}
		if total < 0 {
			total = 0
		}
		return fmt.Sprintf("[%02d:%02d.%02d]", total/60000, total%60000/1000, total%1000/10)
	})
}

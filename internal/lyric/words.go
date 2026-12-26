package lyric

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// All offsets are absolute media milliseconds. Start identifies the matching
// LRC line and may precede the first sung syllable.
type Word struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Text  string `json:"text"`
}
type WordLine struct {
	Start int64  `json:"start"`
	Words []Word `json:"words"`
}

func encodeWords(lines []WordLine) string {
	if len(lines) == 0 {
		return ""
	}
	b, _ := json.Marshal(lines)
	return string(b)
}
func DecodeWords(raw string) []WordLine {
	var lines []WordLine
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &lines)
	}
	return lines
}

var yrcLine = regexp.MustCompile(`(?m)^\[(\d{1,9}),(\d{1,9})\](.*)$`)
var yrcWord = regexp.MustCompile(`\((\d{1,9}),(\d{1,9}),\d+\)`)

func parseYRC(raw string) (ParsedLyrics, error) {
	var lines []Line
	var timing []WordLine
	for _, m := range yrcLine.FindAllStringSubmatch(raw, -1) {
		start, _ := strconv.ParseInt(m[1], 10, 64)
		line := m[3]
		matches := yrcWord.FindAllStringSubmatchIndex(line, -1)
		var words []Word
		var text strings.Builder
		for i, pos := range matches {
			end := len(line)
			if i+1 < len(matches) {
				end = matches[i+1][0]
			}
			part := line[pos[1]:end]
			text.WriteString(part)
			at, _ := strconv.ParseInt(line[pos[2]:pos[3]], 10, 64)
			duration, _ := strconv.ParseInt(line[pos[4]:pos[5]], 10, 64)
			if strings.TrimSpace(part) != "" {
				words = append(words, Word{at, at + max(1, duration), part})
			}
		}
		value := strings.TrimSpace(text.String())
		if value == "" {
			continue
		}
		lines = append(lines, Line{Start: start, Value: value})
		if w := alignWords(value, words); len(w) > 0 {
			timing = append(timing, WordLine{start, w})
		}
	}
	if len(timing) == 0 {
		return ParsedLyrics{}, errors.New("未找到逐字时间轴")
	}
	return ParsedLyrics{LRC: layersToLRC(lines, nil, true), Format: "yrc", Synced: true, Words: timing}, nil
}

// Reattach spaces and punctuation between timed spans. Keep the user's
// original text, including traditional characters, when enriching an LRC.
func alignWords(text string, words []Word) []Word {
	if len(words) == 0 {
		return nil
	}
	original := []rune(text)
	normal := []rune(strings.ToLower(textutil.Simplify(text)))
	if len(normal) != len(original) {
		return nil
	}
	skip := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) }
	cursor := 0
	out := make([]Word, 0, len(words))
	for _, w := range words {
		if w.Start < 0 || w.End <= w.Start || len(out) > 0 && w.Start < out[len(out)-1].Start {
			return nil
		}
		from := cursor
		for _, r := range strings.ToLower(textutil.Simplify(w.Text)) {
			if skip(r) {
				continue
			}
			for cursor < len(normal) && skip(normal[cursor]) {
				cursor++
			}
			if cursor >= len(normal) || normal[cursor] != r {
				return nil
			}
			cursor++
		}
		if cursor == from {
			continue
		}
		w.Text = string(original[from:cursor])
		out = append(out, w)
	}
	if len(out) == 0 {
		return nil
	}
	for _, r := range normal[cursor:] {
		if !skip(r) {
			return nil
		}
	}
	out[len(out)-1].Text += string(original[cursor:])
	return out
}

func matchWords(content string, candidates []WordLine) []WordLine {
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Start < candidates[j].Start })
	var out []WordLine
	var previous int64 = -1
	for _, line := range Lines(content) {
		if previous == line.Start {
			continue
		}
		previous = line.Start
		idx := sort.Search(len(candidates), func(i int) bool { return candidates[i].Start >= line.Start })
		// A repeated chorus can have identical adjacent lines. Match only the
		// nearest timestamp and never borrow the timing of an earlier repeat.
		if idx > 0 && (idx == len(candidates) || line.Start-candidates[idx-1].Start < candidates[idx].Start-line.Start) {
			idx--
		}
		c := candidates[idx]
		if c.Start < line.Start-1500 || c.Start > line.Start+1500 {
			continue
		}
		if words := alignWords(line.Value, c.Words); len(words) > 0 {
			out = append(out, WordLine{line.Start, words})
		}
	}
	return out
}

package lyric

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ttmlRawLine is one <p> element before language grouping.
type ttmlRawLine struct {
	translation string
	words       []Word
	text        string
	start       int64
	hasStart    bool
	lang        string
}

func parseTTMLInput(raw string) (ParsedLyrics, error) {
	layers, err := parseTTML(raw)
	if err != nil {
		return ParsedLyrics{}, err
	}
	main, translation := chooseLayers(layers)
	if len(main.Lines) == 0 {
		return ParsedLyrics{}, errors.New("TTML 中没有可用的歌词行")
	}
	var translated []Line
	if translation != nil {
		translated = translation.Lines
	}
	content := layersToLRC(main.Lines, translated, main.Synced)
	if strings.TrimSpace(content) == "" {
		return ParsedLyrics{}, errors.New("TTML 中没有可用的歌词文本")
	}
	return ParsedLyrics{LRC: content, Synced: main.Synced, Format: "ttml", Lang: main.Lang, Words: main.Words}, nil
}

// parseTTML reads line-level TTML (the shape Apple Music and lrc.red use):
// <p begin="...">text</p>, nested <span> runs and <br/> line breaks are
// flattened for LRC. Timed spans are also kept for the Web player.
// Several <div xml:lang="..."> layers are kept apart so a Chinese layer can be
// served as a translation.
func parseTTML(raw string) ([]Layer, error) {
	decoder := xml.NewDecoder(strings.NewReader(raw))
	decoder.Strict = false
	// The caller has already decoded legacy bytes to UTF-8 (ParseInput); accept
	// a remaining encoding declaration instead of failing on it.
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}

	var (
		inBody                           bool
		langStack                        []string
		current                          *ttmlRawLine
		text                             strings.Builder
		pieces                           []ttmlRawLine
		spanDepth, wordDepth, wordOffset int
		word                             Word
		skipDepth                        int
	)

	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("无法解析 TTML: %w", err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if t.Name.Local == "span" && current != nil && attribute(t, "role") == "x-translation" {
				var tr string
				if err := decoder.DecodeElement(&tr, &t); err != nil {
					return nil, err
				}
				current.translation = strings.TrimSpace(tr)
				continue
			}
			if t.Name.Local == "span" && attribute(t, "role") == "x-roman" {
				skipDepth = 1
				continue
			}
			switch strings.ToLower(t.Name.Local) {
			case "body":
				inBody = true
			case "tt", "div":
				lang := attribute(t, "lang")
				if lang == "" {
					lang = currentLang(langStack)
				}
				langStack = append(langStack, lang)
			case "p":
				if !inBody || current != nil {
					continue
				}
				line := ttmlRawLine{lang: attribute(t, "lang")}
				if line.lang == "" {
					line.lang = currentLang(langStack)
				}
				if start, ok := parseTTMLTime(attribute(t, "begin")); ok {
					line.start, line.hasStart = start, true
				}
				current = &line
				spanDepth, wordDepth = 0, 0
				text.Reset()
			case "span":
				if current == nil {
					continue
				}
				spanDepth++
				start, ok := parseTTMLTime(attribute(t, "begin"))
				if !ok || start < 0 {
					continue
				}
				if !current.hasStart {
					current.start, current.hasStart = start, true
				}
				end, ok := parseTTMLTime(attribute(t, "end"))
				if !ok {
					if d, valid := parseTTMLTime(attribute(t, "dur")); valid {
						end = start + d
					}
				}
				if end > start {
					word = Word{Start: start, End: end}
					wordDepth = spanDepth
					wordOffset = text.Len()
				}
			case "br":
				if current != nil {
					text.WriteByte('\n')
				}
			}
		case xml.CharData:
			if current != nil && skipDepth == 0 {
				if strings.Contains(string(t), "\n") && strings.TrimSpace(string(t)) == "" {
					continue
				}
				text.WriteString(strings.ReplaceAll(string(t), "\n", " "))
			}
		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			switch strings.ToLower(t.Name.Local) {
			case "span":
				if current == nil {
					continue
				}
				if wordDepth == spanDepth && wordDepth > 0 {
					word.Text = text.String()[wordOffset:]
					if strings.TrimSpace(word.Text) != "" {
						current.words = append(current.words, word)
					}
					wordDepth = 0
				}
				spanDepth--
			case "p":
				if current == nil {
					continue
				}
				// A <p> may contain <br/> breaks; LRC has one line per entry, so
				// split the text and keep the same start on each piece.
				for _, part := range strings.Split(collapseTTMLText(text.String()), "\n") {
					part = strings.TrimSpace(part)
					if part == "" {
						continue
					}
					piece := *current
					piece.text = part
					pieces = append(pieces, piece)
				}
				current = nil
			case "tt", "div":
				if len(langStack) > 0 {
					langStack = langStack[:len(langStack)-1]
				}
			case "body":
				inBody = false
			}
		}
	}

	if len(pieces) == 0 {
		return nil, errors.New("TTML 中没有 <p> 歌词行")
	}

	order := make([]string, 0, 2)
	grouped := map[string][]ttmlRawLine{}
	for _, piece := range pieces {
		lang := normalizeLang(piece.lang)
		if _, ok := grouped[lang]; !ok {
			order = append(order, lang)
		}
		grouped[lang] = append(grouped[lang], piece)
	}

	layers := make([]Layer, 0, len(order))
	for _, lang := range order {
		raw := grouped[lang]
		synced := true
		for _, piece := range raw {
			if !piece.hasStart {
				synced = false
				break
			}
		}
		lines := make([]Line, 0, len(raw))
		var words []WordLine
		for _, piece := range raw {
			line := Line{Value: piece.text}
			if synced {
				line.Start = piece.start
				if w := alignWords(piece.text, piece.words); len(w) > 0 {
					words = append(words, WordLine{Start: piece.start, Words: w})
				}
			}
			lines = append(lines, line)
			if piece.translation != "" {
				lines = append(lines, Line{Start: line.Start, Value: piece.translation})
			}
		}
		if synced {
			sortLines(lines)
		}
		layers = append(layers, Layer{Lang: lang, Lines: lines, Synced: synced, Words: words})
	}
	return layers, nil
}

func attribute(t xml.StartElement, name string) string {
	for _, attr := range t.Attr {
		if strings.EqualFold(attr.Name.Local, name) {
			return strings.TrimSpace(attr.Value)
		}
	}
	return ""
}

func currentLang(stack []string) string {
	if len(stack) == 0 {
		return ""
	}
	return stack[len(stack)-1]
}

func normalizeLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	lang = strings.ReplaceAll(lang, "_", "-")
	if lang == "" {
		return "und"
	}
	return lang
}

// collapseTTMLText removes indentation whitespace while keeping explicit <br/>
// breaks and single spaces between words.
func collapseTTMLText(s string) string {
	parts := strings.Split(s, "\n")
	for i := range parts {
		parts[i] = strings.Join(strings.Fields(parts[i]), " ")
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// parseTTMLTime accepts clock time (hh:mm:ss.mmm, mm:ss.mmm, hh:mm:ss:ff at
// 30fps) and offset time (12.5s, 250ms).
func parseTTMLTime(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	lower := strings.ToLower(value)
	switch {
	case strings.HasSuffix(lower, "ms"):
		n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(lower, "ms")), 64)
		if err != nil {
			return 0, false
		}
		return int64(n + 0.5), true
	case strings.HasSuffix(lower, "h"):
		n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(lower, "h")), 64)
		if err != nil {
			return 0, false
		}
		return int64(n*3600*1000 + 0.5), true
	case strings.HasSuffix(lower, "s"):
		n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(lower, "s")), 64)
		if err != nil {
			return 0, false
		}
		return int64(n*1000 + 0.5), true
	}

	if !strings.Contains(value, ":") {
		n, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return 0, false
		}
		return int64(n*1000 + 0.5), true
	}

	parts := strings.Split(value, ":")
	var hours, minutes int64
	var seconds float64
	var err error
	switch len(parts) {
	case 2: // mm:ss(.mmm)
		if minutes, err = strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64); err != nil {
			return 0, false
		}
		seconds, err = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	case 3: // hh:mm:ss(.mmm)
		if hours, err = strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64); err != nil {
			return 0, false
		}
		if minutes, err = strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64); err != nil {
			return 0, false
		}
		seconds, err = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	case 4: // hh:mm:ss:ff, frames at 30fps
		if hours, err = strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64); err != nil {
			return 0, false
		}
		if minutes, err = strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64); err != nil {
			return 0, false
		}
		if seconds, err = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err != nil {
			return 0, false
		}
		frames, frameErr := strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
		if frameErr != nil {
			return 0, false
		}
		seconds += float64(frames) / 30
	default:
		return 0, false
	}
	if err != nil {
		return 0, false
	}
	ms := (hours*3600+minutes*60)*1000 + int64(seconds*1000+0.5)
	return ms, true
}

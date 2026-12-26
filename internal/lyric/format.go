package lyric

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// Layer is one language layer of a structured lyric document.
type Layer struct {
	Words  []WordLine
	Lang   string
	Lines  []Line
	Synced bool
}

// ParsedLyrics is the result of converting any supported input format.
type ParsedLyrics struct {
	Words  []WordLine
	LRC    string
	Synced bool
	Format string // "lrc", "plain", "ttml" or "yaml"
	Lang   string
}

// ParseInput sniffs the format of raw lyric text (upload, API, sidecar) and
// converts it to the LRC text we store. TTML and Lyricsfile YAML are accepted
// alongside LRC and plain text.
func ParseInput(raw string) (ParsedLyrics, error) {
	// Sidecar LRCs from Windows rips are often GBK; decode before parsing so a
	// mojibake file is not cached as-is.
	raw = textutil.CleanText(raw)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedLyrics{}, errors.New("歌词内容为空")
	}
	if looksTTML(trimmed) {
		return parseTTMLInput(trimmed)
	}
	if yrcLine.MatchString(trimmed) {
		return parseYRC(trimmed)
	}
	if enhancedWordTag.MatchString(trimmed) {
		return parseEnhancedLRC(raw)
	}
	if looksLyricsfile(trimmed) {
		return parseLyricsfileInput(trimmed)
	}
	return parseLXRCInput(raw), nil
}

// ParseInputWithSuffix dispatches on a known file extension. A sidecar named
// .ttml must contain valid TTML; falling back to "plain text" for it would
// cache a file the player cannot use.
func ParseInputWithSuffix(suffix, raw string) (ParsedLyrics, error) {
	raw = textutil.CleanText(raw)
	switch strings.ToLower(suffix) {
	case ".yrc":
		return parseYRC(raw)
	case ".ttml":
		return parseTTMLInput(raw)
	case ".yaml", ".yml":
		return parseLyricsfileInput(raw)
	default:
		return parseLXRCInput(raw), nil
	}
}

func parseLXRCInput(raw string) ParsedLyrics {
	content, synced := Normalize(raw)
	format := "plain"
	if synced {
		format = "lrc"
	}
	return ParsedLyrics{LRC: content, Synced: synced, Format: format}
}

func looksTTML(content string) bool {
	lower := strings.ToLower(content)
	if i := strings.Index(lower, "<tt"); i >= 0 && i < 4096 {
		return true
	}
	return false
}

func looksLyricsfile(content string) bool {
	// A cheap gate before handing the text to the YAML decoder.
	if !strings.Contains(content, "version:") {
		return false
	}
	return strings.Contains(content, "lines:") || strings.Contains(content, "plain:")
}

// chooseLayers picks the main lyric layer and, when the document carries a
// Chinese layer next to a foreign one, the translation layer. Extra languages
// are ignored; there is no place for them in a single LRC sidecar.
func chooseLayers(layers []Layer) (main Layer, translation *Layer) {
	filtered := make([]Layer, 0, len(layers))
	for _, layer := range layers {
		if len(layer.Lines) > 0 {
			filtered = append(filtered, layer)
		}
	}
	if len(filtered) == 0 {
		return Layer{}, nil
	}
	if len(filtered) == 1 {
		return filtered[0], nil
	}

	var chinese *Layer
	mainIdx := -1
	for i := range filtered {
		if isChineseLang(filtered[i].Lang) {
			if chinese == nil {
				chinese = &filtered[i]
			}
			continue
		}
		if mainIdx < 0 || len(filtered[i].Lines) > len(filtered[mainIdx].Lines) {
			mainIdx = i
		}
	}
	if mainIdx < 0 {
		// Only Chinese layers: the first, largest one is the main layer.
		mainIdx = 0
		for i := range filtered {
			if len(filtered[i].Lines) > len(filtered[mainIdx].Lines) {
				mainIdx = i
			}
		}
		return filtered[mainIdx], nil
	}
	main = filtered[mainIdx]
	if chinese != nil && chinese.Synced == main.Synced {
		translation = chinese
	}
	return main, translation
}

func isChineseLang(lang string) bool {
	lang = strings.ToLower(lang)
	lang = strings.Split(lang, "-")[0]
	lang = strings.Split(lang, "_")[0]
	switch lang {
	case "zh", "zho", "chi", "cmn", "yue", "wuu", "nan", "hak":
		return true
	}
	return false
}

// layersToLRC merges two layers into our bilingual LRC: the translation line
// repeats the original timestamp. Untimed layers are paired by index.
func layersToLRC(main, translation []Line, synced bool) string {
	var b strings.Builder
	if !synced {
		for i, line := range main {
			b.WriteString(strings.TrimSpace(line.Value))
			b.WriteByte('\n')
			if i < len(translation) {
				if text := strings.TrimSpace(translation[i].Value); text != "" {
					b.WriteString(text)
					b.WriteByte('\n')
				}
			}
		}
		return b.String()
	}

	byStart := map[int64][]string{}
	for _, line := range translation {
		byStart[line.Start] = append(byStart[line.Start], strings.TrimSpace(line.Value))
	}
	for _, line := range main {
		text := strings.TrimSpace(line.Value)
		if text == "" {
			continue
		}
		b.WriteString(formatStamp(line.Start))
		b.WriteString(text)
		b.WriteByte('\n')
		if values := byStart[line.Start]; len(values) > 0 {
			if tr := values[0]; tr != "" {
				b.WriteString(formatStamp(line.Start))
				b.WriteString(tr)
				b.WriteByte('\n')
			}
			byStart[line.Start] = values[1:]
		}
	}
	return b.String()
}

// formatStamp formats milliseconds as [mm:ss.mmm]. Minutes may exceed 99; every
// client we care about accepts 3-minute digits and millisecond fractions.
func formatStamp(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("[%02d:%02d.%03d]", ms/60000, (ms/1000)%60, ms%1000)
}

func sortLines(lines []Line) {
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Start < lines[j].Start })
}

// yamlDoc is the Lyricsfile 1.0 subset we read. See
// https://github.com/tranxuanthang/lyricsfile.
type yamlDoc struct {
	Version  string `yaml:"version"`
	Metadata struct {
		Title        string `yaml:"title"`
		Artist       string `yaml:"artist"`
		Language     string `yaml:"language"`
		OffsetMS     int64  `yaml:"offset_ms"`
		Instrumental bool   `yaml:"instrumental"`
	} `yaml:"metadata"`
	Lines []struct {
		Text    string `yaml:"text"`
		StartMS *int64 `yaml:"start_ms"`
		EndMS   *int64 `yaml:"end_ms"`
	} `yaml:"lines"`
	Plain string `yaml:"plain"`
}

func parseLyricsfileInput(raw string) (ParsedLyrics, error) {
	var doc yamlDoc
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return ParsedLyrics{}, errors.New("不是有效的 Lyricsfile YAML: " + err.Error())
	}
	if strings.TrimSpace(doc.Version) == "" {
		return ParsedLyrics{}, errors.New("YAML 缺少 Lyricsfile version 字段")
	}

	lines := make([]Line, 0, len(doc.Lines))
	synced := len(doc.Lines) > 0
	for _, entry := range doc.Lines {
		text := strings.TrimSpace(entry.Text)
		if text == "" {
			continue
		}
		line := Line{Value: text}
		if entry.StartMS != nil {
			line.Start = *entry.StartMS
		} else {
			synced = false
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		plain := strings.TrimSpace(doc.Plain)
		if plain == "" {
			return ParsedLyrics{}, errors.New("Lyricsfile 没有可用的歌词行")
		}
		content, _ := Normalize(plain)
		return ParsedLyrics{LRC: content, Synced: false, Format: "yaml", Lang: doc.Metadata.Language}, nil
	}

	sortLines(lines)
	content := layersToLRC(lines, nil, synced)
	return ParsedLyrics{
		LRC: content, Synced: synced, Format: "yaml",
		Lang: strings.TrimSpace(doc.Metadata.Language),
	}, nil
}

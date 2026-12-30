package lyric

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

const (
	// translationChunk bounds one model call. Longer lyrics are split; the
	// arrays stay index-aligned because every chunk returns exactly as many
	// lines as it was given.
	translationChunk = 80
	// autoTranslateBatch is how many translations one automatic sweep may run;
	// a manual backfill has no bound. Favourites are queued first, so a larger
	// batch mostly shortens the wait for the rest of the library.
	autoTranslateBatch = 200
)

// translationCountMismatch reports whether err means the model answered with
// the wrong number of lines (an alignment problem) rather than a transport or
// configuration failure.
func translationCountMismatch(err error) bool {
	return errors.Is(err, ai.ErrTranslationCount)
}

// Translator is the model capability needed for bilingual lyrics. It is an
// interface so the translation stage can be tested without a model server.
type Translator interface {
	Enabled(ctx context.Context) bool
	TranslateLyrics(ctx context.Context, lines []string) ([]string, error)
}

type aiTranslator struct {
	svc *ai.Service
}

// NewAITranslator adapts the OpenAI-compatible model service to Translator.
func NewAITranslator(svc *ai.Service) Translator {
	return aiTranslator{svc: svc}
}

func (a aiTranslator) Enabled(ctx context.Context) bool {
	return a.svc != nil && a.svc.Enabled(ctx)
}

func (a aiTranslator) TranslateLyrics(ctx context.Context, lines []string) ([]string, error) {
	return a.svc.TranslateLyrics(ctx, lines)
}

func (a aiTranslator) TranslateLyricsTo(ctx context.Context, lines []string, targetLang string) ([]string, error) {
	return a.svc.TranslateLyricsTo(ctx, lines, targetLang)
}

var lyricMetaRe = regexp.MustCompile(`(?i)^\[(ti|ar|al|au|by|offset|re|ve|length|tool|language|kana):`)

func isMetaLine(raw string) bool {
	return lyricMetaRe.MatchString(strings.TrimSpace(raw))
}

// lyricCreditRe matches non-sung credit/metadata lines embedded in lyrics,
// such as "作词 : 周杰伦", "曲：刀郎", "歌手：xxx", "制作人: ..." or the
// JSON credit lines returned by some providers.
var lyricCreditRe = regexp.MustCompile(`(?i)^(歌词|作词|填词|词|作曲|编曲|曲|歌手|演唱|原唱|翻唱|制作人|制作|监制|监制人|出品人|出品|发行|推广|策划|统筹|和声|和音|录音|混音|母带|吉他|贝斯|鼓|键盘|弦乐|导演|mv导演|词曲|op|sp|isrc|歌名|附注|语言|曲长)\s*[:：]`)

var leadingPseudoStampRe = regexp.MustCompile(`^\[[0-9][^\]]*\]\s*`)

// lyricNoiseRe matches non-lyric noise commonly embedded by scrapers: URLs,
// domains, site watermarks, copyright notices and contact/QQ/WeChat ads.
var lyricNoiseRe = regexp.MustCompile(`(?i)(https?://|www\.[a-z0-9-]+|\b[a-z0-9-]+\.(com|cn|net|org|cc|top|xyz|info|me|tv|io|co)(\b|/)|歌词来自|歌词来源|歌词网|歌词大全|lrc歌词|歌词下载|更多歌词|欢迎访问|版权所有|未经许可|不得转载|禁止转载|合作\s*qq|qq\s*[:：]?\s*\d{5,}|qq群|微信号?\s*[:：]?\s*[a-z0-9_-]{4,})`)

func isCreditLine(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	trimmed = leadingPseudoStampRe.ReplaceAllString(trimmed, "")
	if strings.HasPrefix(trimmed, "{") &&
		(strings.Contains(trimmed, `"tx"`) || strings.Contains(trimmed, `"t":`)) {
		return true
	}
	return lyricCreditRe.MatchString(trimmed) || lyricNoiseRe.MatchString(trimmed)
}

// splitStamps separates the leading timestamp prefix from the text of a line.
// One line may carry several stamps ("[00:10.00][01:00.00]chorus"); the prefix
// keeps them all so a translation line can repeat them.
func splitStamps(raw string) (prefix, text string) {
	rest := raw
	var b strings.Builder
	for {
		loc := lrcStamp.FindStringIndex(rest)
		if loc == nil || loc[0] != 0 {
			break
		}
		b.WriteString(rest[:loc[1]])
		rest = strings.TrimLeft(rest[loc[1]:], " \t")
	}
	return b.String(), strings.TrimSpace(rest)
}

// lineText reports whether a raw line holds lyric text worth translating, and
// splits its timestamp prefix from that text. Metadata ([ti:], [ar:], ...) and
// blank lines are rejected. Both the translator input and the merge step use
// this one predicate so their line counts cannot drift apart.
func lineText(raw string) (prefix, text string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || isMetaLine(trimmed) {
		return "", "", false
	}
	prefix, text = splitStamps(trimmed)
	if text == "" || isCreditLine(text) {
		return "", "", false
	}
	return prefix, text, true
}

func translatableLines(content string) []string {
	var out []string
	for _, raw := range strings.Split(content, "\n") {
		if _, text, ok := lineText(raw); ok {
			out = append(out, text)
		}
	}
	return out
}

var (
	// Speaker labels use ASCII square brackets ([Singer A], [Chorus]). The
	// full-width 【...】 form is still accepted for lyrics produced before the
	// format switched. Colons cannot appear inside a label so LRC timestamps
	// and metadata tags are never treated as speaker labels.
	speakerLabelRe    = regexp.MustCompile(`^(?:\[[^\[\]\r\n:]{1,64}\]|【[^】\r\n]{1,64}】)\s*`)
	speakerLabelAnyRe = regexp.MustCompile(`(?:\[[^\[\]\r\n:]{1,64}\]|【[^】\r\n]{1,64}】)`)
)

// splitSpeakerLabel separates an optional leading [Singer] tag from lyric
// text. Labels are metadata, not sung content: translation must echo the same
// label and script detection must ignore its characters.
func splitSpeakerLabel(raw string) (label, rest string) {
	trimmed := strings.TrimSpace(raw)
	loc := speakerLabelRe.FindStringIndex(trimmed)
	if loc == nil {
		return "", trimmed
	}
	return strings.TrimSpace(trimmed[:loc[1]]), strings.TrimSpace(trimmed[loc[1]:])
}

func scriptCounts(text string) (han, kana, hangul, latin int) {
	text = speakerLabelAnyRe.ReplaceAllString(text, "")
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	return
}

// NeedsTranslation reports whether the lyric text is mostly non-Chinese. The
// script normalization at write time is independent of model translation.
func NeedsTranslation(content string) bool {
	lines := translatableLines(content)
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		// A pinyin gloss below each Chinese line is romanization, not a
		// foreign lyric; counting it as Latin would mark the song foreign.
		if !isRomanizedChinese(line) {
			kept = append(kept, line)
		}
	}
	text := strings.Join(kept, " ")
	han, kana, hangul, latin := scriptCounts(text)
	total := han + kana + hangul + latin
	if total < 40 {
		// Too short to judge, or instrumental credits only.
		return false
	}
	if han == 0 {
		return true
	}
	// Japanese and Korean signal themselves through their own scripts.
	if (kana+hangul)*5 >= total {
		return true
	}
	// Mostly Latin text even when a few Han characters appear.
	return latin*2 >= total && han*2 < total
}

func scriptDiffers(a, b string) bool {
	// Chinese + pinyin is one Chinese lyric with pronunciation hints, not an
	// original/translation pair. Treat the romanized side as the same script so
	// layers, bilingual detection and the admin translation badge stay honest.
	if isRomanizedChinese(a) || isRomanizedChinese(b) {
		return false
	}
	ha, ka, _, _ := scriptCounts(a)
	hb, kb, _, _ := scriptCounts(b)
	if (ka > 0) != (kb > 0) {
		return true
	}
	if (ha > 0) != (hb > 0) {
		return true
	}
	if ha > 0 && hb > 0 {
		// A Japanese line written with kanji only has no kana to distinguish
		// it from the simplified Chinese translation. Japanese kanji often
		// keep traditional forms (e.g. 鷹) while the generated translation is
		// simplified (鹰); treat that orthographic split as a different script
		// so the pair is not merged into the main layer.
		ta, tb := strings.TrimSpace(a), strings.TrimSpace(b)
		sa, sb := textutil.Simplify(ta), textutil.Simplify(tb)
		if (sa != ta) != (sb != tb) {
			return true
		}
	}
	return false
}

// LooksBilingual reports whether the text already pairs translations, which is
// how our merged output and most hand-made bilingual files look: two lines with
// the same timestamp in different scripts, or alternating plain lines.
func LooksBilingual(content string) bool {
	if lines := Lines(content); len(lines) >= 6 {
		pairs := 0
		for i := 1; i < len(lines); i++ {
			if lines[i].Start == lines[i-1].Start && scriptDiffers(lines[i-1].Value, lines[i].Value) {
				pairs++
			}
		}
		return pairs >= 3 && pairs*4 >= len(lines)
	}

	pairs, count := 0, 0
	prev := ""
	for _, raw := range strings.Split(content, "\n") {
		_, text, ok := lineText(raw)
		if !ok {
			continue
		}
		count++
		if prev != "" && scriptDiffers(prev, text) {
			pairs++
		}
		prev = text
	}
	return pairs >= 3 && pairs*4 >= count
}

// MergeBilingual puts each translation directly under its original line with the
// same timestamps, which every LRC player understands. Lines the model left
// empty (already Chinese, credits, noise) are kept alone. Metadata and blank
// lines are preserved.
func MergeBilingual(content string, translations []string) string {
	raw := strings.Split(strings.TrimRight(content, "\n"), "\n")
	out := make([]string, 0, len(raw)+len(translations))
	next := 0
	for _, line := range raw {
		out = append(out, line)
		prefix, text, ok := lineText(line)
		if !ok {
			continue
		}
		translation := ""
		if next < len(translations) {
			translation = cleanTranslation(translations[next])
			next++
		}
		if translation == "" {
			continue
		}
		if label, _ := splitSpeakerLabel(text); label != "" {
			// The translator may translate, move or drop the speaker tag;
			// always reuse the original line's label verbatim.
			if transLabel, transRest := splitSpeakerLabel(translation); transLabel != "" {
				translation = transRest
			}
			if translation == "" {
				continue
			}
			translation = label + translation
		}
		if prefix != "" {
			out = append(out, prefix+" "+translation)
		} else {
			out = append(out, translation)
		}
	}
	return strings.Join(out, "\n") + "\n"
}

// cleanTranslation keeps a translation on one line and bounds its length.
func cleanTranslation(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 400 {
		s = string(runes[:400])
	}
	return s
}

// IsTrackHeaderLine detects the common non-sung "Title - Artist" header line
// embedded in provider lyrics (for example "[00:00.00]Song (Movie Theme) - Artist").
func IsTrackHeaderLine(text, title, artist string) bool {
	t := strings.TrimSpace(text)
	if t == "" || strings.TrimSpace(title) == "" {
		return false
	}
	if !strings.Contains(t, " - ") && !strings.Contains(t, "－") && !strings.Contains(t, "—") {
		return false
	}
	nt := normalizeText(t)
	ntitle := normalizeText(title)
	if nt == "" || ntitle == "" || !strings.Contains(nt, ntitle) {
		return false
	}
	nartist := normalizeText(artist)
	return nartist == "" || strings.Contains(nt, nartist)
}

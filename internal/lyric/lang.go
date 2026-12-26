package lyric

import (
	"sort"
	"strconv"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// Common lyric languages. The map is intentionally a value map so adding a new
// translation target only needs its display name for the model prompt.
const (
	LangUnd      = "und"
	LangZhHans   = "zh-Hans"
	LangZhHant   = "zh-Hant"
	LangEnglish  = "en"
	LangJapanese = "ja"
	LangKorean   = "ko"
)

var languageNames = map[string]string{
	LangZhHans:   "简体中文",
	LangZhHant:   "繁體中文",
	LangEnglish:  "English",
	LangJapanese: "日本語",
	LangKorean:   "한국어",
	"fr":         "Français",
	"de":         "Deutsch",
	"es":         "Español",
	"pt":         "Português",
	"it":         "Italiano",
	"ru":         "Русский",
	"ar":         "العربية",
	"vi":         "Tiếng Việt",
	"th":         "ไทย",
	"id":         "Bahasa Indonesia",
	"tr":         "Türkçe",
	"nl":         "Nederlands",
	"pl":         "Polski",
	"sv":         "Svenska",
	"hi":         "हिन्दी",
}

// NormalizeLanguage canonicalizes a BCP-47-ish tag to a supported lyric
// language code. Region-only tags are mapped (zh-CN -> zh-Hans, zh-TW ->
// zh-Hant); unknown languages return "".
func NormalizeLanguage(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(tag, "_", "-")))
	if tag == "" || tag == "*" || tag == "und" {
		return ""
	}
	base, rest, _ := strings.Cut(tag, "-")
	if base == "zh" {
		if strings.Contains(tag, "hant") || strings.HasPrefix(rest, "tw") || strings.HasPrefix(rest, "hk") || strings.HasPrefix(rest, "mo") {
			return LangZhHant
		}
		return LangZhHans
	}
	if _, ok := languageNames[base]; ok {
		return base
	}
	return ""
}

// SupportedLanguage reports whether lang is a known translation target.
func SupportedLanguage(lang string) bool {
	lang = NormalizeLanguage(lang)
	if lang == "" {
		return false
	}
	_, ok := languageNames[lang]
	return ok
}

// LanguageName returns the prompt display name for a language code.
func LanguageName(lang string) string {
	lang = NormalizeLanguage(lang)
	if name, ok := languageNames[lang]; ok {
		return name
	}
	return lang
}

// SameLanguage reports whether two canonical tags describe the same language.
func SameLanguage(a, b string) bool {
	a, b = NormalizeLanguage(a), NormalizeLanguage(b)
	return a != "" && a == b
}

// NegotiateLanguage picks the best supported language from an Accept-Language
// header, falling back to fallback when nothing matches.
func NegotiateLanguage(header, fallback string) string {
	fallback = NormalizeLanguage(fallback)
	if fallback == "" {
		fallback = LangZhHans
	}
	type pref struct {
		lang  string
		q     float64
		order int
	}
	var prefs []pref
	for i, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag, params, _ := strings.Cut(part, ";")
		q := 1.0
		for _, param := range strings.Split(params, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
				continue
			}
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				q = parsed
			}
		}
		if q <= 0 {
			continue
		}
		lang := NormalizeLanguage(tag)
		if lang == "" {
			continue
		}
		prefs = append(prefs, pref{lang: lang, q: q, order: i})
	}
	if len(prefs) == 0 {
		return fallback
	}
	sort.SliceStable(prefs, func(i, j int) bool {
		if prefs[i].q != prefs[j].q {
			return prefs[i].q > prefs[j].q
		}
		return prefs[i].order < prefs[j].order
	})
	return prefs[0].lang
}

// DetectLanguage guesses the dominant language of lyric text from its script.
// It is only a heuristic for source language selection; explicit metadata can
// override it later.
func DetectLanguage(content string) string {
	var texts []string
	if timed := Lines(content); len(timed) > 0 {
		for _, line := range timed {
			texts = append(texts, line.Value)
		}
	} else {
		texts = plainLines(content)
	}
	var han, kana, hangul, latin, other int
	for _, text := range texts {
		label, rest := splitSpeakerLabel(text)
		_ = label
		text = rest
		h, k, g, l := scriptCounts(text)
		han += h
		kana += k
		hangul += g
		latin += l
		other += len([]rune(text)) - h - k - g - l
	}
	if kana > 0 && kana*2 >= han {
		return LangJapanese
	}
	if hangul > 0 {
		return LangKorean
	}
	if han > 0 && han*2 >= latin {
		// Distinguish traditional text when it cannot be simplified losslessly.
		joined := strings.Join(texts, " ")
		if simplified := textutil.Simplify(joined); simplified != joined {
			// Traditional-only glyphs usually mean zh-Hant; a few simplified
			// characters with no conversion indicate zh-Hans.
			return LangZhHant
		}
		return LangZhHans
	}
	if latin > 0 {
		return LangEnglish
	}
	_ = other
	return LangUnd
}

// LinesContent renders one layer of lines back to LRC or plain text.
func LinesContent(lines []Line, synced bool) string {
	var b strings.Builder
	for _, line := range lines {
		text := strings.TrimSpace(line.Value)
		if text == "" {
			continue
		}
		if synced {
			b.WriteString(formatStamp(line.Start))
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.String()
}

// TranslationLyrics extracts the translation layer from legacy bilingual LRC
// content. Returns "" when the content is already single-language.
func TranslationLyrics(content string) string {
	_, translation, synced := SplitLayers(content)
	if len(translation) == 0 {
		return ""
	}
	return LinesContent(translation, synced)
}

// AlignTranslationContent builds a translation-only layer from model output
// aligned index-by-index with the source content. Timestamps/prefixes are
// copied from the source; empty translations (already in target language,
// noise) are skipped.
func AlignTranslationContent(source string, translations []string) string {
	raw := strings.Split(strings.TrimRight(source, "\n"), "\n")
	out := make([]string, 0, len(translations))
	next := 0
	for _, line := range raw {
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
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

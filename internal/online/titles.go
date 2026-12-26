package online

import (
	"regexp"
	"strings"
)

var stripRe = regexp.MustCompile(`(?i)\s*[-–—|]\s*(official\s*(music\s*)?(video|audio)|lyric\s*video|lyrics?|mv)\s*$`)

var (
	decoBracket = regexp.MustCompile(`(?i)【[^】]*(4k|hi-?res|无损|無損|高清|歌词|歌詞|lyrics?|official|mv|完整版|试听|視聽|纯享|純享|修复|修復|live|现场|現場|动态|動態)[^】]*】|\[[^\]]*(4k|hi-?res|无损|無損|高清|歌词|歌詞|official|mv|live)[^\]]*\]`)
	decoWords   = regexp.MustCompile(`(?i)(official\s*(music\s*)?(video|audio)|music\s*video|lyric\s*video|动态歌词|動態歌詞|歌词版|歌詞版|完整版|高清|4k|hi-?res|无损|無損|纯享|純享|试听|視聽|修复版|修復版|\d{3,4}[pP])`)
	separators  = regexp.MustCompile(`\s*[丨|]\s*`)
	songBookRe  = regexp.MustCompile(`《([^》]+)》`)
)

// Cleanup is the fast, rule-based fallback used when the model does not answer.
// It is deliberately conservative: it removes decorations and splits an obvious
// "artist - title", and leaves anything uncertain untouched.
func Cleanup(title, sourceArtist string) (artist, titleOut string) {
	artist = strings.TrimSpace(sourceArtist)
	t := decoBracket.ReplaceAllString(title, " ")
	t = decoWords.ReplaceAllString(t, " ")
	t = strings.Join(strings.Fields(t), " ")

	if m := songBookRe.FindStringSubmatch(t); m != nil {
		titleOut = strings.TrimSpace(m[1])
		rest := strings.TrimSpace(strings.TrimPrefix(t, m[0]))
		rest = strings.TrimLeft(rest, " -–—丨|·")
		if rest != "" {
			artist = firstSegment(rest)
		}
	} else if a, b, ok := splitArtistTitle(t); ok {
		artist, titleOut = a, b
	} else {
		titleOut = firstSegment(t)
	}

	titleOut = strings.TrimSpace(strings.Trim(titleOut, " -–—丨|·《》[]【】()()"))
	if titleOut == "" {
		titleOut = title
	}
	if artist == "" {
		artist = sourceArtist
	}
	return artist, titleOut
}

func firstSegment(s string) string {
	for _, part := range separators.Split(s, -1) {
		if p := strings.TrimSpace(part); p != "" {
			return p
		}
	}
	return strings.TrimSpace(s)
}

func splitArtistTitle(s string) (string, string, bool) {
	for _, sep := range []string{" - ", " – ", " — "} {
		if i := strings.Index(s, sep); i > 0 && i < len(s)-len(sep) {
			left := strings.TrimSpace(s[:i])
			right := strings.TrimSpace(s[i+len(sep):])
			if left != "" && right != "" && len([]rune(left)) <= 30 {
				return left, right, true
			}
		}
	}
	return "", "", false
}

// CleanTitle strips the common trailing decorations of a source title.
func CleanTitle(s string) string {
	s = stripRe.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "Unknown"
	}
	return s
}

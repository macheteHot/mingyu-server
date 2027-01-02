package textutil

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// mojibakeMarkers are sequences that only appear when text was decoded with the
// wrong charset: UTF-8 bytes read as Latin-1/Windows-1252, or GBK garbage from
// broken conversions.
var mojibakeMarkers = []string{
	"锟斤拷", "烫烫烫", "屯屯屯",
	"Ã©", "Ã¨", "Ã¡", "Ã³", "Ãº", "Ã­", "Ã§", "Ã±",
	"â€", "â€™", "â€œ", "â€\u009d", "â€“", "â€”", "â€¦",
	"ä¸", "å¤", "å¥", "æ–", "çš", "è¿", "ã€", "ï¼", "ðŸ",
}

// LooksMojibake reports whether s is evidently mis-decoded text: invalid UTF-8,
// replacement characters, or the classic broken-charset sequences.
func LooksMojibake(s string) bool {
	if s == "" {
		return false
	}
	if !utf8.ValidString(s) {
		return true
	}
	if strings.ContainsRune(s, '\uFFFD') {
		return true
	}
	// Legacy code page conversion replaces undecodable characters with '?'.
	// A value made mostly of question marks is lossy garbage, not a title.
	question, total := 0, 0
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		total++
		if r == '?' {
			question++
		}
	}
	if question >= 2 && question*2 >= total {
		return true
	}
	for _, marker := range mojibakeMarkers {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// LooksCorruptedLyric reports whether imported lyrics are broken beyond use.
// Classic mojibake markers, or a few replacement characters on a sizeable part
// of the text, mean it was destroyed by a lossy conversion. A single stray
// replacement character in an otherwise readable LRC is tolerated: dropping the
// whole file would throw away a good lyric over one lost character.
func LooksCorruptedLyric(s string) bool {
	for _, marker := range mojibakeMarkers {
		if strings.Contains(s, marker) {
			return true
		}
	}
	replaced, total := 0, 0
	for _, r := range s {
		total++
		if r == '\uFFFD' {
			replaced++
		}
	}
	return replaced >= 3 && replaced*20 >= total
}

// StripReplacement removes isolated replacement characters left by a lossy
// conversion. Call it only after LooksCorruptedLyric accepted the text.
func StripReplacement(s string) string {
	if !strings.ContainsRune(s, '\uFFFD') {
		return s
	}
	return strings.ReplaceAll(s, "\uFFFD", "")
}

// DecodeLegacyText converts raw bytes in the Windows Chinese code page to UTF-8
// when they are not valid UTF-8. Text that already is UTF-8 is returned as is.
func DecodeLegacyText(raw []byte) (string, bool) {
	if utf8.Valid(raw) {
		return string(raw), true
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil {
		return "", false
	}
	return string(decoded), true
}

// CleanText decodes a Go string that may hold raw GBK bytes (for example a
// filename read from an old Windows rip). Valid UTF-8 is unchanged.
func CleanText(s string) string {
	if s == "" || utf8.ValidString(s) {
		return s
	}
	if decoded, ok := DecodeLegacyText([]byte(s)); ok {
		return decoded
	}
	return s
}

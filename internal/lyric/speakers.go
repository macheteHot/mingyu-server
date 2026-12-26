package lyric

import "strings"

// SplitSpeakerLabel separates an optional leading [Singer] or 【Singer】 tag
// from lyric text. The label includes its enclosing brackets; rest is trimmed.
func SplitSpeakerLabel(raw string) (label, rest string) {
	return splitSpeakerLabel(raw)
}

// SpeakerLabelName returns the display name inside a [Singer] or 【Singer】
// label, or an empty string when label is not a bracketed speaker tag.
func SpeakerLabelName(label string) string {
	s := strings.TrimSpace(label)
	if s == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		s = s[1 : len(s)-1]
	case strings.HasPrefix(s, "【") && strings.HasSuffix(s, "】"):
		s = strings.TrimSuffix(strings.TrimPrefix(s, "【"), "】")
	default:
		return ""
	}
	return strings.TrimSpace(s)
}

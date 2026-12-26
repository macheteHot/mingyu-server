package apiv1

import (
	"fmt"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/lyric"
)

const (
	lyricSingerRoleLead    = "lead"
	lyricSingerRoleOther   = "other"
	lyricSingerRoleChorus  = "chorus"
	lyricSingerRoleHarmony = "harmony"
)

type lyricsSingerPlan struct {
	Singers        []LyricSinger
	Main           []lyric.Line
	Translation    []lyric.Line
	MainSingerIDs  []string
	TransSingerIDs []string
	MainLabels     []string
}

func speakerNameRole(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "chorus", "合唱", "合唱团":
		return lyricSingerRoleChorus
	case "harmony", "和声", "伴唱":
		return lyricSingerRoleHarmony
	default:
		return ""
	}
}

func placeholderSpeakerName(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return false
	}
	if speakerNameRole(s) != "" {
		return true
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{"singer", "歌手", "声部", "聲部"} {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		rest := strings.TrimSpace(lower[len(prefix):])
		rest = strings.TrimLeft(rest, " -_")
		if rest == "" {
			return true
		}
		valid := true
		runes := []rune(rest)
		if len(runes) > 4 {
			valid = false
		}
		for _, r := range runes {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				valid = false
				break
			}
		}
		if valid {
			return true
		}
	}
	return false
}

// speakerDisplayName returns the public singer name: real performer names are
// preserved, while generic model placeholders such as Singer A, Chorus or
// Harmony return an empty string (their role/id still distinguish them).
func speakerDisplayName(name string) string {
	if placeholderSpeakerName(name) {
		return ""
	}
	return strings.TrimSpace(name)
}

// lyricsPlanSingers extracts speaker labels from LRC lines, builds the singer
// list with roles, and returns lines with labels stripped plus per-line singer
// IDs. Roles for named voices are derived from line counts: the voice with the
// most lines is lead, the rest are other; explicit Chorus/Harmony labels keep
// their special roles. Generated lyrics without labels fall back to one lead
// singer taken from track metadata; untagged scraped/manual lyrics keep no
// attribution.
func lyricsPlanSingers(main, translation []lyric.Line, artistName string, generated bool) lyricsSingerPlan {
	labels := make([]string, len(main))
	rests := make([]string, len(main))
	for i, line := range main {
		label, rest := lyric.SplitSpeakerLabel(line.Value)
		name := lyric.SpeakerLabelName(label)
		if label == "" || name == "" || rest == "" {
			label = ""
			rest = strings.TrimSpace(line.Value)
		}
		labels[i] = label
		rests[i] = rest
	}

	byName := map[string]int{}
	var singers []LyricSinger
	var counts []int
	for _, label := range labels {
		if label == "" {
			continue
		}
		name := lyric.SpeakerLabelName(label)
		key := strings.ToLower(name)
		idx, ok := byName[key]
		if !ok {
			idx = len(singers)
			byName[key] = idx
			singers = append(singers, LyricSinger{Name: speakerDisplayName(name), Role: speakerNameRole(name)})
			counts = append(counts, 0)
		}
		counts[idx]++
	}
	if len(singers) == 0 && generated {
		singers = append(singers, LyricSinger{Name: speakerDisplayName(artistName)})
		counts = append(counts, len(main))
	}

	if len(singers) > 0 {
		leadIdx, maxCount := -1, -1
		for i := range singers {
			if singers[i].Role == lyricSingerRoleChorus || singers[i].Role == lyricSingerRoleHarmony {
				continue
			}
			if counts[i] > maxCount {
				leadIdx, maxCount = i, counts[i]
			}
		}
		for i := range singers {
			if singers[i].Role == "" {
				if i == leadIdx {
					singers[i].Role = lyricSingerRoleLead
				} else {
					singers[i].Role = lyricSingerRoleOther
				}
			}
			singers[i].ID = fmt.Sprintf("singer-%d", i+1)
		}
	}

	leadID := ""
	if len(singers) > 0 {
		leadID = singers[0].ID
		for _, singer := range singers {
			if singer.Role == lyricSingerRoleLead {
				leadID = singer.ID
				break
			}
		}
	}

	cleanMain := make([]lyric.Line, len(main))
	mainIDs := make([]string, len(main))
	for i, line := range main {
		singerID := ""
		if labels[i] != "" {
			if idx, ok := byName[strings.ToLower(lyric.SpeakerLabelName(labels[i]))]; ok {
				singerID = singers[idx].ID
			}
		}
		if singerID == "" && len(singers) > 0 {
			singerID = leadID
		}
		mainIDs[i] = singerID
		cleanMain[i] = lyric.Line{Start: line.Start, Value: rests[i]}
	}

	mainByStart := make(map[int64]string, len(main))
	for i, line := range main {
		if _, exists := mainByStart[line.Start]; !exists {
			mainByStart[line.Start] = mainIDs[i]
		}
	}
	cleanTrans := make([]lyric.Line, len(translation))
	transIDs := make([]string, len(translation))
	for i, line := range translation {
		label, rest := lyric.SplitSpeakerLabel(line.Value)
		name := lyric.SpeakerLabelName(label)
		if label == "" || name == "" || rest == "" {
			label = ""
			rest = strings.TrimSpace(line.Value)
		}
		singerID := ""
		if label != "" {
			if idx, ok := byName[strings.ToLower(name)]; ok {
				singerID = singers[idx].ID
			}
		}
		if singerID == "" {
			singerID = mainByStart[line.Start]
		}
		if singerID == "" && len(singers) > 0 {
			singerID = leadID
		}
		transIDs[i] = singerID
		cleanTrans[i] = lyric.Line{Start: line.Start, Value: rest}
	}

	if singers == nil {
		singers = []LyricSinger{}
	}
	return lyricsSingerPlan{
		Singers:        singers,
		Main:           cleanMain,
		Translation:    cleanTrans,
		MainSingerIDs:  mainIDs,
		TransSingerIDs: transIDs,
		MainLabels:     labels,
	}
}

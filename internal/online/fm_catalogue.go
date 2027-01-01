package online

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// Build once per batch, normalizing both sides before filtering by title.
type fmCatalogue map[string][]store.FMSong

func fmArtistKeys(credit string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(key string) {
		if key != "" && !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	add(textutil.ArtistKey(credit))
	for _, part := range textutil.ArtistParts(credit) {
		add(textutil.ArtistKey(part))
	}
	return out
}

func (s *Service) fmCatalogue(ctx context.Context, recs []ai.Recommendation) (fmCatalogue, error) {
	c := fmCatalogue{}
	wanted := map[string]bool{}
	for _, r := range recs {
		for _, key := range fmArtistKeys(r.Artist) {
			c[key] = nil
			wanted[key] = true
		}
	}
	if len(c) == 0 {
		return c, nil
	}
	artists, err := s.store.Artists(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range artists {
		key := textutil.ArtistKey(a.Name)
		if !wanted[key] {
			continue
		}
		songs, err := s.store.FMArtistSongs(ctx, a)
		if err != nil {
			return nil, err
		}
		c[key] = append(c[key], songs...)
	}
	return c, nil
}

// fmTitleBase removes trailing bracketed annotations such as
// "光年之外 (电影《太空旅客》主题曲)" to compare the song title itself. It is
// structural and does not try to recognize particular annotations by keyword;
// known version markers are still rejected by fmExcludedTitleVersion.
func fmTitleBase(s string) string {
	s = strings.TrimSpace(s)
	for {
		next := fmTrimTrailingBracket(s)
		if next == s || next == "" {
			return s
		}
		s = next
	}
}

func fmTrimTrailingBracket(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) < 2 {
		return s
	}
	var open rune
	switch r[len(r)-1] {
	case ')':
		open = '('
	case '）':
		open = '（'
	case ']':
		open = '['
	case '】':
		open = '【'
	default:
		return s
	}
	close := r[len(r)-1]
	depth := 0
	for i := len(r) - 1; i >= 0; i-- {
		switch r[i] {
		case close:
			depth++
		case open:
			depth--
			if depth == 0 {
				base := strings.TrimSpace(string(r[:i]))
				if base == "" {
					return s
				}
				return base
			}
		}
	}
	return s
}

func (c fmCatalogue) match(r ai.Recommendation) (store.FMSong, string) {
	title := fmText(r.Title)
	if title == "" {
		return store.FMSong{}, ""
	}
	baseTitle := fmText(fmTitleBase(r.Title))
	var normalized, near store.FMSong
	ambiguous := false
	seen := map[string]bool{}
	for _, key := range fmArtistKeys(r.Artist) {
		for _, song := range c[key] {
			if seen[song.ID] {
				continue
			}
			seen[song.ID] = true
			if song.Title == r.Title {
				return song, "本地精确命中"
			}
			name := fmText(song.Title)
			baseName := fmText(fmTitleBase(song.Title))
			versionOK := !fmExcludedTitleVersion(song.Title, title)
			if name == title || (baseName == baseTitle && versionOK) {
				normalized = song
				continue
			}
			if normalized.ID == "" && versionOK && fmFuzzyTitleMatch(baseName, baseTitle) {
				if near.ID != "" {
					ambiguous = true
				}
				near = song
			}
		}
	}
	if normalized.ID != "" {
		return normalized, "本地标准化命中"
	}
	if near.ID != "" && !ambiguous {
		return near, "本地模糊命中"
	}
	return store.FMSong{}, ""
}

// fmFuzzyLocal reuses the ordinary local catalogue search after the artist
// catalogue lookup misses. It accepts a candidate when any credited artist
// matches and the title is a fuzzy match.
func (s *Service) fmFuzzyLocal(ctx context.Context, r ai.Recommendation) (store.FMSong, string) {
	title := fmText(r.Title)
	if s == nil || s.store == nil || title == "" {
		return store.FMSong{}, ""
	}
	parts := textutil.ArtistParts(r.Artist)
	if len(parts) == 0 {
		parts = []string{r.Artist}
	}
	queries := make([]string, 0, len(parts))
	for _, part := range parts {
		if q := strings.TrimSpace(part + " " + r.Title); q != "" {
			queries = append(queries, q)
		}
	}
	if len(queries) == 0 {
		return store.FMSong{}, ""
	}
	baseTitle := fmText(fmTitleBase(r.Title))
	for _, q := range queries {
		_, _, tracks, err := s.store.Search(ctx, q, 0, 0, 5)
		if err != nil {
			s.log.Warn("FM local search", "query", q, "err", err)
			continue
		}
		for _, t := range tracks {
			if t.FilePath == "" || !fmArtistMatch(r.Artist, t.ArtistName) {
				continue
			}
			if fmExcludedTitleVersion(t.Title, title) {
				continue
			}
			if !fmFuzzyTitleMatch(fmText(fmTitleBase(t.Title)), baseTitle) {
				continue
			}
			return fmLocal(t), "本地模糊命中"
		}
	}
	return store.FMSong{}, ""
}

// Allow one letter substitution, insertion or deletion in a long title.
// A changed number may identify a sequel or a different year/version.
func fmTypo(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) < 5 || len(y)-len(x) > 1 {
		return false
	}
	for len(x) > 0 && x[0] == y[0] {
		x, y = x[1:], y[1:]
	}
	if len(y) == 0 || unicode.IsNumber(y[0]) {
		return false
	}
	if len(x) == len(y) {
		if unicode.IsNumber(x[0]) {
			return false
		}
		x = x[1:]
	}
	return slices.Equal(x, y[1:])
}

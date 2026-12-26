package online

import (
	"context"
	"slices"
	"unicode"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// Build once per batch, normalizing both sides before filtering by title.
type fmCatalogue map[string][]store.FMSong

func (s *Service) fmCatalogue(ctx context.Context, recs []ai.Recommendation) (fmCatalogue, error) {
	c := fmCatalogue{}
	for _, r := range recs {
		if a := textutil.ArtistKey(r.Artist); a != "" {
			c[a] = nil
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
		if _, wanted := c[key]; !wanted {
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

func (c fmCatalogue) match(r ai.Recommendation) (store.FMSong, string) {
	title := fmText(r.Title)
	if title == "" {
		return store.FMSong{}, ""
	}
	var normalized, near store.FMSong
	ambiguous := false
	for _, song := range c[textutil.ArtistKey(r.Artist)] {
		if song.Title == r.Title && song.Artist == r.Artist {
			return song, "本地精确命中"
		}
		name := fmText(song.Title)
		if name == title {
			normalized = song
			continue
		}
		if normalized.ID == "" && fmTypo(name, title) {
			if near.ID != "" {
				ambiguous = true
			}
			near = song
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

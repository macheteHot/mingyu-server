package store

import (
	"strings"
	"unicode/utf8"
)

// FTS5 can accelerate LIKE only with a run of three literal code points.
func hasTrigram(token string) bool {
	if !utf8.ValidString(token) || strings.ContainsRune(token, 0) {
		return false
	}
	run := 0
	for _, r := range token {
		if r == '%' || r == '_' {
			run = 0
			continue
		}
		run++
		if run == 3 {
			return true
		}
	}
	return false
}

// Separate LIKE scans let FTS5 use both column constraints and recheck the
// original patterns. The other branches use track_artist and track_album.
const ftsTokenCondition = `t.id in (
    select track_id from track_fts_key where docid in (
        select rowid from track_fts where title like ?
        union all select rowid from track_fts where alias like ?)
    union all select id from track where artist_id in ` + searchArtistIDs + `
    union all select track_id from track_artist where artist_id in ` + searchArtistIDs + `
    union all select id from track where album_id in ` + searchAlbumIDs + `)`

package lyric

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/macheteHot/mingyu-server/internal/textutil"

	_ "modernc.org/sqlite"
)

// lrclibLocal reads the public LRCLIB SQLite dump
// (https://lrclib.net/db-dumps) instead of calling the API. One dump covers the
// whole match backlog and has no request limits; the API provider stays behind
// it for tracks the dump does not know yet.
type lrclibLocal struct {
	path string
	log  *slog.Logger

	mu        sync.Mutex
	db        *sql.DB
	opened    bool
	broken    bool
	metaIndex bool
}

func newLrclibLocal(path string, log *slog.Logger) *lrclibLocal {
	return &lrclibLocal{path: path, log: log}
}

func (p *lrclibLocal) Name() string { return "lrclib-local" }

// available reports whether the dump opened and has the expected schema.
func (p *lrclibLocal) available() bool { return p.conn() != nil }

// conn opens the dump lazily and read-only. A missing or unusable file disables
// the provider for the rest of the process so the API fallback takes over
// without logging an error for every track.
func (p *lrclibLocal) conn() *sql.DB {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.broken {
		return nil
	}
	if p.opened {
		return p.db
	}
	p.opened = true

	if _, err := os.Stat(p.path); err != nil {
		p.broken = true
		p.log.Info("lrclib local dump not found, using the API", "path", p.path)
		return nil
	}
	db, err := sql.Open("sqlite", p.path+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)&_pragma=cache_size(-131072)")
	if err == nil {
		// The local lane fans out a few lookups at once; readers are cheap.
		db.SetMaxOpenConns(8)
		var n int
		err = db.QueryRow(
			`select count(*) from sqlite_master where type = 'table' and name = 'tracks'`).Scan(&n)
		if err == nil && n == 0 {
			err = fmt.Errorf("tracks table missing")
		}
		if err == nil {
			// The duration lookup stays on this covering index, so a title
			// probe never reads a table page. Newer dumps always ship it.
			var idx int
			if qErr := db.QueryRow(`select count(*) from sqlite_master
				where type = 'index' and name = 'idx_tracks_metadata_no_album'`).Scan(&idx); qErr == nil {
				p.metaIndex = idx > 0
			}
		}
	}
	if err != nil {
		if db != nil {
			_ = db.Close()
		}
		p.broken = true
		p.log.Warn("lrclib local dump unusable, using the API", "path", p.path, "err", err)
		return nil
	}
	p.log.Info("lrclib local dump opened", "path", p.path)
	p.db = db
	return db
}

func (p *lrclibLocal) Search(ctx context.Context, q Query, limit int) ([]Result, error) {
	db := p.conn()
	if db == nil {
		return nil, nil
	}
	titles := lrclibTitleKeys(q.Title)
	if len(titles) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 8
	}

	items, err := p.query(ctx, db, titles, float64(q.Duration), limit)
	if err != nil {
		return nil, err
	}

	out := make([]Result, 0, len(items))
	var instrumental []Result
	for _, item := range items {
		base := Result{
			Source:   "lrclib-local",
			RemoteID: strconv.FormatInt(item.id, 10),
			Title:    item.title,
			Artist:   item.artist,
			Album:    item.album,
			Duration: int(item.duration + 0.5),
			Local:    true,
		}
		if item.instrumental {
			// LRCLIB knows the recording has no vocals. The fixed line only
			// wins when the dump has no lyric text for this song at all.
			base.Source = SourceInstrumental
			base.Content = InstrumentalLRC
			base.Instrumental = true
			instrumental = append(instrumental, base)
			continue
		}
		content, synced := Normalize(item.synced)
		if content == "" {
			content, synced = Normalize(item.plain)
		}
		if content == "" {
			continue
		}
		base.Content = content
		base.Synced = synced
		out = append(out, base)
		if len(out) >= limit {
			break
		}
	}
	if len(out) == 0 && len(instrumental) > 0 {
		if len(instrumental) > limit {
			instrumental = instrumental[:limit]
		}
		out = instrumental
	}
	return out, nil
}

// lrclibTitleKeys lists every lowercase key worth trying for one title: the
// original, its Simplified and Traditional forms, and the same with bracketed
// qualifiers removed. LRCLIB keeps a title in the script it was submitted in,
// so a Simplified library needs the Traditional key for older Taiwanese and
// Hong Kong records, and the dump keeps bare titles while downloaded files
// often carry "(Album Version)", "(Live)" or "【伴奏】".
func lrclibTitleKeys(title string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(candidate string) {
		for _, form := range []string{candidate, textutil.Simplify(candidate), textutil.Traditional(candidate)} {
			key := lrclibKey(form)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key)
		}
	}
	add(title)
	if bare := stripBrackets(title); bare != "" && bare != title {
		add(bare)
	}
	return out
}

// bracketQualifier matches "(Album Version)", "（日文版）", "[Live]", "【伴奏】".
var bracketQualifier = regexp.MustCompile(`[\(（\[【][^\)）】]*[\)）\]】]`)

// languageQualifier marks a bracket that changes the words being sung. Such a
// recording must never inherit the lyrics of the original, so the bracket is
// kept: a Japanese or Indonesian version is a different lyric.
var languageQualifier = regexp.MustCompile(`(?i)日文|日語|日语|日本語|japanese|英文|英語|英语|english|` +
	`粵語|粤语|cantonese|國語|国语|mandarin|閩南|闽南|台語|台语|hokkien|` +
	`印尼|indonesia|韓|韩语|korean|馬來|马来|malay|泰語|泰语|thai|越南|viet|` +
	`法語|法语|french|德語|德语|german|西語|西语|spanish|葡語|葡语|portuguese|` +
	`俄語|俄语|russian|阿拉伯|arabic`)

// stripBrackets drops packaging qualifiers ("(Album Version)", "[Live]",
// "【伴奏】") and collapses the leftovers, but keeps a bracket that names
// another language: those lyrics differ. A title that consists only of
// brackets is returned unchanged so it still has a key.
func stripBrackets(title string) string {
	bare := bracketQualifier.ReplaceAllStringFunc(title, func(bracket string) string {
		if languageQualifier.MatchString(bracket) {
			return bracket
		}
		return " "
	})
	bare = strings.Join(strings.Fields(bare), " ")
	if bare == "" {
		return title
	}
	return bare
}

// lrclibKey matches the dump's name_lower/artist_name_lower columns: lowercase,
// ASCII diacritics removed, apostrophes dropped, other punctuation replaced by
// spaces, whitespace collapsed. See core/src/text.rs in the LRCLIB repository.
func lrclibKey(s string) string {
	s = norm.NFD.String(s)
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
	s = strings.NewReplacer("'", "", "\u2019", "").Replace(s)
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '`', '~', '!', '@', '#', '$', '%', '^', '&', '*', '(', ')', '_',
			'|', '+', '-', '=', '?', ';', ':', '"', ',', '.', '<', '>', '{', '}',
			'[', ']', '\\', '/', '\x00', '\n':
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(strings.ToLower(b.String())), " ")
}

type lrclibLocalItem struct {
	id       int64
	title    string
	artist   string
	album    string
	duration float64
	plain    string
	synced   string
	// instrumental marks a recording LRCLIB knows has no vocals.
	instrumental bool
}

// query reads by the indexed lowercase columns. The artist is only a second
// filter: local tags often carry a different romanisation, and the matcher
// validates artist/duration before accepting a result anyway.
// query looks up nearest durations through the covering index and then reads
// only those rows. The dump is a 300 GB file on a slow disk: joining lyrics for
// every same-titled candidate used to read dozens of multi-kilobyte rows per
// track and dominated the whole pass.
//
// want is the number of candidate rows to materialise. The index covers
// (name_lower, artist_name_lower, duration), so the first phase never touches
// a table page.
func (p *lrclibLocal) query(ctx context.Context, db *sql.DB, titles []string, duration float64, want int) ([]lrclibLocalItem, error) {
	if want < 1 {
		want = 6
	}
	if want > 12 {
		want = 12
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(titles)), ",")
	args := make([]any, 0, len(titles)+2)
	for _, title := range titles {
		args = append(args, title)
	}
	args = append(args, duration, want)

	p.mu.Lock()
	hint := ""
	if p.metaIndex {
		hint = " indexed by idx_tracks_metadata_no_album"
	}
	p.mu.Unlock()

	rows, err := db.QueryContext(ctx, `select t.id, coalesce(t.duration, 0)
	              from tracks t`+hint+`
	             where t.name_lower in (`+placeholders+`)
	             order by abs(coalesce(t.duration, 0) - ?) limit ?`, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var d float64
		if err := rows.Scan(&id, &d); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return nil, err
	}

	idArgs := make([]any, len(ids))
	for i, id := range ids {
		idArgs[i] = id
	}
	detail, err := db.QueryContext(ctx, `select t.id, t.name, t.artist_name,
	               coalesce(t.album_name, ''), coalesce(t.duration, 0),
	               coalesce(l.plain_lyrics, ''), coalesce(l.synced_lyrics, ''),
	               coalesce(l.instrumental, 0)
	          from tracks t
	          join lyrics l on l.id = t.last_lyrics_id
	         where t.id in (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, idArgs...)
	if err != nil {
		return nil, err
	}
	defer detail.Close()
	byID := make(map[int64]lrclibLocalItem, len(ids))
	for detail.Next() {
		var item lrclibLocalItem
		var instrumental int
		if err := detail.Scan(&item.id, &item.title, &item.artist, &item.album,
			&item.duration, &item.plain, &item.synced, &instrumental); err != nil {
			return nil, err
		}
		item.instrumental = instrumental != 0
		byID[item.id] = item
	}
	if err := detail.Err(); err != nil {
		return nil, err
	}
	out := make([]lrclibLocalItem, 0, len(ids))
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			out = append(out, item)
		}
	}
	return out, nil
}

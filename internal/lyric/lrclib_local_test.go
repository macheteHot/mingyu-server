package lyric

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

func newLrclibTestDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lrclib.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	stmts := []string{
		`create table tracks (
			id integer primary key, name text, name_lower text,
			artist_name text, artist_name_lower text,
			album_name text, album_name_lower text, duration real, last_lyrics_id integer)`,
		`create table lyrics (
			id integer primary key, plain_lyrics text, synced_lyrics text,
			track_id integer, instrumental boolean)`,
		`insert into tracks values (1, '吻别', '吻别', '张学友', '张学友', '吻别', '吻别', 302, 10)`,
		`insert into tracks values (2, '吻别', '吻别', '张三', '张三', '翻唱', '翻唱', 250, 11)`,
		`insert into tracks values (3, '无心', '无心', '张学友', '张学友', '', '', 200, 12)`,
		`insert into tracks values (4, '想你想斷腸', '想你想斷腸', '鄧麗君', '鄧麗君', '', '', 184, 13)`,
		`insert into lyrics values (13, '[00:01.00]traditional words', null, 4, 0)`,
		`insert into lyrics values (10, 'plain', '[00:01.00]我们吻别', 1, 0)`,
		`insert into lyrics values (11, 'cover words', null, 2, 0)`,
		`insert into lyrics values (12, null, '[00:01.00]instrumental', 3, 1)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
	return path
}

func TestLrclibLocalSearch(t *testing.T) {
	path := newLrclibTestDB(t)
	p := newLrclibLocal(path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if p.Name() != "lrclib-local" {
		t.Fatalf("name = %q", p.Name())
	}

	got, err := p.Search(context.Background(), Query{Title: "吻别", Artist: "张学友", Duration: 302}, 5)
	if err != nil || len(got) == 0 {
		t.Fatalf("search = %+v, %v", got, err)
	}
	if got[0].Source != "lrclib-local" || got[0].RemoteID != "1" || !got[0].Synced || !got[0].Local {
		t.Fatalf("best = %+v", got[0])
	}
	if got[0].Content != "[00:01.00]我们吻别\n" {
		t.Fatalf("content = %q", got[0].Content)
	}

	// A traditional title finds the simplified row through the alias key.
	got, err = p.Search(context.Background(), Query{Title: "吻別", Artist: "張學友", Duration: 302}, 5)
	if err != nil || len(got) == 0 || got[0].RemoteID != "1" {
		t.Fatalf("traditional title = %+v, %v", got, err)
	}

	// The artist is a filter first; a wrong artist falls back to title only,
	// and the instrumental row is never returned.
	got, err = p.Search(context.Background(), Query{Title: "吻别", Artist: "不存在", Duration: 250}, 5)
	if err != nil || len(got) != 2 {
		t.Fatalf("title fallback = %+v, %v", got, err)
	}
	// A recording LRCLIB knows is instrumental yields the fixed pure-music
	// lyric instead of nothing.
	got, err = p.Search(context.Background(), Query{Title: "无心", Artist: "张学友", Duration: 200}, 5)
	if err != nil || len(got) != 1 || !got[0].Instrumental || got[0].Content != InstrumentalLRC {
		t.Fatalf("instrumental = %+v, %v", got, err)
	}

	// A Simplified library finds the Traditional row, even though the artist is
	// stored in the other script too.
	got, err = p.Search(context.Background(), Query{Title: "想你想断肠", Artist: "邓丽君", Duration: 184}, 5)
	if err != nil || len(got) == 0 || got[0].RemoteID != "4" {
		t.Fatalf("traditional row = %+v, %v", got, err)
	}

	// Downloaded files often carry a qualifier the dump does not store.
	got, err = p.Search(context.Background(), Query{Title: "吻别 (Album Version)", Artist: "张学友", Duration: 302}, 5)
	if err != nil || len(got) == 0 || got[0].RemoteID != "1" {
		t.Fatalf("qualified title = %+v, %v", got, err)
	}
}

func TestStripBrackets(t *testing.T) {
	cases := map[string]string{
		"逍遥自在 (Album Version)": "逍遥自在",
		"【原创】小路":               "小路",
		"Song [Live] - Extra":  "Song - Extra",
		"(Album Version)":      "(Album Version)",
		"夜来香":                  "夜来香",
		// A language qualifier changes the words, so it is never dropped.
		"何日君再来（日文版）":  "何日君再来（日文版）",
		"想你想断肠 (印尼语)": "想你想断肠 (印尼语)",
		"甜蜜的小雨 (日文版)": "甜蜜的小雨 (日文版)",
		"漫步人生路（粤语版）":  "漫步人生路（粤语版）",
	}
	for in, want := range cases {
		if got := stripBrackets(in); got != want {
			t.Errorf("stripBrackets(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLrclibLocalMissingFile(t *testing.T) {
	p := newLrclibLocal(filepath.Join(t.TempDir(), "missing.sqlite3"),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	got, err := p.Search(context.Background(), Query{Title: "吻别"}, 5)
	if err != nil || got != nil {
		t.Fatalf("missing dump = %+v, %v", got, err)
	}
}

func TestLrclibKey(t *testing.T) {
	cases := map[string]string{
		"Don't Stop!":       "dont stop",
		"AC/DC":             "ac dc",
		"Comunicações":      "comunicacoes",
		"  Hello   World  ": "hello world",
		"吻别":                "吻别",
	}
	for in, want := range cases {
		if got := lrclibKey(in); got != want {
			t.Errorf("lrclibKey(%q) = %q, want %q", in, got, want)
		}
	}
}

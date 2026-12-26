// Command lyric-simplify converts existing Chinese lyrics in place. Run once
// without -apply, then back up SQLite and sidecars and stop writers before applying.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

func main() {
	dbPath := flag.String("db", "", "absolute path to mingyu.db")
	root := flag.String("library", "", "absolute path to audio library")
	apply := flag.Bool("apply", false, "update files and database (default: dry run)")
	flag.Parse()
	if !filepath.IsAbs(*dbPath) || !filepath.IsAbs(*root) || *root == "/" {
		log.Fatal("provide -db and -library absolute paths")
	}
	if textutil.Simplify("繁體歌詞") != "繁体歌词" {
		log.Fatal("OpenCC unavailable")
	}
	if err := run(*dbPath, *root, *apply); err != nil {
		log.Fatal(err)
	}
}

type change struct{ key, old, next, oldWords, words string }

func run(path, root string, apply bool) error {
	mode := "ro"
	if apply {
		mode = "rw"
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query(`select track_id,content,word_timing from lyric`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var records, files []change
	var count, wordChanges, fileCount int
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.key, &c.old, &c.oldWords); err != nil {
			return err
		}
		count++
		c.next, c.words, err = lyric.SimplifyStored(c.old, c.oldWords)
		if err != nil {
			return fmt.Errorf("%s: %w", c.key, err)
		}
		if c.words != c.oldWords {
			wordChanges++
		}
		if c.next != c.old || c.words != c.oldWords {
			records = append(records, c)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !strings.EqualFold(filepath.Ext(p), ".lrc") || !d.Type().IsRegular() {
			return nil
		}
		fileCount++
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		old := string(raw)
		decoded := textutil.CleanText(old)
		if !utf8.ValidString(decoded) || (!utf8.Valid(raw) && strings.ContainsRune(decoded, '�')) {
			return fmt.Errorf("unknown encoding: %s", p)
		}
		next := lyric.SimplifyLRC(decoded)
		if next != decoded {
			files = append(files, change{key: p, old: old, next: next})
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("apply=%t rows=%d changed=%d word_changes=%d files=%d changed=%d\n", apply, count, len(records), wordChanges, fileCount, len(files))
	if !apply {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := store.Now()
	for _, c := range records {
		res, err := tx.Exec(`update lyric set content=?,word_timing=?,updated_at=? where track_id=? and content=? and word_timing=?`, c.next, c.words, now, c.key, c.old, c.oldWords)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("changed during conversion: %s", c.key)
		}
	}
	done := 0
	committed := false
	defer func() {
		if !committed {
			for _, c := range files[:done] {
				if err := lyric.WriteLRC(c.key, c.old); err != nil {
					log.Printf("restore %s: %v", c.key, err)
				}
			}
		}
	}()
	for _, c := range files {
		data, err := os.ReadFile(c.key)
		if err != nil {
			return err
		}
		if string(data) != c.old {
			return fmt.Errorf("modified during conversion: %s", c.key)
		}
		if err := lyric.WriteLRC(c.key, c.next); err != nil {
			return err
		}
		done++
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

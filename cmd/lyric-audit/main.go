// Command lyric-audit reports library metadata that was stored as mojibake
// (GBK tags ffprobe could not decode, lossy filename conversions, broken
// charsets) and checks whether WAV files still carry recoverable RIFF INFO.
//
// Run it against the database of a stopped server:
//
//	go run ./cmd/lyric-audit -db /data/mingyu.db
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/textutil"
)

type trackRow struct {
	id     string
	title  string
	suffix string
	path   string
	artist string
	album  string
	bad    []string
}

func main() {
	dbPath := flag.String("db", "data/mingyu.db", "path to mingyu.db")
	root := flag.String("root", "", "library root (defaults to the library table)")
	samples := flag.Int("samples", 20, "sample rows to print")
	flag.Parse()

	db, err := sql.Open("sqlite", "file:"+*dbPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		fmt.Fprintln(os.Stderr, "open database:", err)
		os.Exit(1)
	}
	defer db.Close()

	libRoot := strings.TrimSpace(*root)
	if libRoot == "" {
		_ = db.QueryRow(`select root_path from library order by id limit 1`).Scan(&libRoot)
	}

	rows, err := db.Query(`select t.id, t.title, t.suffix, t.file_path,
		coalesce(ar.name, ''), coalesce(al.name, '')
		from track t
		left join artist ar on ar.id = t.artist_id
		left join album al on al.id = t.album_id
		where t.missing = 0`)
	if err != nil {
		fmt.Fprintln(os.Stderr, "query tracks:", err)
		os.Exit(1)
	}
	defer rows.Close()

	var (
		all           []trackRow
		total         int
		fieldBad      = map[string]int{}
		suffixBad     = map[string]int{}
		recoverable   int
		unrecoverable int
	)
	for rows.Next() {
		var row trackRow
		if err := rows.Scan(&row.id, &row.title, &row.suffix, &row.path, &row.artist, &row.album); err != nil {
			fmt.Fprintln(os.Stderr, "scan track:", err)
			os.Exit(1)
		}
		total++
		for _, field := range []struct {
			name  string
			value string
		}{
			{"title", row.title},
			{"artist", row.artist},
			{"album", row.album},
			{"path", row.path},
		} {
			if textutil.LooksMojibake(field.value) {
				row.bad = append(row.bad, field.name)
				fieldBad[field.name]++
			}
		}
		if len(row.bad) == 0 {
			continue
		}
		all = append(all, row)
		suffixBad[strings.ToLower(row.suffix)]++
	}

	var badLyrics, totalLyrics int
	if err := db.QueryRow(`select count(*) from lyric`).Scan(&totalLyrics); err == nil {
		_ = db.QueryRow(`select count(*) from lyric where instr(content, char(65533)) > 0`).Scan(&badLyrics)
	}

	fmt.Printf("tracks: %d, with mojibake: %d\n", total, len(all))
	if len(fieldBad) > 0 {
		names := make([]string, 0, len(fieldBad))
		for name := range fieldBad {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			parts = append(parts, fmt.Sprintf("%s=%d", name, fieldBad[name]))
		}
		fmt.Println("fields:", strings.Join(parts, " "))
	}
	if len(suffixBad) > 0 {
		names := make([]string, 0, len(suffixBad))
		for name := range suffixBad {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			parts = append(parts, fmt.Sprintf("%s=%d", name, suffixBad[name]))
		}
		fmt.Println("suffixes:", strings.Join(parts, " "))
	}
	fmt.Printf("lyrics: %d, with mojibake: %d\n", totalLyrics, badLyrics)

	// WAV files often still have readable names in the RIFF INFO chunk.
	for _, row := range all {
		if !strings.EqualFold(row.suffix, "wav") || libRoot == "" {
			continue
		}
		full := filepath.Join(libRoot, filepath.FromSlash(row.path))
		info := scanner.WAVInfoTags(full)
		if info["IART"] != "" || info["INAM"] != "" {
			recoverable++
		} else {
			unrecoverable++
		}
	}
	if recoverable+unrecoverable > 0 {
		fmt.Printf("wav recoverable from RIFF INFO: %d, not recoverable: %d\n", recoverable, unrecoverable)
	}

	if len(all) > 0 && *samples > 0 {
		fmt.Println("\nsamples:")
		shown := 0
		for _, row := range all {
			if shown >= *samples {
				break
			}
			shown++
			fmt.Printf("- %s %s %q / %q / %q\n", row.id, strings.Join(row.bad, ","), row.title, row.artist, row.album)
			if libRoot != "" && strings.EqualFold(row.suffix, "wav") {
				info := scanner.WAVInfoTags(filepath.Join(libRoot, filepath.FromSlash(row.path)))
				if info["IART"] != "" || info["INAM"] != "" {
					fmt.Printf("    INFO artist=%q title=%q album=%q\n", info["IART"], info["INAM"], info["IPRD"])
				}
			}
		}
	}
}

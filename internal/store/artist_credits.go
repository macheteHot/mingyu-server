package store

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// ArtistRef is one ordered artist credit on a track.
type ArtistRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

func artistIDFor(name string) string {
	sum := sha1.Sum([]byte(name))
	return "ar-" + hex.EncodeToString(sum[:])[:16]
}

// migrateArtistCredits backfills track.artist_credit and track_artist from the
// legacy single artist_id/name. It is idempotent and runs once per database.
func migrateArtistCredits(tx *sql.Tx) error {
	var version string
	err := tx.QueryRow(`select value from setting where key = 'artist_credit.version'`).Scan(&version)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if version == "1" {
		return nil
	}
	rows, err := tx.Query(`select t.id, coalesce(t.artist_credit,''), t.artist_id, coalesce(ar.name,'')
		from track t left join artist ar on ar.id = t.artist_id`)
	if err != nil {
		return err
	}
	type legacy struct{ id, credit, artistID, artistName string }
	var items []legacy
	for rows.Next() {
		var v legacy
		if err := rows.Scan(&v.id, &v.credit, &v.artistID, &v.artistName); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, v)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	now := Now()
	for _, v := range items {
		raw := strings.TrimSpace(v.credit)
		if raw == "" {
			raw = strings.TrimSpace(v.artistName)
		}
		if raw == "" {
			continue
		}
		parts := textutil.ArtistParts(raw)
		if len(parts) == 0 {
			parts = []string{raw}
		}
		primaryID := ""
		for i, part := range parts {
			id := artistIDFor(part)
			if i == 0 {
				primaryID = id
			}
			if _, err := tx.Exec(`insert or ignore into artist (id, name, alias, sort_name, cover_art_id, created_at)
				values (?, ?, ?, ?, '', ?)`, id, part, textutil.Simplify(part), part, now); err != nil {
				return err
			}
			role := ""
			if i == 0 {
				role = "primary"
			}
			if _, err := tx.Exec(`insert or ignore into track_artist (track_id, artist_id, position, role)
				values (?, ?, ?, ?)`, v.id, id, i, role); err != nil {
				return err
			}
		}
		if primaryID == "" {
			primaryID = v.artistID
		}
		if _, err := tx.Exec(`update track set artist_id = ?, artist_credit = ? where id = ?`,
			primaryID, raw, v.id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`insert into setting(key, value) values('artist_credit.version', '1')
		on conflict(key) do update set value = excluded.value`)
	return err
}

// migrateAlbumArtistCredits retargets albums whose artist row was an old
// combined credit (for example "伍佰 & China Blue") to the primary split
// artist. Album IDs stay stable, while linked artist pages now resolve.
func migrateAlbumArtistCredits(tx *sql.Tx) error {
	var version string
	err := tx.QueryRow(`select value from setting where key = 'album_artist_credit.version'`).Scan(&version)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if version == "1" {
		return nil
	}
	rows, err := tx.Query(`select al.id, al.artist_id, coalesce(ar.name,'')
		from album al join artist ar on ar.id = al.artist_id
		where not exists (select 1 from track_artist ta where ta.artist_id = al.artist_id)`)
	if err != nil {
		return err
	}
	type legacyAlbum struct{ id, artistID, artistName string }
	var albums []legacyAlbum
	for rows.Next() {
		var v legacyAlbum
		if err := rows.Scan(&v.id, &v.artistID, &v.artistName); err != nil {
			_ = rows.Close()
			return err
		}
		albums = append(albums, v)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	now := Now()
	for _, v := range albums {
		parts := textutil.ArtistParts(v.artistName)
		if len(parts) < 2 {
			continue
		}
		primaryID := artistIDFor(parts[0])
		if _, err := tx.Exec(`insert or ignore into artist (id, name, alias, sort_name, cover_art_id, created_at)
			values (?, ?, ?, ?, '', ?)`,
			primaryID, parts[0], textutil.Simplify(parts[0]), parts[0], now); err != nil {
			return err
		}
		if _, err := tx.Exec(`update album set artist_id = ? where id = ?`, primaryID, v.id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`insert into setting(key, value) values('album_artist_credit.version', '1')
		on conflict(key) do update set value = excluded.value`)
	return err
}

func syncTrackArtistsTx(ctx context.Context, tx *sql.Tx, trackID string, artists []ArtistRef) error {
	if _, err := tx.ExecContext(ctx, `delete from track_artist where track_id = ?`, trackID); err != nil {
		return err
	}
	seen := map[string]bool{}
	pos := 0
	for _, a := range artists {
		a.ID = strings.TrimSpace(a.ID)
		a.Name = strings.TrimSpace(a.Name)
		if a.ID == "" || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		name := a.Name
		if name == "" {
			name = a.ID
		}
		if _, err := tx.ExecContext(ctx,
			`insert or ignore into artist (id, name, alias, sort_name, cover_art_id, created_at)
			 values (?, ?, ?, ?, '', ?)`,
			a.ID, name, textutil.Simplify(name), name, Now()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`insert into track_artist (track_id, artist_id, position, role) values (?, ?, ?, ?)`,
			trackID, a.ID, pos, a.Role); err != nil {
			return err
		}
		pos++
	}
	return nil
}

func (s *Store) loadTrackArtists(ctx context.Context, list []Track) error {
	if len(list) == 0 {
		return nil
	}
	byID := make(map[string]int, len(list))
	placeholders := make([]byte, 0, len(list)*2)
	args := make([]any, 0, len(list))
	for i := range list {
		list[i].Artists = nil
		byID[list[i].ID] = i
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args = append(args, list[i].ID)
	}
	rows, err := s.db.QueryContext(ctx,
		`select ta.track_id, ta.artist_id, coalesce(ar.name,''), ta.role
		   from track_artist ta left join artist ar on ar.id = ta.artist_id
		  where ta.track_id in (`+string(placeholders)+`)
		  order by ta.track_id, ta.position, ta.artist_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var trackID string
		var ref ArtistRef
		if err := rows.Scan(&trackID, &ref.ID, &ref.Name, &ref.Role); err != nil {
			return err
		}
		if idx, ok := byID[trackID]; ok {
			list[idx].Artists = append(list[idx].Artists, ref)
		}
	}
	return rows.Err()
}

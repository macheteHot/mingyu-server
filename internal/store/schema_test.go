package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenAppliesSchemaIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.db")
	for range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"track", "track_fts", "source_prefix", "lyric_translation_task", "state_revision"} {
			var n int
			if err := s.DB().QueryRow(`select count(*) from sqlite_master where name = ?`, table).Scan(&n); err != nil || n != 1 {
				t.Fatalf("%s: %d %v", table, n, err)
			}
		}
		var rev int
		if err := s.DB().QueryRow(`select revision from state_revision where id = 1`).Scan(&rev); err != nil {
			t.Fatalf("state_revision seed: %v", err)
		}
		_ = s.Close()
	}
}

func TestOpenDeduplicatesPlaylistItems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table playlist_item (
		id integer primary key autoincrement,
		playlist_id text not null,
		track_id text not null,
		added_at integer);
		insert into playlist_item (playlist_id, track_id, added_at) values
		  ('pl', 'a', 1), ('pl', 'b', 2), ('pl', 'a', 3);`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var count int
	if err := s.DB().QueryRow(`select count(*) from playlist_item where playlist_id = 'pl' and track_id = 'a'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("duplicate playlist items after migration = %d", count)
	}
	var keptID int
	if err := s.DB().QueryRow(`select id from playlist_item where playlist_id = 'pl' and track_id = 'b'`).Scan(&keptID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`insert into playlist_item (playlist_id, track_id) values ('pl', 'b')`); err == nil {
		t.Fatal("unique playlist item index not enforced")
	}
}

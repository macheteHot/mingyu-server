package store

import (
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

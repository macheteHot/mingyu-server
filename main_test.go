package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateLegacyDBRenamesFiles(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "online-music.db")
	newPath := filepath.Join(dir, "mingyu.db")
	for suffix, content := range map[string]string{"": "db", "-wal": "wal", "-shm": "shm"} {
		if err := os.WriteFile(legacy+suffix, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateLegacyDB(newPath); err != nil {
		t.Fatal(err)
	}
	for suffix, want := range map[string]string{"": "db", "-wal": "wal", "-shm": "shm"} {
		if data, err := os.ReadFile(newPath + suffix); err != nil || string(data) != want {
			t.Fatalf("new%s = %q %v", suffix, data, err)
		}
		if _, err := os.Stat(legacy + suffix); !os.IsNotExist(err) {
			t.Fatalf("legacy%s still exists", suffix)
		}
	}
	// An existing new database is never overwritten by a legacy leftover.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "online-music.db"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "mingyu.db"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrateLegacyDB(filepath.Join(other, "mingyu.db")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(other, "mingyu.db")); string(data) != "new" {
		t.Fatalf("existing db overwritten: %q", data)
	}
}

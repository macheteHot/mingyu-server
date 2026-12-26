package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupFileBeforeUpgrade(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "live.db")
	dir := filepath.Join(root, "manual")
	if err := BackupFile(t.Context(), source, dir); err == nil {
		t.Fatal("created missing source")
	}
	s, err := Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := BackupFile(t.Context(), source, dir); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("backups = %v, %v", files, err)
	}
}

func TestBackupOnlineRestore(t *testing.T) {
	root := t.TempDir()
	s, err := Open(filepath.Join(root, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB().Exec(`insert into setting(key,value) values('test','committed')`); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`update setting set value='later' where key='test'`); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Backup(t.Context(), filepath.Join(root, "Bob's #1 ? backups"), 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "restore", "mingyu.db")
	if err := RestoreBackup(t.Context(), snapshot, dest); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{snapshot, dest} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("permissions: %v %v", info, err)
		}
	}
	if err := RestoreBackup(t.Context(), snapshot, dest); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite: %v", err)
	}
	restored, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for db, want := range map[*Store]string{s: "later", restored: "committed"} {
		var got string
		if err := db.DB().QueryRow(`select value from setting where key='test'`).Scan(&got); err != nil || got != want {
			t.Fatalf("got %q want %q: %v", got, want, err)
		}
	}
}

func TestBackupRetention(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "mingyu.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	other := filepath.Join(dir, "mingyu-backup-manual.db")
	if err := os.WriteFile(other, []byte("manual"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "mingyu-backup-20000101T000000.000000000Z-0123456789abcdef.db")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, keep := range []int{0, 0, 2} {
		path, err := s.Backup(t.Context(), dir, keep)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Fatalf("old backup: %v", err)
	}
	for _, path := range []string{paths[1], paths[2], link, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Backup(ctx, dir, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths[1]); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreBackupRejectsUnsafeInputs(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "dest.db")
	bad := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(bad, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, "foreign.db")
	db, err := sql.Open("sqlite", foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table track(id text)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reject := func(src string) {
		t.Helper()
		if err := RestoreBackup(t.Context(), src, dest); err == nil {
			t.Fatalf("accepted %s", src)
		}
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			t.Fatalf("destination left behind: %v", err)
		}
	}
	reject(bad)
	reject(foreign)
	reject(dir)
	src := filepath.Join(dir, "src.db")
	s, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{src + "-wal", dest + "-wal", dest + "-shm", dest + "-journal"} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
		reject(src)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("missing", dest); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(t.Context(), src, dest); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, ".mingyu-*")); len(matches) != 0 {
		t.Fatal(matches)
	}
}

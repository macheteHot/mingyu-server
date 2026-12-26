package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const backupStamp = "20060102T150405.000000000Z"

var backupName = regexp.MustCompile(`^mingyu-backup-[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[a-f0-9]{16}\.db$`)

// BackupFile reads an existing database without opening the writable store.
func BackupFile(ctx context.Context, source, dir string) error {
	abs, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = (&Store{db: db}).Backup(ctx, dir, 0)
	return err
}

// Backup takes a consistent SQLite snapshot while the server is running.
// keep <= 0 disables pruning. A pruning error still returns the published path.
func (s *Store) Backup(ctx context.Context, dir string, keep int) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("backup directory is required")
	}
	var nonce [8]byte
	rand.Read(nonce[:])
	name := fmt.Sprintf("mingyu-backup-%s-%x.db", time.Now().UTC().Format(backupStamp), nonce)
	path := filepath.Join(dir, name)
	err := publishSQLite(ctx, path, func(tmp string) error {
		// SQLite reads the committed snapshot, including pages still in the WAL.
		_, err := s.db.ExecContext(ctx, `VACUUM main INTO ?`, tmp)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("backup SQLite: %w", err)
	}
	if keep <= 0 {
		return path, nil
	}
	entries, err := os.ReadDir(dir) // sorted by name, oldest first
	if err != nil {
		return path, err
	}
	keep-- // Always keep the new snapshot, even after a clock rollback.
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Name() == name || !e.Type().IsRegular() || !backupName.MatchString(e.Name()) {
			continue
		}
		keep--
		if keep < 0 {
			if err := ctx.Err(); err != nil {
				return path, err
			}
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) {
				return path, fmt.Errorf("prune SQLite backup: %w", err)
			}
		}
	}
	return path, nil
}

// RestoreBackup restores a standalone snapshot to a new database. The server
// must be stopped; neither endpoint may have outstanding SQLite sidecars.
func RestoreBackup(ctx context.Context, source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("expected a nonempty regular SQLite backup: %s", source)
	}
	if err := noSQLiteSidecars(source); err != nil {
		return err
	}
	return publishSQLite(ctx, destination, func(tmp string) error {
		in, err := os.Open(source)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(tmp, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer out.Close()
		buf := make([]byte, 128*1024)
		for remaining := info.Size(); remaining > 0; {
			if err := ctx.Err(); err != nil {
				return err
			}
			chunk := buf[:min(remaining, int64(len(buf)))]
			if _, err := io.ReadFull(in, chunk); err != nil {
				return err
			}
			if _, err := out.Write(chunk); err != nil {
				return err
			}
			remaining -= int64(len(chunk))
		}
		return nil
	})
}

func noSQLiteSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			return fmt.Errorf("SQLite sidecar exists: %s%s", path, suffix)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Stage on the destination filesystem. Link publishes atomically and, unlike
// Rename, cannot replace an existing file or a dangling symlink.
func publishSQLite(ctx context.Context, dest string, write func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s: %w", dest, os.ErrExist)
	} else if !os.IsNotExist(err) {
		return err
	}
	dir, err := filepath.Abs(filepath.Dir(dest))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".mingyu-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	tmp := filepath.Join(stage, "snapshot.db")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := write(tmp); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := validateSQLiteBackup(ctx, tmp); err != nil {
		return fmt.Errorf("validate SQLite snapshot: %w", err)
	}
	if err := noSQLiteSidecars(dest); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Link(tmp, dest)
}

func validateSQLiteBackup(ctx context.Context, path string) error {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity_check: %s", result)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='table'
		AND name IN ('user','track','album','artist','playlist','playlist_item','setting','playback_events')`).Scan(&count); err != nil {
		return err
	}
	if count != 8 {
		return fmt.Errorf("missing Mingyu application tables")
	}
	return nil
}

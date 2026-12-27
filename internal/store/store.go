// Package store owns the SQLite database and the queries against it.
package store

import (
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Store struct {
	db *sql.DB
}

// Open creates the database file if needed and applies the idempotent schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("creating data folder: %w", err)
	}
	// Reserve the writer at Begin, before any read-modify-write transaction
	// can acquire a stale snapshot. Plain queries still read concurrently in WAL.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// SQLite writes are serialized anyway; a small pool keeps reads concurrent.
	db.SetMaxOpenConns(4)
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initializing database: %w", err)
	}
	if err := migrateInstrumentalVotes(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating instrumental votes: %w", err)
	}
	if err := migratePluginTracks(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating plugin tracks: %w", err)
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) DB() *sql.DB { return s.db }

// Now is the single place that formats timestamps, so every column agrees.
func Now() string {
	return time.Now().UTC().Format(time.RFC3339)
}

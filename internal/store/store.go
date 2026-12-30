// Package store owns the SQLite database and the queries against it.
package store

import (
	"database/sql"
	_ "embed"
	"errors"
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
	if err := migrateTrackMD5(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating track md5: %w", err)
	}
	if err := migrateTrackArtistCredit(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating track artist credit: %w", err)
	}
	if _, err := tx.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initializing database: %w", err)
	}
	if err := migrateArtistCredits(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating artist credits: %w", err)
	}
	if err := migrateAlbumArtistCredits(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating album artist credits: %w", err)
	}
	if err := migrateDuplicateArtistNames(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("deduplicating artist names: %w", err)
	}
	if err := migrateRemoveLyricCalibration(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("removing lyric calibration schema: %w", err)
	}
	if err := migrateInstrumentalVotes(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating instrumental votes: %w", err)
	}
	if err := migratePluginTracks(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating plugin tracks: %w", err)
	}
	if err := migrateAudioQualityReasons(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating audio quality reasons: %w", err)
	}
	if err := migrateAudioQualityRules(tx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating audio quality rules: %w", err)
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// migrateTrackMD5 adds track.file_md5 to databases created before md5
// tracking existed. It runs before the idempotent schema so triggers that
// reference new.file_md5 can be created safely.
func migrateTrackMD5(tx *sql.Tx) error {
	var table int
	if err := tx.QueryRow(`select count(*) from sqlite_master where type='table' and name='track'`).Scan(&table); err != nil {
		return err
	}
	if table == 0 {
		return nil
	}
	var col int
	if err := tx.QueryRow(`select count(*) from pragma_table_info('track') where name='file_md5'`).Scan(&col); err != nil {
		return err
	}
	if col > 0 {
		return nil
	}
	_, err := tx.Exec(`alter table track add column file_md5 text not null default ''`)
	return err
}

// migrateTrackArtistCredit adds track.artist_credit to existing databases so
// the original display credit stays available after splitting artist links.
func migrateTrackArtistCredit(tx *sql.Tx) error {
	var table int
	if err := tx.QueryRow(`select count(*) from sqlite_master where type='table' and name='track'`).Scan(&table); err != nil {
		return err
	}
	if table == 0 {
		return nil
	}
	var col int
	if err := tx.QueryRow(`select count(*) from pragma_table_info('track') where name='artist_credit'`).Scan(&col); err != nil {
		return err
	}
	_, err := tx.Exec(`drop index if exists track_artist`)
	if err != nil {
		return err
	}
	if col > 0 {
		return nil
	}
	_, err = tx.Exec(`alter table track add column artist_credit text not null default ''`)
	return err
}

const audioQualityVersion = "2"

// migrateAudioQualityReasons upgrades pre-release quality rows from Chinese
// display text to the enum reason/label-free format. It runs once.
func migrateAudioQualityReasons(tx *sql.Tx) error {
	var version string
	err := tx.QueryRow(`select value from setting where key = 'audio_quality.algorithm_version'`).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if version == audioQualityVersion {
		return nil
	}
	if _, err := tx.Exec(`
		update audio_quality set label = '',
		  reasons = case
		    when status <> 'done' then reasons
		    when verdict = 'genuine' then '[]'
		    when verdict = 'low_bitrate' then '["low_bitrate"]'
		    when verdict = 'fake_bitrate' then '["high_bitrate_lowpass"]'
		    when verdict = 'upsampled' then '["upsampled_empty_high_band"]'
		    when verdict = 'fake_bitdepth' then '["bit_depth_padding"]'
		    when verdict = 'suspicious' then '["rolloff_early"]'
		    when verdict = 'fake_lossless' and instr(reasons, '有损格式') > 0 then '["lossy_codec_in_lossless_container"]'
		    when verdict = 'fake_lossless' then '["cutoff_low","high_band_empty"]'
		    else reasons
		  end`); err != nil {
		return err
	}
	_, err = tx.Exec(`insert into setting(key, value) values('audio_quality.algorithm_version', ?)
		on conflict(key) do update set value = excluded.value`, audioQualityVersion)
	return err
}

// migrateAudioQualityRules re-runs fake-lossless results once after the
// bitrate-aware guard was added, so low-bitrate lossless files are no longer
// labeled fake.
func migrateAudioQualityRules(tx *sql.Tx) error {
	var version string
	err := tx.QueryRow(`select value from setting where key = 'audio_quality.rule_version'`).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if version == "3" {
		return nil
	}
	now := Now()
	if _, err := tx.Exec(`
		update audio_quality set status = 'queued', verdict = '', label = '', confidence = 0,
		   cutoff_hz = 0, nyquist_hz = 0, sample_rate = 0, bit_depth = 0, effective_bit_depth = 0,
		   bit_rate = 0, codec = '', reasons = '', metrics = '', last_error = '', attempts = 0,
		   queued_at = ?, started_at = '', analyzed_at = '', next_at = '', lease_until = '',
		   updated_at = ?
		 where verdict in ('fake_lossless', 'fake_bitrate') and status = 'done'`, now, now); err != nil {
		return err
	}
	_, err = tx.Exec(`insert into setting(key, value) values('audio_quality.rule_version', '3')
		on conflict(key) do update set value = excluded.value`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) DB() *sql.DB { return s.db }

// Now is the single place that formats timestamps, so every column agrees.
func Now() string {
	return time.Now().UTC().Format(time.RFC3339)
}

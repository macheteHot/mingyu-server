package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrateRemoveLyricCalibration(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
		create table lyric (track_id text primary key, content text not null default '', calibrated integer not null default 0);
		create table lyric_calibration_task (id text primary key, track_id text not null);
		insert into lyric(track_id, content, calibrated) values ('t1', '[00:01.000]line', 1);
		insert into lyric_calibration_task(id, track_id) values ('task1', 't1');
	`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateRemoveLyricCalibration(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var taskTables, calibratedCols int
	var content string
	if err := db.QueryRow(`select count(*) from sqlite_master where type='table' and name='lyric_calibration_task'`).Scan(&taskTables); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`select count(*) from pragma_table_info('lyric') where name='calibrated'`).Scan(&calibratedCols); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`select content from lyric where track_id='t1'`).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if taskTables != 0 || calibratedCols != 0 || content != "[00:01.000]line" {
		t.Fatalf("tables=%d cols=%d content=%q", taskTables, calibratedCols, content)
	}
}

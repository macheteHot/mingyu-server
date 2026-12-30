package store

import (
	"database/sql"
)

// migrateRemoveLyricCalibration removes the retired line-level calibration
// task table and the lyric.calibrated judgment column from existing databases.
// Existing calibrated lyric content is kept as ordinary lyrics.
func migrateRemoveLyricCalibration(tx *sql.Tx) error {
	if _, err := tx.Exec(`drop table if exists lyric_calibration_task`); err != nil {
		return err
	}
	var table int
	if err := tx.QueryRow(`select count(*) from sqlite_master where type='table' and name='lyric'`).Scan(&table); err != nil {
		return err
	}
	if table == 0 {
		return nil
	}
	var col int
	if err := tx.QueryRow(`select count(*) from pragma_table_info('lyric') where name='calibrated'`).Scan(&col); err != nil {
		return err
	}
	if col > 0 {
		if _, err := tx.Exec(`alter table lyric drop column calibrated`); err != nil {
			return err
		}
	}
	return nil
}

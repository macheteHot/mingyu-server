package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// PluginTrackPrefix is the stable public id prefix for plugin temporary songs.
// A downloaded library track reuses the same id, so clients update in place.
const PluginTrackPrefix = "so-p-"

// PluginTrack is a plugin temporary song before or during its download. Once a
// matching track row exists the same id becomes a library song.
type PluginTrack struct {
	ID            string
	Source        string
	RemoteID      string
	Prefix        string
	Title         string
	Artist        string
	Duration      int
	DownloadState string
	DownloadError string
	UpdatedAt     string
}

// EnsurePluginTrack returns the stable public id and metadata for a plugin
// temporary song, creating or refreshing one row by (source, remote_id). If the
// song already exists in the library, its track id is returned instead so a
// downloaded song keeps its identity.
func (s *Store) EnsurePluginTrack(ctx context.Context, source, prefix, remoteID, title, artist string, duration int) (PluginTrack, error) {
	source = strings.TrimSpace(source)
	prefix = strings.TrimSpace(prefix)
	remoteID = strings.TrimSpace(remoteID)
	if source == "" || remoteID == "" {
		return PluginTrack{}, errors.New("plugin track source and remote id are required")
	}
	if duration < 0 {
		duration = 0
	}
	var localID, localTitle, localArtist string
	var localDuration int
	err := s.db.QueryRowContext(ctx, `select t.id, t.title, coalesce(nullif(t.artist_credit,''),ar.name,''), cast(t.duration+0.5 as integer)
		from track t left join artist ar on ar.id=t.artist_id
		where t.origin_type=? and t.origin_id=? limit 1`, source, remoteID).
		Scan(&localID, &localTitle, &localArtist, &localDuration)
	if err == nil {
		return PluginTrack{
			ID: localID, Source: source, Prefix: prefix, RemoteID: remoteID,
			Title: localTitle, Artist: localArtist, Duration: localDuration,
			DownloadState: "done", UpdatedAt: Now(),
		}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return PluginTrack{}, err
	}

	id := PluginTrackPrefix + NewID()
	now := Now()
	var pt PluginTrack
	err = s.db.QueryRowContext(ctx, `insert into plugin_track
		(id, source, remote_id, prefix, title, artist, duration,
		 download_state, download_error, download_updated_at, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, 'preview', '', '', ?, ?)
		on conflict(source, remote_id) do update set
		  prefix = case when excluded.prefix <> '' then excluded.prefix else plugin_track.prefix end,
		  title = case when excluded.title <> '' then excluded.title else plugin_track.title end,
		  artist = case when excluded.artist <> '' then excluded.artist else plugin_track.artist end,
		  duration = case when excluded.duration > 0 then excluded.duration else plugin_track.duration end,
		  updated_at = excluded.updated_at
		returning id, source, remote_id, prefix, title, artist, duration,
		  download_state, download_error, download_updated_at`,
		id, source, remoteID, prefix, title, artist, duration, now, now).Scan(
		&pt.ID, &pt.Source, &pt.RemoteID, &pt.Prefix, &pt.Title, &pt.Artist, &pt.Duration,
		&pt.DownloadState, &pt.DownloadError, &pt.UpdatedAt)
	if err != nil {
		return PluginTrack{}, err
	}
	return pt, nil
}

// ListPluginTracks loads the known plugin temporary songs among ids in one
// query, keyed by stable id.
func (s *Store) ListPluginTracks(ctx context.Context, ids []string) (map[string]PluginTrack, error) {
	out := map[string]PluginTrack{}
	if len(ids) == 0 {
		return out, nil
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(unique)), ",")
	args := make([]any, len(unique))
	for i, id := range unique {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `select id, source, remote_id, prefix, title, artist, duration,
		download_state, download_error, download_updated_at
		from plugin_track where id in (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pt PluginTrack
		if err := rows.Scan(&pt.ID, &pt.Source, &pt.RemoteID, &pt.Prefix, &pt.Title, &pt.Artist, &pt.Duration,
			&pt.DownloadState, &pt.DownloadError, &pt.UpdatedAt); err != nil {
			return nil, err
		}
		out[pt.ID] = pt
	}
	return out, rows.Err()
}

// PluginTrackByPrefix resolves a plugin temporary song using the source short
// prefix and remote id.
func (s *Store) PluginTrackByPrefix(ctx context.Context, prefix, remoteID string) (PluginTrack, error) {
	prefix = strings.TrimSpace(prefix)
	remoteID = strings.TrimSpace(remoteID)
	if prefix == "" || remoteID == "" {
		return PluginTrack{}, ErrNotFound
	}
	var id string
	err := s.db.QueryRowContext(ctx, `select id from plugin_track where prefix = ? and remote_id = ? limit 1`,
		prefix, remoteID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return PluginTrack{}, ErrNotFound
	}
	if err != nil {
		return PluginTrack{}, err
	}
	return s.PluginTrack(ctx, id)
}

// PluginTrack loads one plugin temporary song by stable id.
func (s *Store) PluginTrack(ctx context.Context, id string) (PluginTrack, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return PluginTrack{}, ErrNotFound
	}
	var pt PluginTrack
	err := s.db.QueryRowContext(ctx, `select id, source, remote_id, prefix, title, artist, duration,
		download_state, download_error, download_updated_at
		from plugin_track where id = ?`, id).Scan(
		&pt.ID, &pt.Source, &pt.RemoteID, &pt.Prefix, &pt.Title, &pt.Artist, &pt.Duration,
		&pt.DownloadState, &pt.DownloadError, &pt.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PluginTrack{}, ErrNotFound
	}
	return pt, err
}

// PluginTrackBySource loads one plugin temporary song by source and remote id.
func (s *Store) PluginTrackBySource(ctx context.Context, source, remoteID string) (PluginTrack, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `select id from plugin_track where source = ? and remote_id = ?`,
		strings.TrimSpace(source), strings.TrimSpace(remoteID)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return PluginTrack{}, ErrNotFound
	}
	if err != nil {
		return PluginTrack{}, err
	}
	return s.PluginTrack(ctx, id)
}

// SetPluginTrackDownloadState records the persisted download state for a
// plugin temporary song. Rows that do not exist are left untouched.
func (s *Store) SetPluginTrackDownloadState(ctx context.Context, source, remoteID, state, errMsg string) error {
	if len([]rune(errMsg)) > 500 {
		errMsg = string([]rune(errMsg)[:500])
	}
	_, err := s.db.ExecContext(ctx, `update plugin_track
		set download_state = ?, download_error = ?, download_updated_at = ?, updated_at = ?
		where source = ? and remote_id = ?`, state, errMsg, Now(), Now(), source, remoteID)
	return err
}

// ResetStalePluginTrackDownloads marks interrupted in-memory downloads as
// failed after a restart so clients stop polling dead plugin ids.
func (s *Store) ResetStalePluginTrackDownloads(ctx context.Context) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `update plugin_track
		set download_state = 'failed', download_error = '下载中断',
		    download_updated_at = ?, updated_at = ?
		where download_state = 'downloading'`, now, now)
	return err
}

// migratePluginTracks performs the one-time upgrade from the legacy FM-only
// preview table to the unified plugin_track model. Old FM preview rows and
// references are intentionally discarded (no migration keeps preview data).
func migratePluginTracks(tx *sql.Tx) error {
	var old int
	if err := tx.QueryRow(`select count(*) from sqlite_master where type='table' and name='fm_preview'`).Scan(&old); err != nil {
		return err
	}
	if old == 0 {
		return nil
	}
	stmts := []string{
		`drop table if exists fm_preview`,
		`delete from fm_log`,
		`delete from fm_mix`,
		`delete from annotation where item_type = 'track' and item_id like 'so-fm-%'
		   and not exists (select 1 from track where track.id = annotation.item_id)`,
		`delete from playlist_item where track_id like 'so-fm-%'
		   and not exists (select 1 from track where track.id = playlist_item.track_id)`,
		`delete from now_playing where media_id like 'so-fm-%'
		   and not exists (select 1 from track where track.id = now_playing.media_id)`,
		`delete from playback_events where song_id like 'so-fm-%'
		   and not exists (select 1 from track where track.id = playback_events.song_id)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

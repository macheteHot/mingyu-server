package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

type TrackMetadata struct {
	Title, Artist, Album, AlbumArtist, Genre string
	Year, TrackNo, DiscNo                    int
	Label, ISRC, UPC, Language               string
}

// A cleanup can finish while ffprobe is running. Check ownership again under
// the writer transaction, including when a renamed file is reconciled.
func refreshProtectedTrack(ctx context.Context, tx *sql.Tx, id string, t Track) (bool, error) {
	result, err := tx.ExecContext(ctx, `update track set library_id=?,file_path=?,duration=?,size=?,file_mtime=?,file_md5=?,
 suffix=?,content_type=?,bit_rate=?,bit_depth=?,codec=?,sample_rate=?,channels=?,missing=0,updated_at=?
 where id=? and (locked=1 or exists(select 1 from track_metadata m where m.track_id=track.id))`,
		t.LibraryID, t.FilePath, t.Duration, t.Size, t.FileMTime, t.FileMD5, t.Suffix, t.ContentType, t.BitRate, t.BitDepth, t.Codec, t.SampleRate, t.Channels, Now(), id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// MetadataByPath also includes missing tracks that have just reappeared.
func (s *Store) MetadataByPath(ctx context.Context, libraryID int, path string) (*Track, error) {
	row := s.db.QueryRowContext(ctx, `select `+trackColumns+trackJoins+` where t.library_id=? and t.file_path=?
 and (t.locked=1 or exists(select 1 from track_metadata m where m.track_id=t.id))`, libraryID, path)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	list := []Track{t}
	if err := s.loadTrackArtists(ctx, list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// SaveTrackMetadata changes catalog fields and artist credits atomically.
// File identity, technical properties, playlist references and creation time stay intact.
func (s *Store) SaveTrackMetadata(ctx context.Context, id string, m TrackMetadata, lock, includeLocked bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	old, err := scanTrack(tx.QueryRowContext(ctx, `select `+trackColumns+trackJoins+` where t.id=? and t.missing=0`, id))
	if err != nil {
		return "", err
	}
	if old.Locked && !includeLocked {
		return "", errors.New("track is locked")
	}
	m.Title, m.Artist, m.Album = strings.TrimSpace(m.Title), strings.TrimSpace(m.Artist), strings.TrimSpace(m.Album)
	if m.Title == "" || m.Artist == "" {
		return "", errors.New("title and artist are required")
	}
	if m.AlbumArtist == "" && (old.AlbumArtistName != old.ArtistName || old.ArtistName == m.Artist) {
		m.AlbumArtist = old.AlbumArtistName
	}
	m.AlbumArtist = firstNonEmptyStore(strings.TrimSpace(m.AlbumArtist), m.Artist)
	m.Album = firstNonEmptyStore(m.Album, m.AlbumArtist)
	parts := textutil.ArtistParts(m.Artist)
	if len(parts) == 0 {
		parts = []string{m.Artist}
	}
	refs := make([]ArtistRef, 0, len(parts))
	for _, name := range parts {
		refs = append(refs, ArtistRef{ID: artistIDFor(name), Name: name})
	}
	refs[0].Role = "primary"
	if err := syncTrackArtistsTx(ctx, tx, id, refs); err != nil {
		return "", err
	}
	albumArtist := m.AlbumArtist
	if names := textutil.ArtistParts(albumArtist); len(names) > 0 {
		albumArtist = names[0]
	}
	arID := artistIDFor(albumArtist)
	albumID := CatalogID("al", m.AlbumArtist+"\x00"+m.Album)
	if m.Album == old.AlbumName && m.AlbumArtist == old.AlbumArtistName && old.AlbumID != "" {
		albumID = old.AlbumID
	}
	if _, err = tx.ExecContext(ctx, `insert or ignore into artist(id,name,alias,sort_name,cover_art_id,created_at) values(?,?,?,?,'',?)`, arID, albumArtist, textutil.Simplify(albumArtist), albumArtist, Now()); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `insert into album(id,name,alias,artist_id,year,cover_art_id,song_count,duration,created_at)
 values(?,?,?,?,?,?,0,0,?) on conflict(id) do update set year=excluded.year`, albumID, m.Album, textutil.Simplify(m.Album), arID, m.Year, albumID, Now()); err != nil {
		return "", err
	}
	if m.TrackNo <= 0 || m.TrackNo > 9999 {
		m.TrackNo = old.TrackNo
	}
	if m.DiscNo <= 0 || m.DiscNo > 9999 {
		m.DiscNo = old.DiscNo
	}
	if _, err = tx.ExecContext(ctx, `update track set title=?,sort_title=?,alias=?,artist_id=?,artist_credit=?,album_id=?,year=?,genre=?,track_no=?,disc_no=?,locked=?,updated_at=? where id=?`,
		m.Title, m.Title, textutil.Simplify(m.Title), refs[0].ID, m.Artist, albumID, m.Year, firstNonEmptyStore(m.Genre, old.Genre), m.TrackNo, m.DiscNo, lock, Now(), id); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `insert into track_metadata(track_id,label,isrc,upc,language) values(?,?,?,?,?) on conflict(track_id) do update set
 label=coalesce(nullif(excluded.label,''),label),isrc=coalesce(nullif(excluded.isrc,''),isrc),
 upc=coalesce(nullif(excluded.upc,''),upc),language=coalesce(nullif(excluded.language,''),language)`, id, m.Label, m.ISRC, m.UPC, m.Language); err != nil {
		return "", err
	}
	if lock {
		if _, err = tx.ExecContext(ctx, `delete from cleanup_queue where track_id=?`, id); err != nil {
			return "", err
		}
	}
	if err := refreshAlbumStatsTx(ctx, tx, old.AlbumID, albumID); err != nil {
		return "", err
	}
	return albumID, tx.Commit()
}

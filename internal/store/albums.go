package store

import "context"

// TracksInDuplicateAlbums lists tracks whose album name is shared by more than
// one album row. The scanner uses it to re-index those tracks after the album
// identity moved from the track artist to the album artist.
func (s *Store) TracksInDuplicateAlbums(ctx context.Context) ([]Track, error) {
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.missing = 0 and t.file_path <> ''
		  and coalesce(al.name, '') in (
		    select name from album where name <> '' group by name having count(*) > 1)`)
}

// PruneEmptyAlbums removes album rows that no track points at any more.
func (s *Store) PruneEmptyAlbums(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `delete from album
		where song_count = 0 and id not in (select distinct album_id from track where album_id <> '')`)
	return err
}

// PruneOrphanArtists removes artist rows with neither an album nor a track.
func (s *Store) PruneOrphanArtists(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `delete from artist
		where id not in (select artist_id from album where artist_id <> '')
		  and id not in (select artist_id from track where artist_id <> '')
		  and id not in (select artist_id from track_artist)`)
	return err
}

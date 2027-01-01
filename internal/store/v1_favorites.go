package store

import "context"

// ---------------------------------------------------------------------------
// v1 favorites query helpers (/api/v1/favorites)
// ---------------------------------------------------------------------------
//
// Annotations store item_type as "track", "album" or "artist" (the same values
// used by SetStar/StarredIDs/Annotations). Handlers can obtain starredAt for a
// page of items by calling Annotations(ctx, userID, itemType, ids).

// StarredTracksPage returns a page of visible starred tracks ordered by
// starred_at desc (tie broken by track id) and the total matching count.
func (s *Store) StarredTracksPage(ctx context.Context, userID string, limit, offset int) ([]Track, int, error) {
	limit, offset = v1Page(limit, offset)
	where := `an.user_id = ? and an.item_type = 'track' and an.starred_at <> '' and t.missing = 0 and t.locked = 1`

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from annotation an join track t on t.id = an.item_id where `+where,
		userID).Scan(&total); err != nil {
		return nil, 0, err
	}

	list, err := s.tracks(ctx, `select `+trackColumns+`
		 from annotation an
		 join track t on t.id = an.item_id
		 left join artist ar on ar.id = t.artist_id
		 left join album al on al.id = t.album_id
		 left join artist album_credit on album_credit.id = al.artist_id
		where `+where+`
		order by an.starred_at desc, t.id
		limit ? offset ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return v1NonNilTracks(list), total, nil
}

// StarredAlbumsPage returns a page of visible starred albums ordered by
// starred_at desc (tie broken by album id) and the total matching count.
func (s *Store) StarredAlbumsPage(ctx context.Context, userID string, limit, offset int) ([]Album, int, error) {
	limit, offset = v1Page(limit, offset)
	where := `an.user_id = ? and an.item_type = 'album' and an.starred_at <> ''
		and al.song_count > 0
		and exists (select 1 from track tv where tv.album_id = al.id and tv.missing = 0 and tv.locked = 1)`

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from annotation an join album al on al.id = an.item_id where `+where,
		userID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `select `+albumColumns+`
		 from annotation an
		 join album al on al.id = an.item_id
		 left join artist ar on ar.id = al.artist_id
		where `+where+`
		order by an.starred_at desc, al.id
		limit ? offset ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	list, err := scanAlbums(rows)
	if err != nil {
		return nil, 0, err
	}
	return v1NonNilAlbums(list), total, nil
}

// StarredArtistsPage returns a page of visible starred artists (with stats)
// ordered by starred_at desc (tie broken by artist id) and the total count.
func (s *Store) StarredArtistsPage(ctx context.Context, userID string, limit, offset int) ([]ArtistStat, int, error) {
	limit, offset = v1Page(limit, offset)
	where := artistVisibleWhere + `
		and exists (select 1 from annotation an
		            where an.user_id = ? and an.item_type = 'artist'
		              and an.item_id = a.id and an.starred_at <> '')`

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from artist a where `+where, userID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, artistStatsSQL+where+`
		order by (select an.starred_at from annotation an
		           where an.user_id = ? and an.item_type = 'artist' and an.item_id = a.id) desc,
		         a.sort_name collate nocase, a.id
		limit ? offset ?`, userID, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]ArtistStat, 0)
	for rows.Next() {
		var a ArtistStat
		if err := rows.Scan(&a.ID, &a.Name, &a.SortName, &a.CreatedAt,
			&a.CoverArtID, &a.AlbumCount, &a.SongCount, &a.Bio, &a.Aliases); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// StarredSong is one starred song entry. Either Track or Plugin is set: a
// downloaded/local library track or a plugin temporary song without a track.
type StarredSong struct {
	ID        string
	StarredAt string
	Track     *Track
	Plugin    *PluginTrack
}

// StarredSongsPage returns a mixed page of starred library tracks and plugin
// temporary songs ordered by starred_at desc (tie broken by id).
func (s *Store) StarredSongsPage(ctx context.Context, userID string, limit, offset int) ([]StarredSong, int, error) {
	limit, offset = v1Page(limit, offset)
	const from = ` from annotation an
		left join track t on t.id = an.item_id and t.missing = 0 and t.locked = 1
		left join plugin_track p on p.id = an.item_id
		  and not exists (select 1 from track h where h.id = an.item_id and h.missing = 0 and h.locked = 0)
		where an.user_id = ? and an.item_type = 'track' and an.starred_at <> ''
		  and (t.id is not null or p.id is not null)`
	var total int
	if err := s.db.QueryRowContext(ctx, `select count(*)`+from, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `select an.item_id, an.starred_at`+from+`
		order by an.starred_at desc, an.item_id limit ? offset ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	var refs []StarredSong
	var trackIDs, pluginIDs []string
	for rows.Next() {
		var r StarredSong
		if err := rows.Scan(&r.ID, &r.StarredAt); err != nil {
			rows.Close()
			return nil, 0, err
		}
		refs = append(refs, r)
		trackIDs = append(trackIDs, r.ID)
		pluginIDs = append(pluginIDs, r.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	tracks, err := s.VisibleTracksByIDs(ctx, trackIDs)
	if err != nil {
		return nil, 0, err
	}
	plugins, err := s.ListPluginTracks(ctx, pluginIDs)
	if err != nil {
		return nil, 0, err
	}
	out := make([]StarredSong, 0, len(refs))
	for _, r := range refs {
		if t, ok := tracks[r.ID]; ok {
			tc := t
			r.Track = &tc
		}
		if p, ok := plugins[r.ID]; ok {
			pc := p
			r.Plugin = &pc
		}
		out = append(out, r)
	}
	return out, total, nil
}

// StarTargetExists reports whether a favorite target id is a visible library
// item. itemType is "track", "album" or "artist"; unknown types return false.
// Handlers should call this before SetStar to return 404 for unknown ids.
func (s *Store) StarTargetExists(ctx context.Context, itemType, id string) (bool, error) {
	var query string
	switch itemType {
	case "track":
		query = `select (select count(*) from track t where t.id = ? and t.missing = 0 and t.locked = 1)
			+ (select count(*) from plugin_track p where p.id = ?
			   and not exists (select 1 from track t where t.id = p.id and t.missing = 0))`
	case "album":
		query = `select count(*) from album al
			where al.id = ? and al.song_count > 0
			  and exists (select 1 from track t where t.album_id = al.id and t.missing = 0 and t.locked = 1)`
	case "artist":
		query = `select count(*) from artist a
			where a.id = ? and exists (select 1 from track t where t.missing = 0 and t.locked = 1 and ` + artistTrackCondition + `)`
	default:
		return false, nil
	}
	var n int
	var err error
	if itemType == "track" {
		err = s.db.QueryRowContext(ctx, query, id, id).Scan(&n)
	} else {
		err = s.db.QueryRowContext(ctx, query, id).Scan(&n)
	}
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

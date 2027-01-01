package store

import (
	"context"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// StarKeys maps each playable representation of a favorite to the ID used
// for edits. This includes pre-download references left in older queues.
func (s *Store) StarKeys(ctx context.Context, uid string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `select a.item_id,
 coalesce(t.id,p.id,a.item_id) id,
 coalesce((select sp.prefix||':'||t.origin_id from source_prefix sp where sp.origin_type=t.origin_type and sp.is_primary=1 limit 1),
          p.prefix||':'||p.remote_id,'') ref
 from annotation a
 left join source_prefix spx on instr(a.item_id,':')>0 and spx.prefix=substr(a.item_id,1,instr(a.item_id,':')-1)
 left join track t on t.id=case
 when spx.origin_type is not null then (select id from track where origin_type<>'' and missing=0 and locked=1 and origin_type=spx.origin_type and origin_id=substr(a.item_id,instr(a.item_id,':')+1))
 else a.item_id end and t.missing=0 and t.locked=1
 left join plugin_track p on p.id=a.item_id
   or (spx.origin_type is not null and p.source=spx.origin_type and p.remote_id=substr(a.item_id,instr(a.item_id,':')+1))
 where a.user_id=? and a.item_type='track' and a.starred_at<>''`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := map[string]string{}
	for rows.Next() {
		var raw, id, ref string
		if err := rows.Scan(&raw, &id, &ref); err != nil {
			return nil, err
		}
		keys[raw] = id
		keys[id] = id
		if ref != "" {
			keys[ref] = id
		}
	}
	return keys, rows.Err()
}

// ListeningSong is a user-scoped projection. Resolve old online references
// before grouping, so a download doesn't split a song's listening history.
type ListeningSong struct {
	ID, Title, Artist, ArtistID, Album, AlbumID, Cover, Played, Source string
	Duration                                                           float64
	Count                                                              int
	Local                                                              bool
}

func (s *Store) Listening(ctx context.Context, uid, kind string, limit int) ([]ListeningSong, error) {
	where, order := "1", "t.created_at desc,t.id"
	switch kind {
	case "favorites":
		where, order = "h.starred<>''", "h.starred desc,t.id"
	case "history":
		where, order = "h.plays>0", "h.played desc,t.id"
	case "frequent":
		where, order = "h.plays>0", "h.plays desc,h.played desc,t.id"
	case "unplayed":
		where, order = "coalesce(h.plays,0)=0", "random()"
	case "radio":
		order = "(random() & 2147483647) / (1.0+min(10,coalesce(st.score,0))) + case when datetime(h.played)>datetime('now','-7 days') then 1000000000 else 0 end"
	case "new":
	default:
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `with history as (
 select coalesce(real.id,a.item_id) id,sum(a.play_count) plays,max(a.starred_at) starred,max(a.last_played_at) played
 from annotation a left join source_prefix spx on instr(a.item_id,':')>0 and spx.prefix=substr(a.item_id,1,instr(a.item_id,':')-1)
 left join track real on real.origin_type<>'' and spx.origin_type is not null and real.origin_type=spx.origin_type and real.origin_id=substr(a.item_id,instr(a.item_id,':')+1)
 where a.user_id=? and a.item_type='track' group by coalesce(real.id,a.item_id)),
 taste_scores as (
 select ta.artist_id artist_id, min(5,h.plays)+case when h.starred<>'' then 5 else 0 end score
 from history h join track x on x.id=h.id and x.missing=0 and x.locked=1 join track_artist ta on ta.track_id=x.id
 union all
 select x.artist_id, min(5,h.plays)+case when h.starred<>'' then 5 else 0 end
 from history h join track x on x.id=h.id and x.missing=0 and x.locked=1
 where x.artist_id<>'' and not exists (select 1 from track_artist ta where ta.track_id=x.id)),
 taste as (select artist_id,sum(score) score from taste_scores group by artist_id),
 songs as (select id,title,artist_id,album_id,duration,created_at,artist_credit,1 local,'' artist,'local' source from track where missing=0 and locked=1 and file_path<>''
 union all select p.id,p.title,'','',p.duration,'',p.artist,0,p.artist,p.source from plugin_track p join history h on p.id=h.id where ? in ('favorites','history','frequent') and not exists(select 1 from track x where x.id=p.id)),
 song_taste as (
 select ta.track_id track_id, sum(ts.score) score
 from track_artist ta join track tx on tx.id=ta.track_id and tx.missing=0 and tx.locked=1 join taste ts on ts.artist_id=ta.artist_id group by ta.track_id
 union all
 select x.id, coalesce(ts.score,0)
 from track x join taste ts on ts.artist_id=x.artist_id
 where x.missing=0 and x.locked=1 and not exists (select 1 from track_artist ta where ta.track_id=x.id))
 select t.id,t.title,coalesce(nullif(t.artist_credit,''),ar.name,t.artist),t.artist_id,coalesce(al.name,''),t.album_id,coalesce(al.cover_art_id,''),t.duration,coalesce(h.plays,0),coalesce(h.played,''),t.local,t.source
 from songs t left join history h on h.id=t.id left join artist ar on ar.id=t.artist_id left join album al on al.id=t.album_id left join song_taste st on st.track_id=t.id where `+where+` order by `+order+` limit ?`, uid, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ListeningSong
	for rows.Next() {
		var v ListeningSong
		if err := rows.Scan(&v.ID, &v.Title, &v.Artist, &v.ArtistID, &v.Album, &v.AlbumID, &v.Cover, &v.Duration, &v.Count, &v.Played, &v.Local, &v.Source); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) FrequentArtists(ctx context.Context, uid string) ([]Artist, error) {
	rows, err := s.db.QueryContext(ctx, `select a.id,a.name,a.cover_art_id
 from annotation h join track t on t.id=h.item_id
 join (select track_id,artist_id from track_artist
       union all
       select id,artist_id from track where artist_id<>'' and not exists (select 1 from track_artist ta where ta.track_id=track.id)) tc on tc.track_id=t.id
 join artist a on a.id=tc.artist_id
 where h.user_id=? and h.item_type='track' and h.play_count>0 and t.missing=0 and t.locked=1
 group by a.id order by sum(h.play_count) desc,max(h.last_played_at) desc limit 12`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Artist
	for rows.Next() {
		var a Artist
		if err := rows.Scan(&a.ID, &a.Name, &a.CoverArtID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetArtistName updates an artist's display name and its search/sort keys.
func (s *Store) SetArtistName(ctx context.Context, id, name string) error {
	res, err := s.db.ExecContext(ctx,
		`update artist set name = ?, alias = ?, sort_name = ? where id = ?`,
		name, textutil.Simplify(name), name, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SaveArtistProfile(ctx context.Context, id, bio, aliases string) error {
	_, err := s.db.ExecContext(ctx, `insert into artist_profile(artist_id,bio,aliases) values(?,?,?) on conflict(artist_id) do update set bio=excluded.bio,aliases=excluded.aliases`, id, bio, aliases)
	return err
}

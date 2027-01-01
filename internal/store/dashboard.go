package store

import (
	"context"
	"time"
)

var beijing = time.FixedZone("CST", 8*3600)

func BeijingDay(at time.Time) string { return at.In(beijing).Format(time.DateOnly) }

func (s *Store) DashboardCounts(ctx context.Context, now time.Time) (songs, albums, plays int, err error) {
	err = s.db.QueryRowContext(ctx, `select count(*),count(distinct nullif(album_id,'')),
 coalesce((select plays from dashboard_plays where day=?),0) from track where missing=0 and locked=1 and file_path<>''`, BeijingDay(now)).Scan(&songs, &albums, &plays)
	return
}

type LiveTrack struct {
	Title     string  `json:"title"`
	Artist    string  `json:"artist"`
	CoverURL  *string `json:"coverUrl"`
	Position  float64 `json:"positionSec"`
	Duration  float64 `json:"durationSec"`
	UpdatedAt string  `json:"updatedAt"`
	SessionID string  `json:"sessionId"`
	Client    string  `json:"client"`
}

// now_playing has one row per (user, session). Return only the public card
// projection for userID; active counts that user's playing sessions rather
// than unique users.
func (s *Store) LiveTracks(ctx context.Context, now time.Time, userID string) (int, []LiveTrack, error) {
	rows, err := s.db.QueryContext(ctx, `select substr(coalesce(t.title,p.title,''),1,256),substr(coalesce(nullif(t.artist_credit,''),ar.name,p.artist,''),1,256),coalesce(al.cover_art_id,''),
 n.position_ms,n.updated_ms,n.playback_rate,coalesce(t.duration,p.duration,0),n.session_id,n.client
 from now_playing n
 left join source_prefix spx on instr(n.media_id,':')>0 and spx.prefix=substr(n.media_id,1,instr(n.media_id,':')-1)
 left join track t on t.id=case
 when spx.origin_type is not null then (select id from track where origin_type=spx.origin_type and origin_id=substr(n.media_id,instr(n.media_id,':')+1))
 else n.media_id end and t.missing=0 and t.locked=1
 left join plugin_track p on p.id=n.media_id left join artist ar on ar.id=t.artist_id left join album al on al.id=t.album_id
 where n.user_id=? and n.state='playing' and n.updated_ms>? and n.media_id not like 'hint:%'
 order by n.updated_ms desc, n.session_id`, userID, now.Add(-45*time.Second).UnixMilli())
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	active := 0
	cards := []LiveTrack{}
	for rows.Next() {
		var v LiveTrack
		var cover string
		var pos, updated int64
		var rate float64
		if err := rows.Scan(&v.Title, &v.Artist, &cover, &pos, &updated, &rate, &v.Duration, &v.SessionID, &v.Client); err != nil {
			return 0, nil, err
		}
		v.Position = float64(max(pos, 0)) / 1000
		if v.Duration > 0 && v.Position+float64(now.UnixMilli()-updated)*rate/1000 >= v.Duration {
			continue
		}
		active++
		if len(cards) >= 3 || v.Title == "" || v.Duration <= 0 {
			continue
		}
		v.UpdatedAt = time.UnixMilli(updated).In(beijing).Format(time.RFC3339Nano)
		if cover != "" {
			url := "/api/v1/covers/" + cover
			v.CoverURL = &url
		}
		cards = append(cards, v)
	}
	return active, cards, rows.Err()
}

func (s *Store) WebPaused(ctx context.Context, uid, id string) error {
	_, err := s.db.ExecContext(ctx,
		`delete from now_playing where user_id=? and session_id=? and media_id=? and client='web-player'`,
		uid, DefaultNowPlayingSession, id)
	return err
}

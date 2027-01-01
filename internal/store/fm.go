package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const FMName = "AI推荐"

type FMSong struct {
	ArtistID      string `json:"artistId,omitempty"`
	AlbumID       string `json:"albumId,omitempty"`
	Album         string `json:"album,omitempty"`
	Cover         string `json:"cover,omitempty"`
	ID            string `json:"id"`
	Title         string `json:"title"`
	Artist        string `json:"artist"`
	Duration      int    `json:"duration"`
	Source        string `json:"source"`
	Prefix        string `json:"-"`
	RemoteID      string `json:"-"`
	DownloadState string `json:"downloadState,omitempty"`
	DownloadError string `json:"-"`
}

type FMBatch struct {
	Changed string   `json:"changed"`
	Songs   []FMSong `json:"songs"`
	Note    string   `json:"note"`
	HasLog  bool     `json:"hasLog,omitempty"`
	Log     *FMLog   `json:"-"`
}

type FMSeed struct {
	Artist         string  `json:"artist"`
	Title          string  `json:"title"`
	PlayCount      int     `json:"playCount"`
	Starred        bool    `json:"starred"`
	LastPlayed     string  `json:"lastPlayed,omitempty"`
	ListenRatio    float64 `json:"listenRatio,omitempty"`
	CompletedPlays int     `json:"completedPlays,omitempty"`
	AvgListenedSec int     `json:"avgListenedSec,omitempty"`
}

type FMMatch struct {
	Artist      string        `json:"artist"`
	Title       string        `json:"title"`
	Result      string        `json:"result"`
	Source      string        `json:"source,omitempty"`
	LocalTitle  string        `json:"localTitle,omitempty"`
	LocalArtist string        `json:"localArtist,omitempty"`
	Reason      string        `json:"reason,omitempty"`
	Recordings  []FMRecording `json:"recordings,omitempty"`
}

type FMRecording struct {
	Title    string `json:"title"`
	Uploader string `json:"uploader"`
	URL      string `json:"url"`
	Duration int    `json:"duration"`
	Selected bool   `json:"selected"`
}

type FMReviewLog struct {
	Model     string `json:"model"`
	System    string `json:"system"`
	Input     string `json:"input"`
	Response  string `json:"response"`
	Error     string `json:"error,omitempty"`
	ElapsedMS int64  `json:"elapsedMs"`
	Tokens    int64  `json:"tokens"`
}

// Look up the artist's whole playable catalogue. A title LIKE filter or a
// short result limit would hide both misspellings and ambiguous candidates.
func (s *Store) FMArtistSongs(ctx context.Context, artist Artist) ([]FMSong, error) {
	durationExpr := `cast(duration+0.5 as integer)`
	rows, err := s.db.QueryContext(ctx, `select t.id,t.title,`+durationExpr+` from track t
	 where t.missing=0 and t.locked=1 and t.file_path<>'' and `+trackByArtist+` order by t.id`, artist.ID, artist.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var songs []FMSong
	for rows.Next() {
		t := FMSong{Source: "local", Artist: artist.Name}
		if err := rows.Scan(&t.ID, &t.Title, &t.Duration); err != nil {
			return nil, err
		}
		songs = append(songs, t)
	}
	return songs, rows.Err()
}

type FMLog struct {
	Review           *FMReviewLog `json:"review,omitempty"`
	Model            string       `json:"model"`
	System           string       `json:"system"`
	Input            string       `json:"input"`
	Response         string       `json:"response"`
	Profile          string       `json:"profile"`
	Error            string       `json:"error,omitempty"`
	ModelMS          int64        `json:"modelMs"`
	ElapsedMS        int64        `json:"elapsedMs"`
	PromptTokens     int64        `json:"promptTokens"`
	CompletionTokens int64        `json:"completionTokens"`
	TotalTokens      int64        `json:"totalTokens"`
	Matches          []FMMatch    `json:"matches"`
	Filler           int          `json:"filler"`
}

func (s *Store) FMLog(ctx context.Context, uid, changed string) (FMLog, error) {
	var detail FMLog
	var data string
	err := s.db.QueryRowContext(ctx, `select detail from fm_log where user_id=? and changed=?`, uid, changed).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, ErrNotFound
	}
	if err != nil {
		return detail, err
	}
	err = json.Unmarshal([]byte(data), &detail)
	return detail, err
}

type FMMix struct {
	Created  string    `json:"created"`
	Discover bool      `json:"discover"`
	Batches  []FMBatch `json:"batches"`
}

func (s *Store) FMMix(ctx context.Context, uid string) (FMMix, error) {
	var m FMMix
	var data string
	err := s.db.QueryRowContext(ctx, `select created,discover,batches from fm_mix where user_id=?`, uid).Scan(&m.Created, &m.Discover, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	err = json.Unmarshal([]byte(data), &m.Batches)
	return m, err
}

func (s *Store) SetFMDiscovery(ctx context.Context, uid string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `update fm_mix set discover=? where user_id=?`, enabled, uid)
	return err
}

// ResetFM clears the cached recommendation batches and recommendation logs for
// one user. It is used when an administrator disables AI recommendations so
// the next read builds a local-only mix immediately.
func (s *Store) ResetFM(ctx context.Context, uid string, discover bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `update fm_mix set discover=?, changed='', batches='[]' where user_id=?`, boolInt(discover), uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from fm_log where user_id=?`, uid); err != nil {
		return err
	}
	return tx.Commit()
}

// Publish a whole batch atomically. A simultaneous first read cannot replace
// another reader's initial mix or overwrite a newer discovery preference.
func (s *Store) PublishFM(ctx context.Context, uid string, m FMMix, b FMBatch) error {
	prev := ""
	if len(m.Batches) > 0 {
		prev = m.Batches[0].Changed
	}
	b.Changed = nextChanged(prev)
	b.HasLog = b.Log != nil
	batches := append([]FMBatch{b}, m.Batches...)
	batches = batches[:min(len(batches), 7)]
	data, err := json.Marshal(batches)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `insert into fm_mix(user_id,created,changed,batches) values(?,?,?,?)
 on conflict(user_id) do update set changed=excluded.changed,batches=excluded.batches where fm_mix.changed=?`, uid, b.Changed, b.Changed, string(data), prev)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if b.Log != nil {
		detail, err := json.Marshal(b.Log)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `insert into fm_log(user_id,changed,detail) values(?,?,?)`, uid, b.Changed, string(detail)); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `delete from fm_log where user_id=? and changed<?`, uid, batches[len(batches)-1].Changed); err != nil {
		return err
	}
	return tx.Commit()
}

// FMHasActivitySince reports whether the user listened to or starred anything
// after since. Daily FM refresh is skipped when nothing changed, so the model
// is not asked to regenerate over identical seeds.
func (s *Store) FMHasActivitySince(ctx context.Context, uid, since string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select exists(
	 select 1 from annotation
	  where user_id=? and item_type='track'
	    and (julianday(last_played_at) >= julianday(?) or julianday(starred_at) >= julianday(?))
	 union all
	 select 1 from playback_events
	  where user_id=? and julianday(played_at) >= julianday(?))`,
		uid, since, since, uid, since).Scan(&n)
	return n != 0, err
}

// Merge scrobbles submitted under an online reference and its local ID.
// Reserve half the sample for repeat listens; fill the rest by recent activity.
// Tracks with play or star activity in the last 3 days are selected first, and
// listening metrics prefer that same window because it reflects current taste.
func (s *Store) FMSeeds(ctx context.Context, uid string) ([]FMSeed, error) {
	recent := time.Now().UTC().Add(-72 * time.Hour).Format(time.RFC3339)
	rows, err := s.db.QueryContext(ctx, `with history as (
 select coalesce(t.id,p.id) id,coalesce(t.title,p.title) title,coalesce(nullif(t.artist_credit,''),ar.name,p.artist,'') artist,
 sum(a.play_count) plays,max(a.starred_at) starred,max(a.last_played_at) played
 from annotation a
 left join source_prefix spx on instr(a.item_id,':')>0 and spx.prefix=substr(a.item_id,1,instr(a.item_id,':')-1)
 left join track t on t.id=case
 when spx.origin_type is not null then (select id from track where origin_type<>'' and missing=0 and locked=1 and origin_type=spx.origin_type and origin_id=substr(a.item_id,instr(a.item_id,':')+1))
 else a.item_id end and t.missing=0 and t.locked=1
 left join artist ar on ar.id=t.artist_id
 left join plugin_track p on p.id=a.item_id
   and not exists (select 1 from track h where h.id=a.item_id and h.missing=0 and h.locked=0)
 where a.user_id=? and a.item_type='track'
 and (t.id is not null or p.id is not null) and (a.starred_at<>'' or a.play_count>0)
 group by coalesce(t.id,p.id)
 ), event_activity as (
 select coalesce(t.id,p.id) id,max(e.played_at) last_event
 from playback_events e
 left join source_prefix spx on instr(e.song_id,':')>0 and spx.prefix=substr(e.song_id,1,instr(e.song_id,':')-1)
 left join track t on t.id=case
 when spx.origin_type is not null then (select id from track where origin_type<>'' and missing=0 and locked=1 and origin_type=spx.origin_type and origin_id=substr(e.song_id,instr(e.song_id,':')+1))
 else e.song_id end and t.missing=0 and t.locked=1
 left join plugin_track p on p.id=e.song_id
   and not exists (select 1 from track h where h.id=e.song_id and h.missing=0 and h.locked=0)
 where e.user_id=? and coalesce(t.id,p.id) is not null
 group by coalesce(t.id,p.id)
 ), ranked as (
 select h.*,coalesce(ea.last_event,'') last_event,
   max(h.played,h.starred,coalesce(ea.last_event,'')) activity,
   row_number() over (order by h.plays desc,max(h.played,h.starred,coalesce(ea.last_event,'')) desc,h.id) freq
 from history h left join event_activity ea on ea.id=h.id
 ), selected as (
 select * from ranked order by (julianday(activity) >= julianday(?)) desc,(freq<=20 and plays>1) desc,activity desc,id limit 40
 ), playback as (
 select e.song_id,e.completed,e.listened_ms,
   julianday(e.played_at) >= julianday(?) recent,
   case
     when coalesce(tr.duration, pv.duration, 0) > 0 then
       min(cast(e.listened_ms as real) / (coalesce(tr.duration, pv.duration, 0) * 1000.0), 1.0)
     when e.completed <> 0 then 1.0 else 0.0 end ratio
 from playback_events e
 left join track tr on tr.id = e.song_id
 left join plugin_track pv on pv.id = e.song_id
 where e.user_id = ?
 ), listening as (
 select song_id,
   case when sum(case when recent then 1 else 0 end) > 0
     then avg(case when recent then ratio end) else avg(ratio) end ratio,
   case when sum(case when recent then 1 else 0 end) > 0
     then sum(case when recent and completed <> 0 then 1 else 0 end)
     else sum(case when completed <> 0 then 1 else 0 end) end completed,
   cast(case when sum(case when recent then 1 else 0 end) > 0
     then coalesce(avg(case when recent then listened_ms end), 0)
     else coalesce(avg(listened_ms), 0) end / 1000.0 as integer) avg_sec
 from playback group by song_id
 ) select s.title,s.artist,s.plays,s.starred<>'',substr(max(s.played,s.last_event),1,10),
   coalesce(l.ratio,0),coalesce(l.completed,0),coalesce(l.avg_sec,0)
 from selected s left join listening l on l.song_id=s.id
 order by s.activity desc,s.id`, uid, uid, recent, recent, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FMSeed
	for rows.Next() {
		var t FMSeed
		if err := rows.Scan(&t.Title, &t.Artist, &t.PlayCount, &t.Starred, &t.LastPlayed,
			&t.ListenRatio, &t.CompletedPlays, &t.AvgListenedSec); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

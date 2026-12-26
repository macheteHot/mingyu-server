package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const FMPreviewPrefix = "so-fm-"
const FMName = "AI推荐"

type FMSong struct {
	ArtistID string `json:"artistId,omitempty"`
	AlbumID  string `json:"albumId,omitempty"`
	Album    string `json:"album,omitempty"`
	Cover    string `json:"cover,omitempty"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Duration int    `json:"duration"`
	Source   string `json:"source"`
	Prefix   string `json:"-"`
	RemoteID string `json:"-"`
}

type FMBatch struct {
	Changed string   `json:"changed"`
	Songs   []FMSong `json:"songs"`
	Note    string   `json:"note"`
	HasLog  bool     `json:"hasLog,omitempty"`
	Log     *FMLog   `json:"-"`
}

type FMSeed struct {
	Artist     string `json:"artist"`
	Title      string `json:"title"`
	PlayCount  int    `json:"playCount"`
	Starred    bool   `json:"starred"`
	LastPlayed string `json:"lastPlayed,omitempty"`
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
	rows, err := s.db.QueryContext(ctx, `select id,title,`+durationExpr+` from track
	 where artist_id=? and missing=0 and file_path<>'' order by id`, artist.ID)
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

// Reserve the eventual library ID before exposing a preview. Existing tracks
// (including missing files) keep their original identity.
func (s *Store) ReserveFM(ctx context.Context, t FMSong) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `insert into fm_preview(id,source,remote_id,prefix,title,artist,duration)
 select ?,?,?,?,?,?,? where not exists(select 1 from track where origin_type=? and origin_id=?)
 on conflict(source,remote_id) do update set title=excluded.title,artist=excluded.artist,duration=excluded.duration returning id`,
		FMPreviewPrefix+NewID(), t.Source, t.RemoteID, t.Prefix, t.Title, t.Artist, t.Duration, t.Source, t.RemoteID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		local, e := s.TrackByOrigin(ctx, t.Source, t.RemoteID)
		if e != nil {
			return "", e
		}
		return local.ID, nil
	}
	return id, err
}

func (s *Store) FMPreview(ctx context.Context, id string) (FMSong, error) {
	t := FMSong{ID: id}
	err := s.db.QueryRowContext(ctx, `select source,remote_id,prefix,title,artist,duration from fm_preview where id=?`, id).Scan(&t.Source, &t.RemoteID, &t.Prefix, &t.Title, &t.Artist, &t.Duration)
	return t, err
}

// Merge scrobbles submitted under an online reference and its local ID.
// Reserve half the sample for repeat listens; fill the rest by recent activity.
func (s *Store) FMSeeds(ctx context.Context, uid string) ([]FMSeed, error) {
	rows, err := s.db.QueryContext(ctx, `with history as (
 select coalesce(t.id,p.id) id,coalesce(t.title,p.title) title,coalesce(ar.name,p.artist,'') artist,
 sum(a.play_count) plays,max(a.starred_at) starred,max(a.last_played_at) played
 from annotation a
 left join source_prefix spx on instr(a.item_id,':')>0 and spx.prefix=substr(a.item_id,1,instr(a.item_id,':')-1)
 left join track t on t.id=case
 when spx.origin_type is not null then (select id from track where origin_type<>'' and origin_type=spx.origin_type and origin_id=substr(a.item_id,instr(a.item_id,':')+1))
 else a.item_id end
 left join artist ar on ar.id=t.artist_id
 left join fm_preview p on p.id=a.item_id where a.user_id=? and a.item_type='track'
 and (t.id is not null or p.id is not null) and (a.starred_at<>'' or a.play_count>0)
 group by coalesce(t.id,p.id)
 ), ranked as (
 select *,max(played,starred) activity,row_number() over (order by plays desc,max(played,starred) desc,id) freq from history
 ), selected as (
 select * from ranked order by (freq<=20 and plays>1) desc,activity desc,id limit 40
 ) select title,artist,plays,starred<>'',substr(played,1,10) from selected order by activity desc,id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FMSeed
	for rows.Next() {
		var t FMSeed
		if err := rows.Scan(&t.Title, &t.Artist, &t.PlayCount, &t.Starred, &t.LastPlayed); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

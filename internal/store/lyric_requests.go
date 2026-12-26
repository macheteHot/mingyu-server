package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

func (s *Store) QueueLyricRequest(ctx context.Context, id string, previous *Lyric) error {
	snapshot, err := json.Marshal(previous)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	_, err = s.db.ExecContext(ctx, `insert into lyric_request(track_id,requested,previous) values(?,?,?)
 on conflict(track_id) do update set requested=excluded.requested,previous=excluded.previous,result='',finished=0
 where finished>0 and finished<=?`, id, now, string(snapshot), now-60000)
	return err
}

func (s *Store) NextLyricRequest(ctx context.Context) (string, *Lyric, error) {
	var id, data string
	err := s.db.QueryRowContext(ctx, `select track_id,previous from lyric_request where finished=0 order by requested,track_id limit 1`).Scan(&id, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	var previous *Lyric
	err = json.Unmarshal([]byte(data), &previous)
	return id, previous, err
}

func (s *Store) FinishLyricRequest(ctx context.Context, id, result string) error {
	_, err := s.db.ExecContext(ctx, `update lyric_request set previous='',result=?,finished=? where track_id=?`, result, time.Now().UnixMilli(), id)
	return err
}

type LyricRequestStatus struct {
	Result   string
	Finished int64
}

func (s LyricRequestStatus) Busy() bool {
	return s.Finished == 0 || time.Since(time.UnixMilli(s.Finished)) < time.Minute
}

func (s *Store) LyricRequests(ctx context.Context, ids []string) (map[string]LyricRequestStatus, error) {
	data, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	query := `select track_id,result,finished from lyric_request where track_id in (select value from json_each(?))`
	rows, err := s.db.QueryContext(ctx, query, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LyricRequestStatus{}
	for rows.Next() {
		var id string
		var r LyricRequestStatus
		if err := rows.Scan(&id, &r.Result, &r.Finished); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

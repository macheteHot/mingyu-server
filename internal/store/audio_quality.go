package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const audioQualityEnabledSetting = "audio_quality.enabled"

// AudioQualityEnabled reports whether the admin enabled the quality queue.
// It is disabled by default until enabled in the Web admin UI.
func (s *Store) AudioQualityEnabled(ctx context.Context) (bool, error) {
	raw, ok, err := s.Setting(ctx, audioQualityEnabledSetting)
	if err != nil {
		return false, err
	}
	return ok && strings.TrimSpace(raw) == "1", nil
}

// SetAudioQualityEnabled persists the Web admin on/off switch.
func (s *Store) SetAudioQualityEnabled(ctx context.Context, enabled bool) error {
	value := "0"
	if enabled {
		value = "1"
	}
	return s.SetSetting(ctx, audioQualityEnabledSetting, value)
}

const (
	AudioQualityQueued  = "queued"
	AudioQualityRunning = "running"
	AudioQualityDone    = "done"
	AudioQualityFailed  = "failed"

	AudioQualityGenuine      = "genuine"
	AudioQualitySuspicious   = "suspicious"
	AudioQualityFakeLossless = "fake_lossless"
	AudioQualityUpsampled    = "upsampled"
	AudioQualityFakeBitDepth = "fake_bitdepth"
	AudioQualityFakeBitrate  = "fake_bitrate"
	AudioQualityLowBitrate   = "low_bitrate"
)

// AudioQuality is one track's detection queue row and result.
type AudioQuality struct {
	TrackID           string
	Status            string
	Priority          int
	AudioMD5          string
	Verdict           string
	Label             string
	Confidence        float64
	CutoffHz          int
	NyquistHz         int
	SampleRate        int
	BitDepth          int
	EffectiveBitDepth int
	BitRate           int
	Codec             string
	Reasons           string
	Metrics           string
	LastError         string
	Attempts          int
	QueuedAt          string
	StartedAt         string
	AnalyzedAt        string
	NextAt            string
	LeaseUntil        string
	UpdatedAt         string
}

const audioQualityColumns = `track_id, status, priority, audio_md5, verdict, label, confidence,
	cutoff_hz, nyquist_hz, sample_rate, bit_depth, effective_bit_depth, bit_rate, codec,
	reasons, metrics, last_error, attempts, queued_at, started_at, analyzed_at, next_at, lease_until, updated_at`

func scanAudioQuality(row interface{ Scan(...any) error }) (AudioQuality, error) {
	var q AudioQuality
	err := row.Scan(&q.TrackID, &q.Status, &q.Priority, &q.AudioMD5, &q.Verdict, &q.Label, &q.Confidence,
		&q.CutoffHz, &q.NyquistHz, &q.SampleRate, &q.BitDepth, &q.EffectiveBitDepth, &q.BitRate, &q.Codec,
		&q.Reasons, &q.Metrics, &q.LastError, &q.Attempts, &q.QueuedAt, &q.StartedAt, &q.AnalyzedAt,
		&q.NextAt, &q.LeaseUntil, &q.UpdatedAt)
	return q, err
}

// AudioQualityQueueStatus is the read-only progress snapshot for the admin UI.
type AudioQualityQueueStatus struct {
	Total         int            `json:"total"`
	Queued        int            `json:"queued"`
	Running       int            `json:"running"`
	Done          int            `json:"done"`
	Failed        int            `json:"failed"`
	Verdicts      map[string]int `json:"verdicts"`
	CurrentTrack  string         `json:"currentTrack,omitempty"`
	CurrentTitle  string         `json:"currentTitle,omitempty"`
	CurrentArtist string         `json:"currentArtist,omitempty"`
}

// EnsureAudioQualityBacklog seeds the queue for every visible local track that
// has no quality row yet. Existing rows (including results) are untouched.
func (s *Store) EnsureAudioQualityBacklog(ctx context.Context) (int64, error) {
	now := Now()
	res, err := s.db.ExecContext(ctx, `
		insert or ignore into audio_quality (track_id, status, priority, queued_at, updated_at)
		select t.id, ?, 20, ?, ? from track t
		 where t.missing = 0 and t.locked = 1 and t.file_path <> ''
		   and not exists (select 1 from audio_quality q where q.track_id = t.id)`,
		AudioQualityQueued, now, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ResetStaleAudioQuality returns interrupted running jobs to the queue after a
// restart.
func (s *Store) ResetStaleAudioQuality(ctx context.Context) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `
		update audio_quality set status = ?, started_at = '', lease_until = '', updated_at = ?
		 where status = ?`, AudioQualityQueued, now, AudioQualityRunning)
	return err
}

func (s *Store) AudioQuality(ctx context.Context, trackID string) (*AudioQuality, error) {
	q, err := scanAudioQuality(s.db.QueryRowContext(ctx,
		`select `+audioQualityColumns+` from audio_quality where track_id = ?`, trackID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &q, nil
}

// AudioQualitySummaries loads quality rows for a page of tracks in batches.
func (s *Store) AudioQualitySummaries(ctx context.Context, ids []string) (map[string]AudioQuality, error) {
	out := make(map[string]AudioQuality, len(ids))
	const batch = 400
	for start := 0; start < len(ids); start += batch {
		end := min(start+batch, len(ids))
		chunk := ids[start:end]
		if len(chunk) == 0 {
			continue
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx,
			`select `+audioQualityColumns+` from audio_quality where track_id in (`+placeholders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			q, err := scanAudioQuality(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[q.TrackID] = q
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// SetTrackFileMD5 records a newly computed audio md5. The update trigger
// requeues quality detection when the content actually changed.
func (s *Store) SetTrackFileMD5(ctx context.Context, id, md5sum string) error {
	_, err := s.db.ExecContext(ctx,
		`update track set file_md5 = ?, updated_at = ? where id = ? and (file_md5 = '' or file_md5 <> ?)`,
		md5sum, Now(), id, md5sum)
	return err
}

// ClaimNextAudioQuality claims one queued/due/expired quality job.
func (s *Store) ClaimNextAudioQuality(ctx context.Context, lease time.Duration) (*AudioQuality, *Track, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	leaseStr := now.Add(lease).UTC().Format(time.RFC3339)
	var trackID string
	err = tx.QueryRowContext(ctx, `
		select q.track_id from audio_quality q
		join track t on t.id = q.track_id
		where t.missing = 0 and t.locked = 1 and t.file_path <> '' and q.attempts < 3
		  and (q.status = ?
		    or (q.status = ? and q.next_at <> '' and q.next_at <= ?)
		    or (q.status = ? and q.lease_until <> '' and q.lease_until <= ?))
		order by q.priority asc, q.queued_at asc, q.track_id asc
		limit 1`,
		AudioQualityQueued, AudioQualityFailed, nowStr, AudioQualityRunning, nowStr).Scan(&trackID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		update audio_quality set status = ?, started_at = ?, lease_until = ?,
		   attempts = attempts + 1, updated_at = ?
		 where track_id = ? and status in (?, ?, ?)`,
		AudioQualityRunning, nowStr, leaseStr, nowStr, trackID,
		AudioQualityQueued, AudioQualityFailed, AudioQualityRunning); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	q, err := s.AudioQuality(ctx, trackID)
	if err != nil {
		return nil, nil, err
	}
	track, err := s.Track(ctx, trackID)
	if err != nil {
		return q, nil, nil
	}
	return q, track, nil
}

// FinishAudioQuality stores a completed analysis only when the track's current
// md5 still matches; a concurrent file replacement leaves the job queued.
func (s *Store) FinishAudioQuality(ctx context.Context, trackID, md5sum string, r AudioQuality) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	now := Now()
	var currentMD5 string
	err = tx.QueryRowContext(ctx, `select file_md5 from track where id = ? and missing = 0 and file_path <> ''`, trackID).Scan(&currentMD5)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if currentMD5 != "" && currentMD5 != md5sum {
		if _, err := tx.ExecContext(ctx, `
			update audio_quality set status = ?, queued_at = ?, started_at = '', lease_until = '',
			   attempts = 0, updated_at = ? where track_id = ? and status = ?`,
			AudioQualityQueued, now, now, trackID, AudioQualityRunning); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `
		update audio_quality set status = ?, audio_md5 = ?, verdict = ?, label = ?, confidence = ?,
		   cutoff_hz = ?, nyquist_hz = ?, sample_rate = ?, bit_depth = ?, effective_bit_depth = ?,
		   bit_rate = ?, codec = ?, reasons = ?, metrics = ?, last_error = '', lease_until = '',
		   next_at = '', analyzed_at = ?, updated_at = ?
		 where track_id = ?`,
		AudioQualityDone, md5sum, r.Verdict, r.Label, r.Confidence, r.CutoffHz, r.NyquistHz,
		r.SampleRate, r.BitDepth, r.EffectiveBitDepth, r.BitRate, r.Codec, r.Reasons, r.Metrics,
		now, now, trackID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// FailAudioQuality records a failed attempt and schedules a retry with backoff.
func (s *Store) FailAudioQuality(ctx context.Context, trackID, md5sum, message string) error {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	var attempts int
	if err := s.db.QueryRowContext(ctx, `select attempts from audio_quality where track_id = ?`, trackID).Scan(&attempts); err != nil {
		return err
	}
	var currentMD5 string
	_ = s.db.QueryRowContext(ctx, `select file_md5 from track where id = ? and missing = 0 and file_path <> ''`, trackID).Scan(&currentMD5)
	if currentMD5 != "" && currentMD5 != md5sum {
		_, err := s.db.ExecContext(ctx, `
			update audio_quality set status = ?, queued_at = ?, started_at = '', lease_until = '',
			   attempts = 0, updated_at = ? where track_id = ?`,
			AudioQualityQueued, nowStr, nowStr, trackID)
		return err
	}
	message = strings.TrimSpace(message)
	if len([]rune(message)) > 500 {
		message = string([]rune(message)[:500])
	}
	nextAt := ""
	if attempts < 3 {
		delay := time.Duration(attempts) * 5 * time.Minute
		nextAt = now.Add(delay).UTC().Format(time.RFC3339)
	}
	_, err := s.db.ExecContext(ctx, `
		update audio_quality set status = ?, last_error = ?, lease_until = '', next_at = ?, updated_at = ?
		 where track_id = ?`,
		AudioQualityFailed, message, nextAt, nowStr, trackID)
	return err
}

// AudioQualityQueueStatus reports overall queue progress and verdict counts.
func (s *Store) AudioQualityQueueStatus(ctx context.Context) (AudioQualityQueueStatus, error) {
	st := AudioQualityQueueStatus{Verdicts: map[string]int{}}
	rows, err := s.db.QueryContext(ctx, `select status, count(*) from audio_quality group by status`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return st, err
		}
		st.Total += n
		switch status {
		case AudioQualityQueued:
			st.Queued = n
		case AudioQualityRunning:
			st.Running = n
		case AudioQualityDone:
			st.Done = n
		case AudioQualityFailed:
			st.Failed = n
		}
	}
	if err := rows.Close(); err != nil {
		return st, err
	}
	vrows, err := s.db.QueryContext(ctx, `
		select verdict, count(*) from audio_quality where status = ? and verdict <> '' group by verdict`,
		AudioQualityDone)
	if err != nil {
		return st, err
	}
	for vrows.Next() {
		var verdict string
		var n int
		if err := vrows.Scan(&verdict, &n); err != nil {
			vrows.Close()
			return st, err
		}
		st.Verdicts[verdict] = n
	}
	if err := vrows.Err(); err != nil {
		vrows.Close()
		return st, err
	}
	_ = vrows.Close()
	err = s.db.QueryRowContext(ctx, `
		select q.track_id, coalesce(t.title, ''), coalesce(nullif(t.artist_credit,''), ar.name, '')
		  from audio_quality q
		  left join track t on t.id = q.track_id
		  left join artist ar on ar.id = t.artist_id
		 where q.status = ? order by q.started_at desc limit 1`, AudioQualityRunning).
		Scan(&st.CurrentTrack, &st.CurrentTitle, &st.CurrentArtist)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	return st, nil
}

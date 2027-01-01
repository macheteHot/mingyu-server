package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Lyric states recorded on the track row. "none" means never attempted,
// "pending" is queued for the background matcher, "missing" was looked up and
// not found, "failed" is a temporary error worth retrying.
const (
	LyricNone    = "none"
	LyricPending = "pending"
	LyricDone    = "done"
	LyricMissing = "missing"
	LyricFailed  = "failed"
)

// Lyric origins classify where a lyric text came from. Manual is authoritative
// and may only be replaced by another manual edit/upload.
const (
	LyricOriginScraped   = "scraped"
	LyricOriginGenerated = "generated"
	LyricOriginManual    = "manual"
)

// ErrManualLyric is returned when a non-manual save would overwrite an
// authoritative manual lyric.
var ErrManualLyric = errors.New("manual lyric cannot be overwritten")

// Lyric is the cached text of one track's lyrics. Content is usually LRC
// (with timestamps) but may be plain text when that is all a provider has.
// Translated means the translation decision has already been made: either the
// text is bilingual now, or it did not need translating (Chinese lyrics).
type Lyric struct {
	WordTiming   string
	TrackID      string
	Source       string
	RemoteID     string
	Synced       bool
	Content      string
	Translated   bool
	TranslatedAt string
	// TranslationState is the derived badge shown on the lyrics page:
	// "translated", "none" (nothing to translate) or "pending".
	TranslationState  string
	CreatedAt         string
	UpdatedAt         string
	Origin            string
	Version           string
	TranslationOrigin string
	Model             string
	ManualBy          string
	ManualAt          string
	HistoryNote       string
	// SourceLang is the normalized language of the source lyric (BCP-47-ish,
	// e.g. en, zh-Hans, ja). Empty means unknown/not detected yet.
	SourceLang string
}

const lyricColumns = `track_id, source, remote_id, synced, content, translated,
	translated_at, translation_state, created_at, updated_at, word_timing,
	origin, version, translation_origin, model, manual_by, manual_at, source_lang`

func scanLyric(row interface{ Scan(...any) error }) (Lyric, error) {
	var l Lyric
	var synced, translated int
	err := row.Scan(&l.TrackID, &l.Source, &l.RemoteID, &synced, &l.Content, &translated,
		&l.TranslatedAt, &l.TranslationState, &l.CreatedAt, &l.UpdatedAt, &l.WordTiming,
		&l.Origin, &l.Version, &l.TranslationOrigin, &l.Model, &l.ManualBy, &l.ManualAt,
		&l.SourceLang)
	if err != nil {
		return Lyric{}, err
	}
	l.Synced = synced != 0
	l.Translated = translated != 0
	return l, nil
}

// Lyric returns the stored lyrics of a track. A track without lyrics returns
// (nil, nil); only query errors are returned as errors.
func (s *Store) Lyric(ctx context.Context, trackID string) (*Lyric, error) {
	l, err := scanLyric(s.db.QueryRowContext(ctx,
		`select `+lyricColumns+` from lyric where track_id = ?`, trackID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// LyricsByTrackIDs loads the lyrics of several tracks at once, for the admin
// list. Ids without a row are absent from the map.
func (s *Store) LyricsByTrackIDs(ctx context.Context, ids []string) (map[string]Lyric, error) {
	out := make(map[string]Lyric, len(ids))
	const batch = 400
	for start := 0; start < len(ids); start += batch {
		end := min(start+batch, len(ids))
		chunk := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx,
			`select `+lyricColumns+` from lyric where track_id in (`+placeholders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			l, err := scanLyric(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[l.TrackID] = l
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// SaveLyric caches the text and marks the track as having lyrics. It keeps
// track.updated_at alone so the cleanup page ordering does not change.
func (s *Store) SaveLyric(ctx context.Context, l Lyric) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := saveLyricTx(ctx, tx, l); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkLyricTranslated records that a lyric was checked and needs no further
// translation (Chinese text or an already bilingual file). The content is left
// untouched.
func (s *Store) MarkLyricTranslated(ctx context.Context, trackID, state string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	l, err := getLyricTx(ctx, tx, trackID)
	if err != nil {
		return err
	}
	if l == nil {
		return nil
	}
	origin := l.Origin
	if origin == "" {
		origin = inferLyricOrigin(l.Source)
	}
	translationOrigin := l.TranslationOrigin
	if translationOrigin == "" {
		translationOrigin = origin
	}
	version := computeLyricVersion(origin, l.Content, true, translationOrigin)
	if _, err := tx.ExecContext(ctx,
		`update lyric set translated = 1, translated_at = ?, translation_state = ?,
		 version = ?, translation_origin = ? where track_id = ?`,
		Now(), state, version, translationOrigin, trackID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetLyricTranslationState records the derived translation badge without
// touching the translated flag; the startup backfill uses it.
func (s *Store) SetLyricTranslationState(ctx context.Context, trackID, state string) error {
	_, err := s.db.ExecContext(ctx,
		`update lyric set translation_state = ? where track_id = ?`, state, trackID)
	return err
}

// LyricsWithoutSourceLang lists lyric rows that have not had source language
// detection/monolingual splitting applied yet. The lyric service migrates them
// once at startup.
func (s *Store) LyricsWithoutSourceLang(ctx context.Context, limit int) ([]Lyric, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricColumns+` from lyric where source_lang = '' limit ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Lyric
	for rows.Next() {
		l, err := scanLyric(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetLyricSourceLang updates only the detected source language without
// changing the lyric version or content.
func (s *Store) SetLyricSourceLang(ctx context.Context, trackID, lang string) error {
	_, err := s.db.ExecContext(ctx, `update lyric set source_lang = ? where track_id = ?`, lang, trackID)
	return err
}

// LyricsWithoutTranslationState lists rows written before the column existed,
// so the service can derive the badge once after an upgrade.
func (s *Store) LyricsWithoutTranslationState(ctx context.Context, limit int) ([]Lyric, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricColumns+` from lyric where translation_state = '' limit ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Lyric
	for rows.Next() {
		l, err := scanLyric(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetLyricState records the matcher outcome for a track that has no lyrics.
func (s *Store) SetLyricState(ctx context.Context, trackID, state, source string) error {
	// "none" means the metadata changed or the user asked for a fresh lookup:
	// let the local lane check it again.
	reset := ""
	if state == LyricNone {
		reset = `, lyric_local = ''`
	}
	_, err := s.db.ExecContext(ctx,
		`update track set lyric_state = ?, lyric_source = ?`+reset+` where id = ?`, state, source, trackID)
	return err
}

// TouchLyricRequest records that a client asked for this track's lyrics. The
// update is skipped when it was stamped within minAge, so playing the same
// track repeatedly does not write on every request.
func (s *Store) TouchLyricRequest(ctx context.Context, trackID string, minAge time.Duration) error {
	cut := time.Now().Add(-minAge).UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx,
		`update track set lyric_requested_at = ? where id = ?
		   and (lyric_requested_at = '' or lyric_requested_at <= ?)`,
		Now(), trackID, cut)
	return err
}

// MarkLyricPending queues a track, unless it already has lyrics. A completed
// lyric is never requeued: the sidecar is the source of truth from then on.
func (s *Store) MarkLyricPending(ctx context.Context, trackID string) error {
	_, err := s.db.ExecContext(ctx,
		`update track set lyric_state = ?, lyric_source = '', lyric_local = '' where id = ? and lyric_state <> ?`,
		LyricPending, trackID, LyricDone)
	return err
}

// ResetMissingLyrics queues every "missing" track again. The admin page calls
// it when the user explicitly asks for another pass.
func (s *Store) ResetMissingLyrics(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`update track set lyric_state = ?, lyric_source = '', lyric_local = '' where lyric_state = ?`, LyricPending, LyricMissing)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ClearLyric drops the cached text and resets the state.
func (s *Store) ClearLyric(ctx context.Context, trackID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `delete from lyric where track_id = ?`, trackID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_translation where track_id = ?`, trackID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_offset where track_id = ?`, trackID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update track set lyric_state = ?, lyric_source = '', lyric_local = '' where id = ?`, LyricNone, trackID); err != nil {
		return err
	}
	return tx.Commit()
}

// InvalidateLyricWorkflowForReplace voids replacement-specific lyric authority:
// active high-precision/translation work is cancelled, open manual-review
// issues are dismissed, and archived versions are dropped. The current lyric
// row itself is reset separately by the lyric service after this call.
func (s *Store) InvalidateLyricWorkflowForReplace(ctx context.Context, trackID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := Now()
	if _, err := tx.ExecContext(ctx,
		`update lyric_generation_task set status = ?, finished_at = ?, lease_until = '', updated_at = ?
		 where track_id = ? and status in (?, ?, ?)`,
		LyricTaskSuperseded, now, now, trackID,
		LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_manual_issue set status = ?, updated_at = ?
		 where track_id = ? and status in (?, ?)`,
		LyricIssueDismissed, now, trackID, LyricIssueOpen, LyricIssueInProgress); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`update lyric_translation_task set status = ?, finished_at = ?, lease_until = '', updated_at = ?
		 where track_id = ? and status in (?, ?, ?)`,
		LyricTaskCancelled, now, now, trackID,
		LyricTaskWaitingApproval, LyricTaskQueued, LyricTaskProcessing); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `delete from lyric_version_history where track_id = ?`, trackID); err != nil {
		return err
	}
	return tx.Commit()
}

// LyricTracks lists file-backed tracks for the admin lyrics page. state is one
// of the Lyric* constants or "" for all of them.
// LyricFilter narrows the lyrics page listing. State is a lyric state name or
// "" for any; HasLyrics is "yes" (state done), "no" (anything else) or "";
// Translation is a translation_state value or ""; Synced is "yes" for lyrics
// with timestamps, "no" for plain text or "".
type LyricFilter struct {
	Query       string
	State       string
	HasLyrics   string
	Translation string
	Synced      string
	Limit       int
	Offset      int
}

func (s *Store) LyricTracks(ctx context.Context, f LyricFilter) ([]Track, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 30
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	joins := ` left join artist ar on ar.id = t.artist_id
	 left join album al on al.id = t.album_id`
	extra := ""
	conds := []string{"t.missing = 0", "t.locked = 1", "t.file_path <> ''"}
	args := []any{}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, `(t.title like ? or t.alias like ?
			or ar.name like ? or ar.alias like ?
			or exists (select 1 from track_artist ta join artist ca on ca.id=ta.artist_id
			            where ta.track_id=t.id and (ca.name like ? or ca.alias like ?))
			or al.name like ? or al.alias like ?)`)
		args = append(args, like, like, like, like, like, like, like, like)
	}
	switch f.State {
	case LyricNone, LyricPending, LyricDone, LyricMissing, LyricFailed:
		conds = append(conds, "t.lyric_state = ?")
		args = append(args, f.State)
	}
	switch f.HasLyrics {
	case "yes":
		conds = append(conds, "t.lyric_state = ?")
		args = append(args, LyricDone)
	case "no":
		conds = append(conds, "t.lyric_state <> ?")
		args = append(args, LyricDone)
	}
	if f.Translation != "" || f.Synced != "" {
		extra = " join lyric l on l.track_id = t.id"
	}
	if f.Translation != "" {
		conds = append(conds, "l.translation_state = ?")
		args = append(args, f.Translation)
	}
	switch f.Synced {
	case "word":
		conds = append(conds, "l.word_timing<>''")
	case "line":
		conds = append(conds, "l.synced=1 and l.word_timing=''")
	case "yes":
		conds = append(conds, "l.synced = 1")
	case "no":
		conds = append(conds, "l.synced = 0")
	}
	where := strings.Join(conds, " and ")

	var total int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from track t`+joins+extra+` where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	tracks, err := s.tracks(ctx, `select `+trackColumns+trackJoins+extra+` where `+where+
		` order by ar.sort_name collate nocase, al.name collate nocase, t.disc_no, t.track_no, t.sort_title
		 limit ? offset ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	return tracks, total, nil
}

// LyricCounts reports how many file-backed tracks are in each lyric state.
func (s *Store) LyricCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`select lyric_state, count(*) from track
		 where missing = 0 and locked = 1 and file_path <> '' group by lyric_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

func (s *Store) WordCandidates(ctx context.Context, limit int) ([]Track, error) {
	return s.tracks(ctx, `select `+trackColumns+trackJoins+` join lyric l on l.track_id=t.id
 where t.missing=0 and t.locked=1 and t.file_path<>'' and l.synced=1 and l.word_timing='' and l.word_checked<?
 order by t.lyric_requested_at desc,t.created_at desc limit ?`, time.Now().AddDate(0, 0, -30).UTC().Format(time.RFC3339), limit)
}
func (s *Store) CacheWords(ctx context.Context, id, content, words string) error {
	_, err := s.db.ExecContext(ctx, `update lyric set word_timing=?,word_checked=? where track_id=? and content=? and word_timing=''`, words, Now(), id, content)
	return err
}
func (s *Store) WordCount(ctx context.Context) int {
	var n int
	_ = s.db.QueryRowContext(ctx, `select count(*) from lyric l join track t on t.id=l.track_id where t.missing=0 and t.locked=1 and t.file_path<>'' and l.word_timing<>''`).Scan(&n)
	return n
}

// UnsyncedLyrics lists tracks whose stored lyric has no timestamps. The
// timestamp refetch job upgrades them when a provider has a synced version; a
// miss leaves the plain text in place.
func (s *Store) UnsyncedLyrics(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 100
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		join lyric l on l.track_id = t.id
		where t.missing = 0 and t.locked = 1 and t.file_path <> '' and l.synced = 0 and l.content <> ''
		order by case when t.lyric_requested_at <> '' then t.lyric_requested_at else t.created_at end desc,
		         t.updated_at desc
		limit ?`, limit)
}

// CountUnsyncedLyrics reports how many visible tracks hold a plain-text lyric.
func (s *Store) CountUnsyncedLyrics(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from lyric l
		join track t on t.id = l.track_id
		where t.missing = 0 and t.locked = 1 and t.file_path <> '' and l.synced = 0 and l.content <> ''`).Scan(&n)
	return n, err
}

// PendingLyrics returns tracks the matcher should work on next: queued ones
// first, then tracks that were never tried, then retryable failures.
//
// Tracks downloaded from a text source keep the rule-based title until the AI
// cleanup locks them; searching lyrics with those tags is pointless, so only
// locked rows and local files (no origin) are eligible.
func (s *Store) PendingLyrics(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 10
	}
	return s.pendingLyricLane(ctx, limit, "1=1")
}

// UntranslatedLyrics lists tracks with lyrics that still need the translation
// decision. The translator marks every checked row, so each lyric is examined
// once.
func (s *Store) UntranslatedLyrics(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 10
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		join lyric l on l.track_id = t.id
		where t.missing = 0 and t.locked = 1 and t.file_path <> '' and t.lyric_state = ? and l.translated = 0
		order by case
		           when exists (select 1 from annotation a
		                         where a.item_type = 'track' and a.item_id = t.id and a.starred_at <> '') then 0
		           when exists (select 1 from playlist_item pi where pi.track_id = t.id) then 1
		           else 2 end,
		         case when t.lyric_requested_at <> '' then t.lyric_requested_at else t.created_at end desc,
		         t.updated_at desc
		limit ?`, LyricDone, limit)
}

// LyricTranslationCounts reports how many lyrics have a translation decision
// and how many are still unchecked. Only lyrics of visible, file-backed tracks
// are counted, matching the translation queue.
func (s *Store) LyricTranslationCounts(ctx context.Context) (decided, pending int, err error) {
	err = s.db.QueryRowContext(ctx, `select
		coalesce(sum(case when l.translated = 1 then 1 else 0 end), 0),
		coalesce(sum(case when l.translated = 0 then 1 else 0 end), 0)
		from lyric l join track t on t.id = l.track_id
		where t.missing = 0 and t.locked = 1 and t.file_path <> '' and t.lyric_state = ?`, LyricDone).
		Scan(&decided, &pending)
	return decided, pending, err
}

// CountUntranslatedLyrics reports how many lyrics still await a translation
// decision.
func (s *Store) CountUntranslatedLyrics(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `select count(*) from lyric l
		join track t on t.id = l.track_id
		where l.translated = 0 and t.missing = 0 and t.locked = 1 and t.file_path <> ''
		  and t.lyric_state = ?`, LyricDone).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// TracksByTitle matches visible tracks by title or Simplified Chinese alias.
func (s *Store) TracksByTitle(ctx context.Context, title string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 20
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.missing = 0 and t.locked = 1 and (t.title = ? or t.alias = ?) limit ?`, title, title, limit)
}

// TracksBySortTitle returns visible file-backed tracks with the same sort
// title, excluding one id. The lyric matcher uses it to link duplicates of the
// same song.
func (s *Store) TracksBySortTitle(ctx context.Context, title, excludeID string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 20
	}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+`
		where t.missing = 0 and t.locked = 1 and t.file_path <> '' and t.id <> ? and t.sort_title = ?
		order by t.id limit ?`, excludeID, title, limit)
}

// LyricMatch is one background lookup attempt for the admin history.
type LyricMatch struct {
	ID           int64  `json:"id"`
	TrackID      string `json:"trackId"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	Provider     string `json:"provider"`
	Local        bool   `json:"local"`
	Source       string `json:"source"`
	RemoteID     string `json:"remoteId"`
	Result       string `json:"result"`
	DurationDiff int    `json:"durationDiff"`
	Detail       string `json:"detail"`
	CreatedAt    string `json:"createdAt"`
}

// RecordLyricMatch appends one lookup attempt.
func (s *Store) RecordLyricMatch(ctx context.Context, m LyricMatch) error {
	if m.CreatedAt == "" {
		m.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_match
		   (track_id, title, artist, provider, local, source, remote_id, result, duration_diff, detail, created_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.TrackID, m.Title, m.Artist, m.Provider, boolInt(m.Local), m.Source, m.RemoteID,
		m.Result, m.DurationDiff, m.Detail, m.CreatedAt)
	return err
}

// LyricMatches lists recent attempts, newest first.
func (s *Store) LyricMatches(ctx context.Context, limit int) ([]LyricMatch, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`select id, track_id, title, artist, provider, local, source, remote_id,
		        result, duration_diff, detail, created_at
		   from lyric_match order by id desc limit ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LyricMatch, 0, limit)
	for rows.Next() {
		var m LyricMatch
		var local int
		if err := rows.Scan(&m.ID, &m.TrackID, &m.Title, &m.Artist, &m.Provider, &local,
			&m.Source, &m.RemoteID, &m.Result, &m.DurationDiff, &m.Detail, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Local = local != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetLyricLocal records the local-dump outcome: "" (not checked), "miss" or
// "hit".
func (s *Store) SetLyricLocal(ctx context.Context, trackID, value string) error {
	_, err := s.db.ExecContext(ctx, `update track set lyric_local = ? where id = ?`, value, trackID)
	return err
}

// LocalPendingLyrics lists tracks the local-dump lane should try. Only rows
// that have not been checked against the dump are returned.
func (s *Store) LocalPendingLyrics(ctx context.Context, limit int) ([]Track, error) {
	return s.pendingLyricLane(ctx, limit, "t.lyric_local = ''")
}

// OnlinePendingLyrics lists tracks the local dump did not match. The online
// lane never sees a track before that marker exists.
func (s *Store) OnlinePendingLyrics(ctx context.Context, limit int) ([]Track, error) {
	return s.pendingLyricLane(ctx, limit, "t.lyric_local = 'miss'")
}

func (s *Store) pendingLyricLane(ctx context.Context, limit int, lane string) ([]Track, error) {
	if limit <= 0 {
		limit = 10
	}
	args := []any{LyricPending, LyricFailed, LyricNone, LyricPending, limit}
	return s.tracks(ctx, `select `+trackColumns+trackJoins+` where
		  t.missing = 0 and t.locked = 1 and t.file_path <> ''
		  and t.lyric_state in (?, ?, ?)
		  and `+lane+`
		  and not exists (select 1 from lyric_request r where r.track_id=t.id and r.finished=0)
		order by case when t.lyric_requested_at <> '' then 0 when t.lyric_state = ? then 1
		         when exists (select 1 from annotation a where a.item_type='track' and a.item_id=t.id and a.starred_at<>'')
		           or exists (select 1 from playlist_item i where i.track_id=t.id) then 2 else 3 end,
		         case when t.lyric_requested_at <> '' then t.lyric_requested_at else t.created_at end desc,
		         t.updated_at desc
		limit ?`, args...)
}

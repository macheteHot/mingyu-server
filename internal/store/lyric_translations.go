package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Lyric translation states. A row is normally created as pending when a client
// asks for a missing language and becomes ready once the model stores it.
const (
	LyricTranslationPending = "pending"
	LyricTranslationReady   = "ready"
	LyricTranslationFailed  = "failed"
)

// LyricTranslation is one translated language layer for a track's source
// lyric. Content holds only translated lines with the source timestamps; the
// source text itself stays in lyric.content.
type LyricTranslation struct {
	TrackID       string
	Lang          string
	Content       string
	State         string
	Origin        string
	Model         string
	SourceVersion string
	Error         string
	TranslatedAt  string
	CreatedAt     string
	UpdatedAt     string
}

const lyricTranslationColumns = `track_id, lang, content, state, origin, model,
	source_version, error, translated_at, created_at, updated_at`

func scanLyricTranslation(row interface{ Scan(...any) error }) (LyricTranslation, error) {
	var t LyricTranslation
	err := row.Scan(&t.TrackID, &t.Lang, &t.Content, &t.State, &t.Origin, &t.Model,
		&t.SourceVersion, &t.Error, &t.TranslatedAt, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

// LyricTranslation returns one language layer. It returns (nil, nil) when the
// language has not been requested or generated yet.
func (s *Store) LyricTranslation(ctx context.Context, trackID, lang string) (*LyricTranslation, error) {
	t, err := scanLyricTranslation(s.db.QueryRowContext(ctx,
		`select `+lyricTranslationColumns+` from lyric_translation where track_id = ? and lang = ?`,
		trackID, lang))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// LyricTranslations lists every stored language layer for a track.
func (s *Store) LyricTranslations(ctx context.Context, trackID string) ([]LyricTranslation, error) {
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricTranslationColumns+` from lyric_translation where track_id = ? order by lang`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LyricTranslation{}
	for rows.Next() {
		t, err := scanLyricTranslation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SaveLyricTranslation inserts or replaces a language layer. Callers setting
// state=ready get translated_at filled automatically.
func (s *Store) SaveLyricTranslation(ctx context.Context, t LyricTranslation) error {
	lang := strings.TrimSpace(t.Lang)
	if lang == "" {
		return errors.New("translation language is required")
	}
	if strings.TrimSpace(t.State) == "" {
		t.State = LyricTranslationReady
	}
	now := Now()
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	if t.UpdatedAt == "" {
		t.UpdatedAt = now
	}
	if t.State == LyricTranslationReady && t.TranslatedAt == "" {
		t.TranslatedAt = now
	}
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_translation
		   (track_id, lang, content, state, origin, model, source_version, error,
		    translated_at, created_at, updated_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 on conflict(track_id, lang) do update set
		   content = excluded.content, state = excluded.state, origin = excluded.origin,
		   model = excluded.model, source_version = excluded.source_version, error = excluded.error,
		   translated_at = excluded.translated_at, updated_at = excluded.updated_at`,
		t.TrackID, lang, t.Content, t.State, t.Origin, t.Model, t.SourceVersion, t.Error,
		t.TranslatedAt, t.CreatedAt, t.UpdatedAt)
	return err
}

// EnsureLyricTranslationPending marks a language as requested for the given
// source version. It leaves a ready row for the same source version alone and
// resets stale/failed/missing rows to pending.
func (s *Store) EnsureLyricTranslationPending(ctx context.Context, trackID, lang, sourceVersion string) error {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return nil
	}
	now := Now()
	_, err := s.db.ExecContext(ctx,
		`insert into lyric_translation
		   (track_id, lang, content, state, origin, model, source_version, error,
		    translated_at, created_at, updated_at)
		 values (?, ?, '', ?, '', '', ?, '', '', ?, ?)
		 on conflict(track_id, lang) do update set
		   state = excluded.state, source_version = excluded.source_version,
		   error = '', translated_at = '', updated_at = excluded.updated_at
		 where not (lyric_translation.state = ? and lyric_translation.source_version = excluded.source_version
		            and lyric_translation.content <> '')`,
		trackID, lang, LyricTranslationPending, sourceVersion, now, now,
		LyricTranslationReady)
	return err
}

// MarkLyricTranslationFailed records a terminal/retryable model failure for a
// pending request without touching the source lyric.
func (s *Store) MarkLyricTranslationFailed(ctx context.Context, trackID, lang, sourceVersion, detail string) error {
	_, err := s.db.ExecContext(ctx,
		`update lyric_translation set state = ?, error = ?, updated_at = ?
		 where track_id = ? and lang = ? and source_version = ? and state <> ?`,
		LyricTranslationFailed, detail, Now(), trackID, lang, sourceVersion, LyricTranslationReady)
	return err
}

// PendingLyricTranslations lists requested language layers awaiting a model
// call, oldest first.
func (s *Store) PendingLyricTranslations(ctx context.Context, limit int) ([]LyricTranslation, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`select `+lyricTranslationColumns+` from lyric_translation
		  where state = ? order by updated_at, track_id, lang limit ?`,
		LyricTranslationPending, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LyricTranslation{}
	for rows.Next() {
		t, err := scanLyricTranslation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetLyricLegacyTranslation updates the legacy summary fields on the lyric row
// without changing its content version, so per-language translations stay
// attached to the source version they were generated from.
func (s *Store) SetLyricLegacyTranslation(ctx context.Context, trackID string, translated bool, state, origin string) error {
	_, err := s.db.ExecContext(ctx,
		`update lyric set translated = ?, translated_at = case when ? then ? else translated_at end,
		   translation_state = ?, translation_origin = case when ? <> '' then ? else translation_origin end
		 where track_id = ?`,
		boolInt(translated), boolInt(translated), Now(), state, origin, origin, trackID)
	return err
}

// DeleteLyricTranslations removes all language layers for a track. Used when
// the source lyric is cleared or replaced wholesale.
func (s *Store) DeleteLyricTranslations(ctx context.Context, trackID string) error {
	_, err := s.db.ExecContext(ctx, `delete from lyric_translation where track_id = ?`, trackID)
	return err
}

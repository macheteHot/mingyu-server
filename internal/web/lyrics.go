package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// lyricRow is one row of the admin lyrics page.
type lyricRow struct {
	WordSynced       bool     `json:"wordSynced"`
	ArtistID         string   `json:"artistId"`
	AlbumID          string   `json:"albumId"`
	Cover            string   `json:"cover"`
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Artist           string   `json:"artist"`
	Album            string   `json:"album"`
	Duration         int      `json:"duration"`
	Source           string   `json:"source"`
	State            string   `json:"state"`
	LyricSource      string   `json:"lyricSource"`
	Instrumental     bool     `json:"instrumental"`
	Synced           bool     `json:"synced"`
	Translated       bool     `json:"translated"`
	Bilingual        bool     `json:"bilingual"`
	NeedsTranslation bool     `json:"needsTranslation"`
	Formats          []string `json:"formats"`
	Locked           bool     `json:"locked"`
}

func (s *Server) toLyricRow(t store.Track, stored store.Lyric, ok, instrumental bool) lyricRow {
	row := lyricRow{
		ArtistID: t.ArtistID, AlbumID: t.AlbumID,
		ID:           t.ID,
		Title:        t.Title,
		Artist:       t.ArtistName,
		Album:        t.AlbumName,
		Duration:     int(t.Duration + 0.5),
		Source:       t.OriginType,
		State:        t.LyricState,
		LyricSource:  t.LyricSource,
		Instrumental: instrumental,
		Locked:       t.Locked,
	}
	if t.HasCover {
		row.Cover = s.coverRef(t.AlbumID)
	}
	if ok {
		row.Synced = stored.Synced
		row.WordSynced = stored.WordTiming != ""
		row.Translated = stored.Translated
		row.Bilingual = lyric.LooksBilingual(stored.Content)
		row.NeedsTranslation = lyric.NeedsTranslation(stored.Content)
	}
	row.Formats = s.lyricFormats(t, stored, ok)
	return row
}

// lyricFormats lists which lyric files exist next to the audio (LRC, TTML,
// Lyricsfile YAML), plus "tag" when the text came from embedded tags.
func (s *Server) lyricFormats(t store.Track, stored store.Lyric, ok bool) []string {
	if t.FilePath == "" {
		return nil
	}
	audio := filepath.Join(s.libraryPath, filepath.FromSlash(t.FilePath))
	var out []string
	seen := map[string]bool{}
	for _, path := range libraryfs.SidecarLyricPaths(audio) {
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			continue
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
		if ext == "yml" {
			ext = "yaml"
		}
		if seen[ext] {
			continue
		}
		seen[ext] = true
		out = append(out, ext)
	}
	if ok && stored.Source == lyric.SourceTag && !seen["tag"] {
		out = append(out, "tag")
	}
	return out
}

type lyricListResponse struct {
	Items    []lyricRow     `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PerPage  int            `json:"perPage"`
	Counts   map[string]int `json:"counts"`
	Unsynced int            `json:"unsynced"`
	Settings lyric.Settings `json:"settings"`
	Status   lyric.Stats    `json:"status"`
}

// handleLyrics lists tracks with their lyric state for the admin page.
func (s *Server) handleLyrics(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	switch state {
	case "", store.LyricNone, store.LyricPending, store.LyricDone, store.LyricMissing, store.LyricFailed:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid state"})
		return
	}
	hasLyrics := strings.TrimSpace(r.URL.Query().Get("lyrics"))
	switch hasLyrics {
	case "", "yes", "no":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid lyrics filter"})
		return
	}
	translation := strings.TrimSpace(r.URL.Query().Get("translation"))
	switch translation {
	case "", "translated", "pending", "none":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid translation filter"})
		return
	}
	synced := strings.TrimSpace(r.URL.Query().Get("synced"))
	switch synced {
	case "", "yes", "no", "word", "line":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid synced filter"})
		return
	}
	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	perPage := queryInt(r, "perPage", 30)
	if perPage > 200 {
		perPage = 200
	}

	tracks, total, err := s.store.LyricTracks(r.Context(), store.LyricFilter{
		Query:       r.URL.Query().Get("q"),
		State:       state,
		HasLyrics:   hasLyrics,
		Translation: translation,
		Synced:      synced,
		Limit:       perPage,
		Offset:      (page - 1) * perPage,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list tracks"})
		return
	}
	counts, err := s.store.LyricCounts(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot count lyrics"})
		return
	}
	settings, err := s.lyrics.Settings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read settings"})
		return
	}
	ids := make([]string, 0, len(tracks))
	for _, t := range tracks {
		ids = append(ids, t.ID)
	}
	storedLyrics, err := s.store.LyricsByTrackIDs(r.Context(), ids)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read lyrics"})
		return
	}
	states := map[string]bool{}
	if s.lyrics != nil {
		if states, err = s.lyrics.EffectiveInstrumentalMap(r.Context(), admin.ID, ids); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read instrumental votes"})
			return
		}
	}
	items := make([]lyricRow, 0, len(tracks))
	for _, t := range tracks {
		stored, ok := storedLyrics[t.ID]
		items = append(items, s.toLyricRow(t, stored, ok, states[t.ID]))
	}
	status := s.lyrics.Status()
	status.Pending = counts[store.LyricPending] + counts[store.LyricNone] + counts[store.LyricFailed]
	if decided, pending, err := s.store.LyricTranslationCounts(r.Context()); err == nil {
		status.TranslatedTotal = decided
		status.PendingTranslate = pending
	}
	unsynced, err := s.store.CountUnsyncedLyrics(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot count unsynced lyrics"})
		return
	}
	counts["word"] = s.store.WordCount(r.Context())
	writeJSON(w, http.StatusOK, lyricListResponse{
		Items: items, Total: total, Page: page, PerPage: perPage,
		Counts: counts, Unsynced: unsynced, Settings: settings, Status: status,
	})
}

// handleLyricSearch runs a manual lookup against every enabled provider. The
// form may override the track's metadata, which is useful when the local tags
// are wrong.
func (s *Server) handleLyricSearch(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		TrackID  string `json:"trackId"`
		Title    string `json:"title"`
		Artist   string `json:"artist"`
		Album    string `json:"album"`
		Duration int    `json:"duration"`
		Limit    int    `json:"limit"`
	}
	if err := jsonDecode(w, r, 16<<10, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	q := lyric.Query{
		Title:    strings.TrimSpace(body.Title),
		Artist:   strings.TrimSpace(body.Artist),
		Album:    strings.TrimSpace(body.Album),
		Duration: body.Duration,
	}
	if t, err := s.trackForLyrics(r.Context(), body.TrackID); err == nil && t != nil {
		base := s.lyrics.QueryFor(*t)
		if q.Title == "" {
			q.Title = base.Title
		}
		if q.Artist == "" {
			q.Artist = base.Artist
		}
		if q.Album == "" {
			q.Album = base.Album
		}
		if q.Duration <= 0 {
			q.Duration = base.Duration
		}
	}
	if q.Title == "" && q.Artist == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写歌名或艺人"})
		return
	}

	items, err := s.lyrics.Search(r.Context(), q, body.Limit)
	resp := map[string]any{"items": items, "query": q}
	if err != nil {
		resp["error"] = err.Error()
	}
	if items == nil {
		resp["items"] = []lyric.Result{}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleLyricTrack reads, replaces or clears one track's lyrics. POST applies a
// candidate returned by handleLyricSearch, PUT stores manually edited text.
func (s *Server) handleLyricTrack(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing track id"})
		return
	}
	t, err := s.trackForLyrics(r.Context(), id)
	if err != nil || t == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
		return
	}

	switch r.Method {
	case http.MethodGet:
		l, err := s.lyrics.Get(r.Context(), t.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read lyrics"})
			return
		}
		stored, ok := store.Lyric{}, false
		if l != nil {
			stored, ok = *l, true
		}
		instrumental := false
		if s.lyrics != nil {
			if value, voteErr := s.lyrics.EffectiveInstrumentalFor(r.Context(), t.ID, admin.ID); voteErr == nil {
				instrumental = value
			}
		}
		out := map[string]any{"track": s.toLyricRow(*t, stored, ok, instrumental)}
		if l != nil {
			out["content"] = l.Content
			out["source"] = l.Source
			out["synced"] = l.Synced
			out["bilingual"] = lyric.LooksBilingual(l.Content)
			out["updatedAt"] = l.UpdatedAt
			out["origin"] = l.Origin
			out["authoritative"] = lyricAuthoritative(l)
			out["version"] = l.Version
			out["translationOrigin"] = l.TranslationOrigin
			out["model"] = l.Model
			out["manualBy"] = l.ManualBy
			out["manualAt"] = l.ManualAt
		} else {
			out["content"] = ""
			out["source"] = ""
			out["synced"] = false
			out["bilingual"] = false
			out["origin"] = ""
			out["authoritative"] = false
			out["version"] = ""
			out["translationOrigin"] = ""
			out["model"] = ""
			out["manualBy"] = ""
			out["manualAt"] = ""
		}
		writeJSON(w, http.StatusOK, out)

	case http.MethodPut, http.MethodPost:
		var body struct {
			Words    []lyric.WordLine `json:"words"`
			Content  string           `json:"content"`
			Source   string           `json:"source"`
			RemoteID string           `json:"remoteId"`
		}
		if err := jsonDecode(w, r, 6<<20, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		content := strings.TrimSpace(body.Content)
		if content == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌词内容为空"})
			return
		}
		source := strings.TrimSpace(body.Source)
		if r.Method == http.MethodPut {
			source = lyric.SourceManual
		}
		switch source {
		case "", lyric.SourceManual, "upload":
			source = lyric.SourceManual
		default:
			if !s.lyrics.IsProvider(source) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown lyric source"})
				return
			}
		}
		if source == lyric.SourceManual || source == "upload" {
			if err := s.lyrics.ApplyManual(r.Context(), t.ID, content, admin.ID); err != nil {
				s.log.Warn("apply manual lyrics", "id", t.ID, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save lyrics: " + err.Error()})
				return
			}
		} else if err := s.lyrics.Apply(r.Context(), *t, lyric.Result{Content: content, Source: source, RemoteID: strings.TrimSpace(body.RemoteID), Words: body.Words}); err != nil {
			s.log.Warn("apply lyrics", "id", t.ID, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save lyrics: " + err.Error()})
			return
		}
		s.log.Info("lyrics saved", "id", t.ID, "source", source, "actor", admin.ID)
		s.translateLyricAsync(t.ID)
		w.WriteHeader(http.StatusNoContent)

	case http.MethodDelete:
		if err := s.lyrics.Clear(r.Context(), t.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot clear lyrics"})
			return
		}
		s.log.Info("lyrics cleared", "id", t.ID)
		w.WriteHeader(http.StatusNoContent)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET, PUT, POST or DELETE required"})
	}
}

// lyricAuthoritative reports whether the stored lyric is the administrator's
// authoritative manual version.
func lyricAuthoritative(l *store.Lyric) bool {
	if l == nil {
		return false
	}
	return l.Origin == lyric.SourceManual || l.Source == lyric.SourceManual || l.Source == "upload"
}

// translateLyricAsync asks the shared lyric service to decide/translate a
// freshly edited or uploaded lyric, then share it with local duplicates.
func (s *Server) translateLyricAsync(trackID string) {
	if s.lyrics == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := s.lyrics.TranslateTrack(ctx, trackID); err != nil {
			s.log.Warn("translate lyric", "id", trackID, "err", err)
		}
		// Duplicates of this song should get the same (translated) lyrics.
		s.lyrics.Share(ctx, trackID)
	}()
}

// handleLyricParse converts an uploaded lyric payload (LRC, plain text, TTML or
// Lyricsfile YAML) into LRC so the upload dialog can preview it and upload the
// converted text.
func (s *Server) handleLyricParse(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := jsonDecode(w, r, 6<<20, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	parsed, err := lyric.ParseInput(body.Content)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	lines := []lyric.Line{}
	if parsed.Synced {
		lines = lyric.Lines(parsed.LRC)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"format": parsed.Format,
		"words":  parsed.Words,
		"synced": parsed.Synced,
		"lrc":    parsed.LRC,
		"lines":  lines,
	})
}

// handleLyricSettings reads and writes the auto-backfill and provider switches.
func (s *Server) handleLyricSettings(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		settings, err := s.lyrics.Settings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read settings"})
			return
		}
		writeJSON(w, http.StatusOK, settings)
	case http.MethodPost:
		var body struct {
			Auto      bool `json:"auto"`
			Translate bool `json:"translate"`
			Providers []struct {
				ID      string `json:"id"`
				Enabled bool   `json:"enabled"`
			} `json:"providers"`
		}
		if err := jsonDecode(w, r, 16<<10, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		settings := lyric.Settings{Auto: body.Auto, Translate: body.Translate}
		if body.Providers != nil {
			settings.Providers = make([]lyric.ProviderInfo, 0, len(body.Providers))
			for _, p := range body.Providers {
				settings.Providers = append(settings.Providers, lyric.ProviderInfo{ID: p.ID, Enabled: p.Enabled})
			}
		}
		if err := s.lyrics.SaveSettings(r.Context(), settings); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save settings"})
			return
		}
		fresh, err := s.lyrics.Settings(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read settings"})
			return
		}
		writeJSON(w, http.StatusOK, fresh)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handlePlayerLyrics serves lyrics to the built-in player. It accepts the same
// virtual ids as the stream endpoint.
func (s *Server) handlePlayerLyrics(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	t, err := s.trackForLyrics(r.Context(), id)
	if err != nil || t == nil {
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "content": "", "synced": false})
		return
	}
	out := map[string]any{"id": t.ID, "title": t.Title, "artist": t.ArtistName, "synced": false, "source": "", "content": ""}
	l, err := s.lyrics.Get(r.Context(), t.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read lyrics"})
		return
	}
	if l != nil {
		offsetMs := lyric.OffsetMs(l.Content)
		if s.lyrics != nil {
			if effective, err := s.lyrics.EffectiveOffsetFor(r.Context(), l, user.ID); err == nil {
				offsetMs = effective
			}
		}
		out["content"] = l.Content
		out["words"] = lyric.DecodeWords(l.WordTiming)
		out["offsetMs"] = offsetMs
		out["synced"] = l.Synced
		out["source"] = l.Source
	}
	writeJSON(w, http.StatusOK, out)
}

// trackForLyrics resolves a library id or a leftover virtual prefix:id id.
func (s *Server) trackForLyrics(ctx context.Context, id string) (*store.Track, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("missing id")
	}
	if t, err := s.store.Track(ctx, id); err == nil {
		return t, nil
	}
	if prefix, sourceID, ok := s.online.ParseRef(id); ok && s.online.Enabled() {
		if name, found := s.online.SourceName(prefix); found {
			if t, err := s.store.TrackByOrigin(ctx, name, sourceID); err == nil {
				return t, nil
			}
		}
	}
	return nil, store.ErrNotFound
}

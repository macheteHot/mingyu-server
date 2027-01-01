package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

// playerSong is the shape the minimal web player needs. It carries just enough
// to render a row and build a stream URL.
type playerSong struct {
	ArtistID string            `json:"artistId,omitempty"`
	AlbumID  string            `json:"albumId,omitempty"`
	Played   string            `json:"played,omitempty"`
	Count    int               `json:"count,omitempty"`
	ID       string            `json:"id"`
	Cover    string            `json:"cover,omitempty"`
	Title    string            `json:"title"`
	Artist   string            `json:"artist"`
	Artists  []store.ArtistRef `json:"artists"`
	Album    string            `json:"album"`
	Duration int               `json:"duration"`
	Source   string            `json:"source"`
	Local    bool              `json:"local"`
}

// playerSearchLimit bounds the local matches returned to the search page. The
// page paginates client-side, so returning the whole library match set is fine;
// the old 20-row preview hid most of a broad artist search.
const playerSearchLimit = 20000

// Return only playback metadata, independent of the visible library page.
func (s *Server) handlePlayerQueue(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		http.Error(w, "unauthenticated", 401)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "GET required", 405)
		return
	}
	q := r.URL.Query()
	var list []store.Track
	var err error
	if q.Get("random") == "1" {
		list, err = s.store.RandomTracks(r.Context(), 50)
	} else {
		list, _, err = s.store.SongPage(r.Context(), strings.TrimSpace(q.Get("q")), q.Get("artist"), q.Get("album"), q.Get("sort"), q.Get("order"), -1, 0, songFilter(r, user.ID))
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法读取播放队列"})
		return
	}
	out := make([]playerSong, 0, len(list))
	for _, t := range list {
		if t.FilePath != "" {
			out = append(out, s.localPlayerSong(t))
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) handlePlayerPlayed(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		http.Error(w, "unauthenticated", 401)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", 405)
		return
	}
	id := r.URL.Query().Get("id")
	t, err := s.trackForLyrics(r.Context(), id)
	if err == store.ErrNotFound {
		if pt, ok := s.lookupPluginTrack(r.Context(), id); ok {
			t = &store.Track{ID: pt.ID}
			err = nil
		}
	}
	if err == nil && t != nil {
		if err := s.store.RecordPlay(r.Context(), user.ID, t.ID, time.Now()); err != nil {
			http.Error(w, "cannot save play", 500)
			return
		}

	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePlayerSearch reuses the shared search pipeline and returns plain JSON
// for the built-in player.
func (s *Server) handlePlayerSearch(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}

	ctx := r.Context()
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	_, _, tracks, err := s.store.Search(ctx, query, 0, 0, playerSearchLimit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "search failed"})
		return
	}

	out := make([]playerSong, 0, len(tracks))
	if query == "" || r.URL.Query().Get("local") == "1" || s.online == nil || !s.online.Enabled() {
		for _, t := range tracks {
			out = append(out, s.localPlayerSong(t))
		}
		writeJSON(w, http.StatusOK, map[string]any{"songs": out})
		return
	}

	localByID := make(map[string]store.Track, len(tracks))
	candidates := make([]online.Track, 0, len(tracks))
	for _, t := range tracks {
		localByID[t.ID] = t
		candidates = append(candidates, online.Track{
			Source:   "local",
			ID:       t.ID,
			Title:    t.Title,
			Uploader: t.ArtistName,
			Duration: int(t.Duration + 0.5),
		})
	}

	ordered, err := s.online.SearchAs(ctx, user.ID, query, candidates)
	if err != nil {
		for _, t := range tracks {
			out = append(out, s.localPlayerSong(t))
		}
		writeJSON(w, http.StatusOK, map[string]any{"songs": out})
		return
	}

	for _, t := range ordered {
		if t.Source == "local" {
			if lt, ok := localByID[t.ID]; ok {
				out = append(out, s.localPlayerSong(lt))
				continue
			}
			if lt, err := s.store.VisibleTrack(ctx, t.ID); err == nil {
				out = append(out, s.localPlayerSong(*lt))
			}
			continue
		}
		if t.Hint != "" || t.Source == online.HintSource {
			out = append(out, playerSong{
				ID:     t.Key(),
				Title:  t.Title,
				Source: online.HintSource,
			})
			continue
		}
		if local, ok := s.trackByRef(ctx, t.Key()); ok && !local.Missing && local.FilePath != "" {
			song := s.localPlayerSong(local)
			song.Source = t.Source
			out = append(out, song)
			continue
		}
		pt, err := s.online.EnsurePluginTrackFor(ctx, t)
		if err != nil {
			if s.log != nil {
				s.log.Warn("web player search plugin track", "source", t.Source, "id", t.ID, "err", err)
			}
			continue
		}
		if local, err := s.store.VisibleTrack(ctx, pt.ID); err == nil && local.FilePath != "" {
			song := s.localPlayerSong(*local)
			song.Source = t.Source
			out = append(out, song)
			continue
		}
		if s.hiddenLocalTrack(ctx, pt.ID) {
			continue
		}
		out = append(out, s.pluginPlayerSong(pt))
	}

	writeJSON(w, http.StatusOK, map[string]any{"songs": out})
}

func (s *Server) localPlayerSong(t store.Track) playerSong {
	cover := ""
	if t.HasCover {
		cover = s.coverRef(t.AlbumID)
	}
	return playerSong{
		ArtistID: t.ArtistID, AlbumID: t.AlbumID,
		Cover:    cover,
		ID:       t.ID,
		Title:    t.Title,
		Artist:   t.ArtistName,
		Artists:  trackArtists(t),
		Album:    t.AlbumName,
		Duration: int(t.Duration + 0.5),
		Source:   "local",
		Local:    true,
	}
}

// handlePlayerStream serves a local file or proxies a plugin source for the
// built-in player.
func (s *Server) handlePlayerStream(w http.ResponseWriter, r *http.Request) {
	if s.currentUser(w, r) == nil {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}

	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}

	if t, err := s.store.VisibleTrack(r.Context(), id); err == nil {
		if s.online != nil {
			s.online.PromotePlayingTrack(r.Context(), t.ID)
		}
		s.servePlayerFile(w, r, *t)
		return
	}
	if pt, ok := s.lookupPluginTrack(r.Context(), id); ok {
		if s.online == nil || !s.online.Enabled() {
			http.Error(w, "sources are disabled", http.StatusServiceUnavailable)
			return
		}
		if err := s.online.ServePluginTrack(w, r, pt); err != nil {
			http.Error(w, "cannot play track: "+err.Error(), http.StatusBadGateway)
		}
		return
	}
	if s.online != nil && s.online.Enabled() {
		if prefix, sourceID, ok := s.online.ParseRef(id); ok {
			if prefix == online.HintPrefix {
				http.Error(w, s.online.HintText(r.Context(), sourceID), http.StatusServiceUnavailable)
				return
			}
			if sourceName, found := s.online.SourceName(prefix); found {
				if s.hiddenLocalOrigin(r.Context(), sourceName, sourceID) {
					http.Error(w, "song not found", http.StatusNotFound)
					return
				}
				if t, err := s.store.VisibleTrackByOrigin(r.Context(), sourceName, sourceID); err == nil && t.FilePath != "" {
					s.online.PromotePlayingTrack(r.Context(), t.ID)
					s.servePlayerFile(w, r, *t)
					return
				}
				if err := s.online.Serve(w, r, prefix, sourceID); err != nil {
					http.Error(w, "cannot play track: "+err.Error(), http.StatusBadGateway)
				}
				return
			}
		}
	}
	http.Error(w, "song not found", http.StatusNotFound)
}

func (s *Server) servePlayerFile(w http.ResponseWriter, r *http.Request, t store.Track) {
	if t.FilePath == "" {
		http.Error(w, "track is not downloaded yet", http.StatusNotFound)
		return
	}

	root, err := filepath.Abs(s.libraryPath)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	path, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(t.FilePath)))
	if err != nil || !strings.HasPrefix(path, root+string(filepath.Separator)) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}

	// No request means "keep the original", and a format the browser can
	// already decode is not re-encoded.
	format, bitRate, needsTranscode := transcode.Plan(t.Suffix, t.Codec, t.BitRate,
		r.URL.Query().Get("format"), r.URL.Query().Get("maxBitRate"))
	if needsTranscode {
		if err := s.transcoder.ServeAt(w, r, t.ID, path, t.FileMTime, format, bitRate, 0,
			transcode.ServeOptions{SampleRate: t.SampleRate, DurationSeconds: float64(t.Duration)}); err != nil {
			http.Error(w, "transcode failed: "+err.Error(), http.StatusInternalServerError)
		}
		return
	}

	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "file missing", http.StatusNotFound)
		return
	}
	defer f.Close()

	contentType := t.ContentType
	if contentType == "" {
		contentType = media.ContentType(path)
	}
	w.Header().Set("Content-Type", contentType)
	if st, statErr := f.Stat(); statErr == nil {
		format := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t.Suffix, ".")))
		if format == "" {
			format = strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
		}
		media.SetOutputMeta(w.Header(), format, t.BitRate, t.SampleRate, st.Size(), false)
	}
	_ = media.ServeFile(w, r, f, filepath.Base(path), contentType)
}

package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/covergrid"
	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// playlistIDRe also guards the cover filename, so an id can never climb out of
// the covers directory.
var playlistIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// playlistView is one row of the admin playlist page.
type playlistView struct {
	Revision     int     `json:"revision"`
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Comment      string  `json:"comment"`
	Public       bool    `json:"public"`
	SongCount    int     `json:"songCount"`
	Duration     float64 `json:"duration"`
	CreatedAt    string  `json:"createdAt"`
	ChangedAt    string  `json:"changedAt"`
	HasCover     bool    `json:"hasCover"`
	CoverVersion int64   `json:"coverVersion"`
}

type playlistEntryView struct {
	ArtistID  string            `json:"artistId"`
	Artists   []store.ArtistRef `json:"artists,omitempty"`
	Source    string            `json:"source,omitempty"`
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Artist    string            `json:"artist"`
	Album     string            `json:"album"`
	AlbumID   string            `json:"albumId"`
	Duration  float64           `json:"duration"`
	Suffix    string            `json:"suffix"`
	Cover     string            `json:"cover"`
	Missing   bool              `json:"missing"`
	Ready     bool              `json:"ready"`
	PlayCount int               `json:"playCount"`
}

type playlistDetailView struct {
	playlistView
	Entries []playlistEntryView `json:"entries"`
}

func (s *Server) playlistCoverPath(id string) string {
	return libraryfs.PlaylistCoverPath(libraryfs.CoversDir(s.cfg.AppDataPath()), id)
}

// playlistCoverSource returns the image to show for a playlist: the uploaded
// cover when there is one, otherwise a 2x2 grid of the album art of its first
// entries (fewer repeat to fill), so a fresh playlist is not a grey box.
func (s *Server) playlistCoverSource(ctx context.Context, id string) string {
	path := s.playlistCoverPath(id)
	if st, err := os.Stat(path); err == nil && !st.IsDir() && st.Size() > 0 {
		return path
	}
	albums, err := s.store.PlaylistAlbums(ctx, id)
	if err != nil {
		return ""
	}
	coversDir := libraryfs.CoversDir(s.cfg.AppDataPath())
	var covers []string
	for _, album := range albums {
		if len(covers) == 4 {
			break
		}
		cover := libraryfs.CoverPath(coversDir, album)
		if st, err := os.Stat(cover); err == nil && st.Size() > 0 {
			covers = append(covers, cover)
		}
	}
	switch len(covers) {
	case 0:
		return ""
	case 1:
		return covers[0]
	}
	grid := filepath.Join(coversDir, libraryfs.PlaylistCoverID(id)+".grid.jpg")
	if covergrid.Ensure(ctx, grid, covers) {
		return grid
	}
	return covers[0]
}

func (s *Server) playlistCoverInfo(ctx context.Context, id string) (bool, int64) {
	st, err := os.Stat(s.playlistCoverSource(ctx, id))
	if err != nil || st.IsDir() {
		return false, 0
	}
	return true, st.ModTime().UnixMilli()
}

func (s *Server) viewPlaylist(ctx context.Context, p store.Playlist) playlistView {
	hasCover, version := s.playlistCoverInfo(ctx, p.ID)
	return playlistView{
		Revision: p.Revision,
		ID:       p.ID, Name: p.Name, Comment: p.Comment, Public: p.Public,
		SongCount: p.SongCount, Duration: p.Duration,
		CreatedAt: p.CreatedAt, ChangedAt: p.ChangedAt,
		HasCover: hasCover, CoverVersion: version,
	}
}

// handlePlaylists lists the playlists of the signed-in user. Public playlists
// are not a feature here: the page always shows exactly the caller's own lists.
func (s *Server) handlePlaylists(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Name string
			Add  []string
		}
		if jsonDecode(w, r, 2<<20, &body) != nil || strings.TrimSpace(body.Name) == "" || len(body.Name) > 512 || !s.validSongs(r.Context(), body.Add) {
			writeJSON(w, 400, map[string]string{"error": "请检查歌单名和歌曲 ID"})
			return
		}
		ids := body.Add
		p, err := s.store.CreatePlaylist(r.Context(), user.ID, strings.TrimSpace(body.Name), ids)
		if err != nil {
			if errors.Is(err, store.ErrPlaylistDuplicate) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲重复或已在歌单中"})
				return
			}
			writeJSON(w, 500, map[string]string{"error": "新建歌单失败"})
			return
		}
		s.online.SavePlaylistTracks(context.WithoutCancel(r.Context()), user.ID, ids)
		writeJSON(w, 201, s.viewPlaylist(r.Context(), *p))
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	list, err := s.store.OwnedPlaylists(r.Context(), user.ID)
	if err != nil {
		s.log.Error("list playlists", "user", user.Username, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放列表"})
		return
	}
	out := make([]playlistView, 0, len(list))
	for _, p := range list {
		if p.OwnerID != user.ID {
			continue
		}
		out = append(out, s.viewPlaylist(r.Context(), p))
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePlaylist serves one playlist: GET returns its entries, PATCH updates
// its public flag, DELETE removes the playlist, the /cover suffix serves,
// replaces or removes the cover image, and DELETE on /tracks/<index> removes
// one entry.
func (s *Server) handlePlaylist(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/admin/playlists/")
	id, tail, _ := strings.Cut(rest, "/")
	if !playlistIDRe.MatchString(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such playlist"})
		return
	}
	p, err := s.store.Playlist(r.Context(), user.ID, id)
	if err != nil || p.OwnerID != user.ID {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such playlist"})
		return
	}

	switch tail {
	case "":
		switch r.Method {
		case http.MethodGet:
			s.writePlaylistDetail(w, r, *p, user.ID)
		case http.MethodPatch:
			var body struct {
				Public   *bool `json:"public"`
				Name     *string
				Comment  *string
				Add      []string
				Remove   []int
				Revision *int
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
			if err := dec.Decode(&body); err != nil || (body.Public == nil && body.Name == nil && body.Comment == nil && len(body.Remove) == 0 && len(body.Add) == 0) || (len(body.Remove) > 0 && body.Revision == nil) || !s.validSongs(r.Context(), body.Add) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请检查歌单内容"})
				return
			}
			edit := store.PlaylistEdit{Comment: body.Comment, Public: body.Public, Add: body.Add, Remove: body.Remove, Revision: body.Revision}
			if body.Name != nil {
				edit.Name = strings.TrimSpace(*body.Name)
				if edit.Name == "" || len(edit.Name) > 512 {
					writeJSON(w, 400, map[string]string{"error": "歌单名无效"})
					return
				}
			}
			if err := s.store.EditPlaylist(r.Context(), user.ID, id, &edit); err != nil {
				if errors.Is(err, store.ErrPlaylistDuplicate) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲重复或已在歌单中"})
					return
				}
				if err == store.ErrPlaylistChanged {
					writeJSON(w, 409, map[string]string{"error": "歌单已变更，请刷新后重试"})
					return
				}
				if err == store.ErrNotFound {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such playlist"})
					return
				}
				s.log.Error("update playlist public", "id", id, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法更新播放列表"})
				return
			}
			s.online.SavePlaylistTracks(context.WithoutCancel(r.Context()), user.ID, edit.Add)
			updated, err := s.store.Playlist(r.Context(), user.ID, id)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放列表"})
				return
			}
			writeJSON(w, http.StatusOK, struct {
				playlistView
				Added int `json:"added"`
			}{s.viewPlaylist(r.Context(), *updated), len(edit.Add)})
		case http.MethodDelete:
			if err := s.store.DeletePlaylist(r.Context(), user.ID, id); err != nil {
				if err == store.ErrNotFound {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such playlist"})
					return
				}
				s.log.Error("delete playlist", "id", id, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法删除播放列表"})
				return
			}
			coversDir := libraryfs.CoversDir(s.cfg.AppDataPath())
			_ = os.Remove(libraryfs.PlaylistCoverPath(coversDir, id))
			_ = os.Remove(filepath.Join(coversDir, libraryfs.PlaylistCoverID(id)+".grid.jpg"))
			w.WriteHeader(http.StatusNoContent)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET, PATCH or DELETE required"})
		}
	case "cover":
		s.handlePlaylistCover(w, r, id)
	default:
		if rest, ok := strings.CutPrefix(tail, "tracks/"); ok {
			s.handlePlaylistTrack(w, r, user.ID, id, rest)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such endpoint"})
	}
}

// handlePlaylistTrack removes one entry by its 0-based index in the playlist.
// Removing the track from the playlist never deletes the track itself.
func (s *Server) handlePlaylistTrack(w http.ResponseWriter, r *http.Request, userID, id, rawIndex string) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "DELETE required"})
		return
	}
	idx, err := strconv.Atoi(rawIndex)
	if err != nil || idx < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid track index"})
		return
	}
	ctx := r.Context()
	ids, err := s.store.PlaylistTrackIDs(ctx, id)
	if err != nil {
		s.log.Error("playlist tracks", "id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放列表"})
		return
	}
	if idx >= len(ids) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such track"})
		return
	}
	if err := s.store.UpdatePlaylist(ctx, userID, id, "", "", nil, nil, []int{idx}); err != nil {
		s.log.Error("remove playlist track", "id", id, "index", idx, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法移除歌曲"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writePlaylistDetail(w http.ResponseWriter, r *http.Request, p store.Playlist, userID string) {
	ctx := r.Context()
	ids, err := s.store.PlaylistTrackIDs(ctx, p.ID)
	if err != nil {
		s.log.Error("playlist tracks", "id", p.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放列表"})
		return
	}
	rawTracks, err := s.store.TracksByIDs(ctx, ids)
	if err != nil {
		s.log.Error("playlist tracks", "id", p.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放列表"})
		return
	}
	hiddenLocal := make(map[string]bool)
	tracks := make(map[string]store.Track, len(rawTracks))
	for id, t := range rawTracks {
		if t.Locked {
			tracks[id] = t
		} else {
			hiddenLocal[id] = true
		}
	}
	pluginTracks, err := s.store.ListPluginTracks(ctx, ids)
	if err != nil {
		s.log.Error("playlist plugin tracks", "id", p.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放列表"})
		return
	}
	for id := range hiddenLocal {
		delete(pluginTracks, id)
	}

	entries := make([]playlistEntryView, 0, len(ids))
	trackIDs := make([]string, 0, len(ids))
	appendPlugin := func(pt store.PluginTrack) {
		trackIDs = append(trackIDs, pt.ID)
		entries = append(entries, playlistEntryView{
			ID: pt.ID, Title: pt.Title, Artist: pt.Artist, Album: "",
			Source: pt.Source, Duration: float64(pt.Duration),
			Cover: s.onlineCoverRef(pt.Prefix, pt.RemoteID),
			Ready: s.pluginReady(pt),
		})
	}
	for _, raw := range ids {
		if hiddenLocal[raw] {
			entries = append(entries, playlistEntryView{ID: raw, Title: raw, Missing: true})
			continue
		}
		t, ok := tracks[raw]
		if !ok {
			// Playlists keep the virtual prefix:id reference from before a download;
			// resolve it to the local row by origin first.
			t, ok = s.trackByRef(ctx, raw)
		}
		if !ok {
			if pt, found := pluginTracks[raw]; found {
				appendPlugin(pt)
				continue
			}
			if pt, found := s.lookupPluginTrack(ctx, raw); found {
				appendPlugin(pt)
				continue
			}
		}
		if !ok {
			entries = append(entries, playlistEntryView{ID: raw, Title: raw, Missing: true})
			continue
		}
		trackIDs = append(trackIDs, t.ID)
		cover := ""
		if t.HasCover {
			cover = s.coverRef(t.AlbumID)
		}
		entries = append(entries, playlistEntryView{
			ID: t.ID, Title: t.Title, Artist: t.ArtistName, ArtistID: t.ArtistID, Artists: trackArtists(t), Album: t.AlbumName,
			AlbumID: t.AlbumID, Duration: t.Duration, Suffix: t.Suffix, Cover: cover,
			Missing: t.Missing, Ready: t.FilePath != "" && !t.Missing,
		})
	}

	ann, err := s.store.Annotations(ctx, userID, "track", trackIDs)
	if err != nil {
		s.log.Error("playlist annotations", "id", p.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取播放次数"})
		return
	}
	for i := range entries {
		entries[i].PlayCount = ann[entries[i].ID].PlayCount
	}

	out := playlistDetailView{playlistView: s.viewPlaylist(ctx, p), Entries: entries}
	writeJSON(w, http.StatusOK, out)
}

// trackByRef maps a leftover virtual online id to the local row so the preview
// matches what clients play.
func (s *Server) trackByRef(ctx context.Context, raw string) (store.Track, bool) {
	if s.online == nil || !s.online.Enabled() {
		return store.Track{}, false
	}
	prefix, sourceID, ok := s.online.ParseRef(raw)
	if !ok {
		return store.Track{}, false
	}
	sourceName, found := s.online.SourceName(prefix)
	if !found {
		return store.Track{}, false
	}
	t, err := s.store.VisibleTrackByOrigin(ctx, sourceName, sourceID)
	if err != nil {
		return store.Track{}, false
	}
	return *t, true
}

// handlePlaylistCover serves, replaces and removes a playlist's cover. The SPA
// always uploads a downscaled JPEG, so the server only accepts JPEG.
func (s *Server) handlePlaylistCover(w http.ResponseWriter, r *http.Request, id string) {
	path := s.playlistCoverPath(id)

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		f, err := os.Open(s.playlistCoverSource(r.Context(), id))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		// Covers are replaced in place, so force revalidation.
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, libraryfs.PlaylistCoverID(id)+".jpg", st.ModTime(), f)

	case http.MethodPost:
		if status, msg := saveJPEGPart(w, r, "cover", path, "封面"); status != 0 {
			writeJSON(w, status, map[string]string{"error": msg})
			return
		}
		hasCover, version := s.playlistCoverInfo(r.Context(), id)
		writeJSON(w, http.StatusOK, map[string]any{"hasCover": hasCover, "coverVersion": version})

	case http.MethodDelete:
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法删除封面"})
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		w.Header().Set("Allow", "GET, HEAD, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

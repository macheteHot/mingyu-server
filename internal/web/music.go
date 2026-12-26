package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func songFilter(r *http.Request, uid string) store.SongFilter {
	q := r.URL.Query()
	return store.SongFilter{UserID: uid, Source: q.Get("source"), Format: q.Get("format"), Quality: q.Get("quality")}
}

func (s *Server) validSongs(ctx context.Context, ids []string) bool {
	if len(ids) > 20000 {
		return false
	}
	tracks, err := s.store.TracksByIDs(ctx, ids)
	if err != nil {
		return false
	}
	for _, id := range ids {
		if t, ok := tracks[id]; ok && !t.Missing {
			continue
		}
		if s.online == nil || !s.online.Enabled() {
			return false
		}
		if strings.HasPrefix(id, store.FMPreviewPrefix) {
			if _, err := s.store.FMPreview(ctx, id); err == nil {
				continue
			}
		}
		prefix, _, ok := s.online.ParseRef(id)
		if !ok || prefix == online.HintPrefix || !strings.HasPrefix(id, prefix+":") {
			return false
		}
	}
	return true
}

func (s *Server) handleMusic(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(w, r)
	if u == nil {
		w.WriteHeader(401)
		return
	}
	ctx, uid := r.Context(), u.ID
	q := r.URL.Query()
	kind, id := q.Get("kind"), q.Get("id")
	w.Header().Set("Cache-Control", "private, no-store")
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if kind == "smart" {
		switch r.Method {
		case http.MethodGet:
			lists, err := s.store.SmartPlaylists(ctx, uid)
			if err != nil {
				fail(500, "无法读取智能歌单")
				return
			}
			writeJSON(w, 200, lists)
		case http.MethodPost:
			var p store.SmartPlaylist
			if jsonDecode(w, r, 16<<10, &p) != nil || strings.TrimSpace(p.Name) == "" || len(p.Name) > 512 {
				fail(400, "请检查歌单名称")
				return
			}
			params, err := url.ParseQuery(p.Rules)
			if err != nil {
				fail(400, "筛选条件无效")
				return
			}
			rules := url.Values{"tab": {"songs"}}
			for _, key := range []string{"artist", "album", "songsQ", "songsSource", "songsQuality", "songsFormat", "songsSort", "detailQ", "detailSource", "detailQuality", "detailFormat", "detailSort"} {
				if v := params.Get(key); v != "" {
					rules.Set(key, v)
				}
			}
			if err := s.store.CreateSmartPlaylist(ctx, uid, strings.TrimSpace(p.Name), rules.Encode()); err != nil {
				fail(409, "未能保存，请检查智能歌单是否重名")
				return
			}
			w.WriteHeader(201)
		case http.MethodDelete:
			if err := s.store.DeleteSmartPlaylist(ctx, uid, id); err != nil {
				fail(404, "未找到智能歌单")
				return
			}
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
		return
	}
	if r.Method == http.MethodPut {
		switch kind {
		case "profile":
			if s.requireAdmin(w, r) == nil {
				return
			}
			var body struct{ Name, Bio, Aliases string }
			if jsonDecode(w, r, 16<<10, &body) != nil {
				fail(400, "请检查歌手资料")
				return
			}
			if name := strings.TrimSpace(body.Name); name != "" {
				if len([]rune(name)) > 200 {
					fail(400, "歌手名过长")
					return
				}
				if err := s.store.SetArtistName(ctx, id, name); err != nil {
					fail(404, "未找到歌手")
					return
				}
			}
			if err := s.store.SaveArtistProfile(ctx, id, strings.TrimSpace(body.Bio), strings.TrimSpace(body.Aliases)); err != nil {
				fail(400, "未能保存歌手资料")
				return
			}
		case "star":
			var body struct {
				Star          *bool
				Title, Artist string
				Duration      int
			}
			if jsonDecode(w, r, 16<<10, &body) != nil || body.Star == nil || !s.validSongs(ctx, []string{id}) {
				fail(400, "歌曲不可用")
				return
			}
			var err error
			if s.online != nil {
				if prefix, remote, ok := s.online.ParseRef(id); ok && prefix != "hint" {
					source, _ := s.online.SourceName(prefix)
					id, err = s.store.ReserveFM(ctx, store.FMSong{Source: source, Prefix: prefix, RemoteID: remote, Title: body.Title, Artist: body.Artist, Duration: body.Duration})
				}
			}
			if err == nil {
				if s.online != nil {
					err = s.online.StarTrack(ctx, uid, id, *body.Star)
				} else {
					err = s.store.SetStar(ctx, uid, "track", id, *body.Star)
				}
			}
			if err != nil {
				fail(500, "收藏失败，请检查音源及磁盘空间")
				return
			}
			writeJSON(w, 200, map[string]string{"id": id})
			return
		default:
			w.WriteHeader(405)
			return
		}
		w.WriteHeader(204)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	switch kind {
	case "state":
		stars, err := s.store.StarKeys(ctx, uid)
		if err != nil {
			fail(500, "无法读取收藏")
			return
		}
		writeJSON(w, 200, map[string]any{"stars": stars})
	case "info":
		t, err := s.store.Track(ctx, id)
		if err != nil {
			fail(404, "歌曲尚未入库")
			return
		}
		path := ""
		if u.IsAdmin {
			path = t.FilePath
		}
		writeJSON(w, 200, map[string]any{"song": s.browseSong(*t), "path": path, "codec": t.Codec, "sampleRate": t.SampleRate, "bitDepth": t.BitDepth, "channels": t.Channels})
	case "artists":
		list, err := s.store.FrequentArtists(ctx, uid)
		if err != nil {
			fail(500, "无法读取常听歌手")
			return
		}
		out := []browseArtist{}
		for _, a := range list {
			out = append(out, browseArtist{ID: a.ID, Name: a.Name, Cover: s.coverRef(a.CoverArtID)})
		}
		writeJSON(w, 200, out)
	case "downloads":
		if s.requireAdmin(w, r) == nil {
			return
		}
		writeJSON(w, 200, s.online.DownloadTasks())
	case "history", "favorites", "frequent", "radio", "unplayed", "new":
		limit := min(20000, queryInt(r, "limit", 20000))
		if kind == "radio" || kind == "unplayed" {
			limit = min(limit, 100)
		}
		list, err := s.store.Listening(ctx, uid, kind, limit)
		if err != nil {
			s.log.Error("listening", "err", err)
			fail(500, "无法读取音乐")
			return
		}
		out := []playerSong{}
		for _, t := range list {
			out = append(out, playerSong{ID: t.ID, Title: t.Title, Artist: t.Artist, ArtistID: t.ArtistID, Album: t.Album, AlbumID: t.AlbumID, Cover: s.coverRef(t.Cover), Local: t.Local, Source: t.Source, Duration: int(t.Duration + .5), Count: t.Count, Played: t.Played})
		}
		writeJSON(w, 200, out)
	default:
		fail(400, "未知分类")
	}
}

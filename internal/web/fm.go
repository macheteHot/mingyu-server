package web

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/macheteHot/mingyu-server/internal/covergrid"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func (s *Server) handleFM(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, 401, map[string]string{"error": "请先登录"})
		return
	}
	ctx, uid := r.Context(), user.ID
	if r.Method == http.MethodGet && r.URL.Query().Get("cover") == "1" {
		covergrid.ServeFM(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if changed := r.URL.Query().Get("log"); r.Method == http.MethodGet && changed != "" {
		detail, err := s.store.FMLog(ctx, uid, changed)
		if err == store.ErrNotFound {
			writeJSON(w, 404, map[string]string{"error": "本批推荐日志不存在或已过期"})
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "无法读取推荐日志"})
			return
		}
		writeJSON(w, 200, detail)
		return
	}
	running := s.online.FMRunning(uid)
	m, err := s.online.FM(ctx, uid)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法读取 AI推荐"})
		return
	}
	ids := []string{}
	known := map[string]bool{}
	for _, b := range m.Batches {
		for _, t := range b.Songs {
			if !known[t.ID] {
				ids = append(ids, t.ID)
				known[t.ID] = true
			}
		}
	}
	if r.Method == http.MethodPost {
		var req struct {
			Discover *bool  `json:"discover"`
			Refresh  bool   `json:"refresh"`
			ID       string `json:"id"`
			Star     *bool  `json:"star"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
			writeJSON(w, 400, map[string]string{"error": "无效请求"})
			return
		}
		switch {
		case req.Star != nil && known[req.ID]:
			err = s.online.StarTrack(ctx, uid, req.ID, *req.Star)
		case req.Discover != nil || req.Refresh:
			if s.online.FMRunning(uid) {
				writeJSON(w, 409, map[string]string{"error": "正在更新推荐，请稍后再试"})
				return
			}
			if req.Discover != nil && *req.Discover && !user.AIRecommendationEnabled {
				writeJSON(w, 403, map[string]string{"error": "管理员未开启该用户的 AI 推荐"})
				return
			}
			if req.Discover != nil {
				m.Discover = *req.Discover
				err = s.store.SetFMDiscovery(ctx, uid, m.Discover)
			}
			if err == nil {
				s.online.RefreshFM(context.WithoutCancel(ctx), uid)
			}
		default:
			writeJSON(w, 400, map[string]string{"error": "无效操作"})
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "操作失败，请检查音源及磁盘空间"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	} else if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ann, err := s.store.Annotations(ctx, uid, "track", ids)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法读取收藏"})
		return
	}
	tracks, err := s.store.VisibleTracksByIDs(ctx, ids)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法读取曲库"})
		return
	}
	starred := map[string]bool{}
	for _, id := range ids {
		starred[id] = ann[id].Starred()
	}
	for i, b := range m.Batches {
		available := b.Songs[:0]
		for _, t := range b.Songs {
			t.DownloadState = ""
			if local, ok := tracks[t.ID]; ok && !local.Missing {
				t.Source = "local"
				t.ArtistID, t.AlbumID, t.Album = local.ArtistID, local.AlbumID, local.AlbumName
				if local.HasCover {
					t.Cover = s.coverRef(local.AlbumID)
				}
			} else if t.Source == "local" {
				continue
			} else if s.hiddenLocalTrack(ctx, t.ID) {
				continue
			} else if pt, e := s.store.PluginTrack(ctx, t.ID); e == nil {
				t.DownloadState = s.online.PluginDownloadState(pt)
			}
			available = append(available, t)
		}
		m.Batches[i].Songs = available
	}
	m.Discover = m.Discover && user.AIRecommendationEnabled
	writeJSON(w, 200, struct {
		store.FMMix
		Running                 bool            `json:"running"`
		Starred                 map[string]bool `json:"starred"`
		AIRecommendationEnabled bool            `json:"aiRecommendationEnabled"`
		CacheSongs              bool            `json:"cacheSongs"`
	}{m, running, starred, user.AIRecommendationEnabled, user.CacheSongs})
}

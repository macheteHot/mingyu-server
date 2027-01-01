package web

import (
	"context"
	"net/http"
	"strings"
	"time"
)

type adminArtistCoverItem struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Cover         string `json:"cover"`
	SongCount     int    `json:"songCount"`
	AlbumCount    int    `json:"albumCount"`
	LastAttempt   string `json:"lastAttempt,omitempty"`
	CooldownUntil string `json:"cooldownUntil,omitempty"`
	Status        string `json:"status"`
}

type adminAlbumCoverItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Artist    string `json:"artist"`
	Cover     string `json:"cover"`
	SongCount int    `json:"songCount"`
	Year      int    `json:"year"`
	Status    string `json:"status"`
}

type adminArtistCoverStatus struct {
	Total     int                    `json:"total"`
	WithCover int                    `json:"withCover"`
	Missing   int                    `json:"missing"`
	Pending   int                    `json:"pending"`
	Ready     int                    `json:"ready"`
	Cooldown  int                    `json:"cooldown"`
	Available bool                   `json:"available"`
	Plugins   []string               `json:"plugins"`
	RetryDays int                    `json:"retryDays"`
	BatchSize int                    `json:"batchSize"`
	Items     []adminArtistCoverItem `json:"items"`
}

type adminAlbumCoverStatus struct {
	Total     int                   `json:"total"`
	WithCover int                   `json:"withCover"`
	Missing   int                   `json:"missing"`
	Pending   int                   `json:"pending"`
	Failed    int                   `json:"failed"`
	Available bool                  `json:"available"`
	Sources   []string              `json:"sources"`
	BatchSize int                   `json:"batchSize"`
	Items     []adminAlbumCoverItem `json:"items"`
}

type adminCoverStatusResponse struct {
	Artist adminArtistCoverStatus `json:"artist"`
	Album  adminAlbumCoverStatus  `json:"album"`
}

func (s *Server) coverStatus(ctx context.Context) (adminCoverStatusResponse, error) {
	const retryDays = 7
	retryBefore := time.Now().Add(-retryDays * 24 * time.Hour).UTC()
	var out adminCoverStatusResponse
	out.Artist.Items = []adminArtistCoverItem{}
	out.Album.Items = []adminAlbumCoverItem{}
	out.Artist.RetryDays = retryDays
	out.Artist.BatchSize = 20
	out.Album.BatchSize = 20

	artistRows, err := s.store.ArtistCoverRows(ctx)
	if err != nil {
		return out, err
	}
	for _, row := range artistRows {
		out.Artist.Total++
		if strings.TrimSpace(row.CoverArtID) != "" {
			out.Artist.WithCover++
			continue
		}
		out.Artist.Missing++
		status := "ready"
		item := adminArtistCoverItem{
			ID: row.ID, Name: row.Name, Cover: s.coverRef(row.CoverArtID),
			SongCount: row.SongCount, AlbumCount: row.AlbumCount,
			LastAttempt: row.LastAttempt,
		}
		if row.PendingCount > 0 {
			status = "pending"
		} else if row.LastAttempt != "" {
			if t, err := time.Parse(time.RFC3339, row.LastAttempt); err == nil && t.After(retryBefore) {
				status = "cooldown"
				item.CooldownUntil = t.Add(retryDays * 24 * time.Hour).UTC().Format(time.RFC3339)
			}
		}
		item.Status = status
		switch status {
		case "pending":
			out.Artist.Pending++
		case "cooldown":
			out.Artist.Cooldown++
		default:
			out.Artist.Ready++
		}
		out.Artist.Items = append(out.Artist.Items, item)
	}
	if s.online != nil {
		plugins := s.online.ArtistAvatarPluginLabels()
		out.Artist.Plugins = plugins
		out.Artist.Available = len(plugins) > 0
	}
	if out.Artist.Plugins == nil {
		out.Artist.Plugins = []string{}
	}

	albumRows, err := s.store.AlbumCoverRows(ctx)
	if err != nil {
		return out, err
	}
	totalAlbums, err := s.store.AlbumCount(ctx)
	if err != nil {
		return out, err
	}
	out.Album.Total = totalAlbums
	for _, row := range albumRows {
		status := "placeholder"
		if row.CoverKind == "placeholder-miss" {
			status = "failed"
			out.Album.Failed++
		} else {
			out.Album.Missing++
			if row.PendingCount > 0 {
				status = "pending"
				out.Album.Pending++
			}
		}
		out.Album.Items = append(out.Album.Items, adminAlbumCoverItem{
			ID: row.ID, Name: row.Name, Artist: row.Artist,
			Cover: s.coverRef(row.CoverArtID), SongCount: row.SongCount,
			Year: row.Year, Status: status,
		})
	}
	out.Album.WithCover = totalAlbums - out.Album.Missing - out.Album.Failed
	if out.Album.WithCover < 0 {
		out.Album.WithCover = 0
	}
	if s.online != nil {
		sources := s.online.MetadataSources(ctx)
		for _, src := range sources {
			if src.Enabled {
				label := strings.TrimSpace(src.Label)
				if label == "" {
					label = src.ID
				}
				out.Album.Sources = append(out.Album.Sources, label)
			}
		}
		out.Album.Available = len(out.Album.Sources) > 0
	}
	if out.Album.Sources == nil {
		out.Album.Sources = []string{}
	}
	return out, nil
}

func (s *Server) handleCoverStatus(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		status, err := s.coverStatus(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取封面补全状态"})
			return
		}
		writeJSON(w, http.StatusOK, status)
	case http.MethodPost:
		if s.online == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "online service unavailable"})
			return
		}
		var body struct {
			Target        string `json:"target"`
			RetryCooldown bool   `json:"retryCooldown"`
		}
		if err := jsonDecode(w, r, 4096, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		target := strings.ToLower(strings.TrimSpace(body.Target))
		if target == "" {
			target = "all"
		}
		if target != "artists" && target != "albums" && target != "all" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid target"})
			return
		}
		cleared, reset, err := int64(0), int64(0), error(nil)
		if body.RetryCooldown && (target == "artists" || target == "all") {
			cleared, err = s.store.ClearAllArtistCoverAttempts(r.Context())
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法清除歌手头像冷却"})
				return
			}
		}
		if body.RetryCooldown && (target == "albums" || target == "all") {
			reset, err = s.store.ResetAlbumCoverMisses(r.Context())
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法重置专辑封面失败状态"})
				return
			}
		}
		if target == "artists" || target == "all" {
			s.online.NotifyArtistCovers()
		}
		if target == "albums" || target == "all" {
			s.online.NotifyAlbumCovers()
		}
		status, err := s.coverStatus(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取封面补全状态"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": status, "clearedAttempts": cleared, "resetMisses": reset,
		})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
	}
}

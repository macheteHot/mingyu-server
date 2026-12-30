package web

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/spectrogram"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type songIssueReplaceResult struct {
	Song               browseSong `json:"song"`
	ClearedTranscode   int        `json:"clearedTranscode"`
	ClearedPlayback    bool       `json:"clearedPlayback"`
	ClearedEvents      int64      `json:"clearedEvents"`
	ClearedAnnotations int64      `json:"clearedAnnotations"`
	LyricsReset        bool       `json:"lyricsReset"`
}

// handleSongIssues lists client-reported song errors for the admin queue or
// dismisses/resolves one issue.
func (s *Server) handleSongIssues(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		if status == "" {
			status = store.SongIssueOpen
		}
		if status == "all" {
			status = ""
		}
		items, err := s.store.ListSongIssues(r.Context(), status, queryInt(r, "limit", 100))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取错误歌曲上报"})
			return
		}
		if items == nil {
			items = []store.SongIssue{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
	case http.MethodPost:
		var body struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := jsonDecode(w, r, 4096, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求"})
			return
		}
		id := strings.TrimSpace(body.ID)
		status := strings.TrimSpace(body.Status)
		if id == "" || (status != store.SongIssueDismissed && status != store.SongIssueResolved) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的处理状态"})
			return
		}
		if err := s.store.SetSongIssueStatus(r.Context(), id, status); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到该上报"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法更新上报状态"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
	}
}

// handleSongIssueReplace replaces the audio file of a reported song while
// keeping its metadata, track ID, playlists and favorites. Listening history
// is cleared for every user, lyrics are reset and re-matched, and open issues
// for the track are resolved.
func (s *Server) handleSongIssueReplace(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	ctx := r.Context()
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少歌曲 ID"})
		return
	}
	track, err := s.store.Track(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到这首歌"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取歌曲"})
		return
	}
	if strings.TrimSpace(track.FilePath) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲没有本地文件"})
		return
	}
	if s.scanner == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "扫描服务不可用"})
		return
	}
	rootAbs, err := filepath.Abs(s.libraryPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取曲库路径"})
		return
	}
	oldAbs, err := lowBitrateLibraryPath(rootAbs, track.FilePath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲路径无效"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(oldAbs), 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法创建曲库目录"})
		return
	}
	tempPath, ext, contentType, status, message := receiveAudioUpload(w, r, filepath.Dir(oldAbs))
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": message})
		return
	}
	defer func() { _ = os.Remove(tempPath) }()
	if err := s.scanner.ValidateAudioFile(ctx, tempPath); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "音频文件无法解析或已损坏"})
		return
	}
	if !s.scanner.BeginMove() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "扫描或整理进行中，请稍后再替换"})
		return
	}
	defer s.scanner.EndMove()

	track, err = s.store.Track(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到这首歌"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取歌曲"})
		return
	}
	extNoDot := strings.TrimPrefix(ext, ".")
	oldExt := filepath.Ext(track.FilePath)
	newRel := track.FilePath
	if !strings.EqualFold(strings.TrimPrefix(oldExt, "."), extNoDot) {
		newRel = strings.TrimSuffix(track.FilePath, oldExt) + ext
	}
	newRel = nextAvailableTrackRel(ctx, s.store, rootAbs, track.LibraryID, track.FilePath, newRel)
	newAbs, err := lowBitrateLibraryPath(rootAbs, newRel)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "目标路径无效"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(newAbs), 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法创建曲库目录"})
		return
	}
	backup, err := replaceLibraryAudio(tempPath, oldAbs, newAbs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法写入音频文件"})
		return
	}
	updated, err := s.scanner.ReplaceTrackFile(ctx,
		store.Library{ID: track.LibraryID, RootPath: rootAbs}, *track,
		newAbs, newRel, extNoDot, contentType)
	if err != nil {
		_ = os.Remove(newAbs)
		if backup != "" {
			_ = os.Rename(backup, oldAbs)
		}
		s.log.Warn("replace error song file failed", "id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法重建歌曲信息"})
		return
	}
	if backup != "" {
		_ = os.Remove(backup)
	}
	spectrogram.RemoveTrack(s.cfg.AppDataPath(), track.ID)
	cleared := 0
	if s.transcoder != nil {
		if n, err := s.transcoder.RemoveTrackCache(track.ID); err != nil {
			s.log.Warn("clear transcode cache after replace", "id", track.ID, "err", err)
		} else {
			cleared = n
		}
	}
	clearedPlayback := false
	if s.online != nil && track.OriginType != "" && track.OriginID != "" {
		clearedPlayback = s.online.PurgePlaybackCache(track.OriginType, track.OriginID)
	}
	// A reported song has wrong audio for the current metadata, so old lyrics
	// and their authority cannot be trusted: clear everything and match fresh.
	lyricsReset := false
	if s.lyrics != nil {
		if err := s.store.InvalidateLyricWorkflowForReplace(ctx, track.ID); err != nil {
			s.log.Warn("invalidate lyric workflow after replace", "id", track.ID, "err", err)
		} else if err := s.lyrics.Clear(ctx, track.ID); err != nil {
			s.log.Warn("clear lyrics after replace", "id", track.ID, "err", err)
		} else if err := s.lyrics.Enqueue(ctx, track.ID); err != nil {
			s.log.Warn("requeue lyrics after replace", "id", track.ID, "err", err)
		} else {
			lyricsReset = true
		}
	}
	clearedEvents, clearedAnnotations, err := s.store.ResetTrackListeningHistory(ctx, track.ID)
	if err != nil {
		s.log.Warn("clear listening history after replace", "id", track.ID, "err", err)
	}
	_ = s.store.ResolveTrackSongIssues(ctx, track.ID, store.SongIssueResolved)
	s.log.Info("error song audio replaced", "id", track.ID,
		"clearedEvents", clearedEvents, "clearedAnnotations", clearedAnnotations, "lyricsReset", lyricsReset)
	writeJSON(w, http.StatusOK, songIssueReplaceResult{
		Song:               s.browseSong(updated),
		ClearedTranscode:   cleared,
		ClearedPlayback:    clearedPlayback,
		ClearedEvents:      clearedEvents,
		ClearedAnnotations: clearedAnnotations,
		LyricsReset:        lyricsReset,
	})
}

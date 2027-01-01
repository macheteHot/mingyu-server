package web

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/spectrogram"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	lowBitrateSettingKey  = "library.low_bitrate_kbps"
	lowBitrateDefaultKbps = 320
	lowBitrateMinKbps     = 64
	lowBitrateMaxKbps     = 1024
	maxAudioUploadBytes   = 1 << 30 // 1 GiB per replacement file
)

type lowBitrateSong struct {
	browseSong
	Codec      string `json:"codec"`
	BitDepth   int    `json:"bitDepth"`
	SampleRate int    `json:"sampleRate"`
	Channels   int    `json:"channels"`
	FilePath   string `json:"filePath"`
}

type lowBitrateList struct {
	Threshold int              `json:"threshold"`
	Songs     []lowBitrateSong `json:"songs"`
	Total     int              `json:"total"`
	Page      int              `json:"page"`
	PerPage   int              `json:"perPage"`
}

type lowBitrateReplaceResult struct {
	Song             lowBitrateSong `json:"song"`
	OldBitRate       int            `json:"oldBitRate"`
	Threshold        int            `json:"threshold"`
	ClearedTranscode int            `json:"clearedTranscode"`
	ClearedPlayback  bool           `json:"clearedPlayback"`
	LyricsRebuilt    bool           `json:"lyricsRebuilt"`
}

type lowBitrateMergeResult struct {
	Song             lowBitrateSong `json:"song"`
	OldTrackID       string         `json:"oldTrackId"`
	OldBitRate       int            `json:"oldBitRate"`
	Threshold        int            `json:"threshold"`
	ClearedTranscode int            `json:"clearedTranscode"`
	ClearedPlayback  bool           `json:"clearedPlayback"`
	LyricsQueued     bool           `json:"lyricsQueued"`
}

func (s *Server) lowBitrateThreshold(ctx context.Context) int {
	raw, ok, err := s.store.Setting(ctx, lowBitrateSettingKey)
	if err != nil || !ok {
		return lowBitrateDefaultKbps
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < lowBitrateMinKbps || n > lowBitrateMaxKbps {
		return lowBitrateDefaultKbps
	}
	return n
}

func (s *Server) lowBitrateSong(t store.Track) lowBitrateSong {
	return lowBitrateSong{
		browseSong: s.browseSong(t),
		Codec:      t.Codec,
		BitDepth:   t.BitDepth,
		SampleRate: t.SampleRate,
		Channels:   t.Channels,
		FilePath:   t.FilePath,
	}
}

// handleLowBitrate lists lossy tracks below the configured bitrate threshold.
func (s *Server) handleLowBitrate(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	threshold := s.lowBitrateThreshold(ctx)
	page := queryInt(r, "page", 1)
	perPage := queryInt(r, "perPage", 30)
	if perPage > 200 {
		perPage = 200
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	tracks, total, err := s.store.LowBitrateTracks(ctx, threshold, query, perPage, (page-1)*perPage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取低码率歌曲"})
		return
	}
	out := lowBitrateList{
		Threshold: threshold,
		Songs:     make([]lowBitrateSong, 0, len(tracks)),
		Total:     total,
		Page:      page,
		PerPage:   perPage,
	}
	for _, t := range tracks {
		out.Songs = append(out.Songs, s.lowBitrateSong(t))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleLowBitrateExport streams the filtered low-bitrate list as UTF-8 CSV
// with a BOM so spreadsheet apps open Chinese titles without mojibake.
func (s *Server) handleLowBitrateExport(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	ctx := r.Context()
	tracks, err := s.store.LowBitrateTracksExport(ctx, s.lowBitrateThreshold(ctx), strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法导出低码率歌曲"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="low-bitrate-%s.csv"`, time.Now().Format("20060102-150405")))
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "title", "artist", "album"})
	for _, t := range tracks {
		_ = cw.Write([]string{t.ID, t.Title, t.ArtistName, t.AlbumName})
	}
	cw.Flush()
}

// handleLowBitrateSettings reads or saves the low-bitrate threshold.
func (s *Server) handleLowBitrateSettings(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]int{"threshold": s.lowBitrateThreshold(r.Context())})
	case http.MethodPut, http.MethodPost:
		var body struct {
			Threshold int `json:"threshold"`
		}
		if err := jsonDecode(w, r, 4096, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求"})
			return
		}
		if body.Threshold < lowBitrateMinKbps || body.Threshold > lowBitrateMaxKbps {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": fmt.Sprintf("阈值需在 %d–%d kbps 之间", lowBitrateMinKbps, lowBitrateMaxKbps),
			})
			return
		}
		if err := s.store.SetSetting(r.Context(), lowBitrateSettingKey, strconv.Itoa(body.Threshold)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法保存低码率阈值"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"threshold": body.Threshold})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or PUT required"})
	}
}

// handleLowBitrateReplace replaces one track's audio file with an uploaded
// higher-quality file. The track ID is kept so playlists, favorites and play
// history stay attached; file properties and metadata are rebuilt from the new
// file and derived caches are cleared.
func (s *Server) handleLowBitrateReplace(w http.ResponseWriter, r *http.Request) {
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
	track, err := s.store.VisibleTrack(ctx, id)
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

	// Re-read after taking the library lock: the organizer may have moved the
	// file while the upload was still streaming in.
	track, err = s.store.VisibleTrack(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到这首歌"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取歌曲"})
		return
	}
	oldAbs, err = lowBitrateLibraryPath(rootAbs, track.FilePath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲路径无效"})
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
		s.log.Warn("replace track file failed", "id", id, "err", err)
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
	lyricsRebuilt := false
	if s.lyrics != nil {
		rebuilt, err := s.lyrics.RebuildAfterReplace(ctx, track.ID)
		if err != nil {
			s.log.Warn("rebuild lyrics after replace", "id", track.ID, "err", err)
		} else {
			lyricsRebuilt = rebuilt
		}
	}

	s.log.Info("track file replaced", "id", track.ID, "oldBitRate", track.BitRate,
		"newBitRate", updated.BitRate, "oldSuffix", track.Suffix, "newSuffix", updated.Suffix,
		"clearedTranscode", cleared, "clearedPlayback", clearedPlayback, "lyricsRebuilt", lyricsRebuilt)
	writeJSON(w, http.StatusOK, lowBitrateReplaceResult{
		Song:             s.lowBitrateSong(updated),
		OldBitRate:       track.BitRate,
		Threshold:        s.lowBitrateThreshold(ctx),
		ClearedTranscode: cleared,
		ClearedPlayback:  clearedPlayback,
		LyricsRebuilt:    lyricsRebuilt,
	})
}

// handleLowBitrateReplaceFromLibrary replaces one low-bitrate track with an
// existing library track. The selected track keeps its ID, file and metadata;
// the old low-bitrate track is removed after all user records (playlists,
// favorites, history, queues, ratings and issues) are merged onto the selected
// track. Lyrics are not copied because the replacement audio may not match the
// old timing; the selected track keeps its own lyrics or is queued for fresh
// matching when it has none.
func (s *Server) handleLowBitrateReplaceFromLibrary(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		SourceID string `json:"sourceId"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求"})
		return
	}
	sourceID := strings.TrimSpace(body.SourceID)
	if sourceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择库内的替换曲目"})
		return
	}
	if sourceID == id {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不能选择同一首歌曲替换"})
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
	oldTrack, err := s.store.VisibleTrack(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到这首歌"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取歌曲"})
		return
	}
	sourceTrack, err := s.store.VisibleTrack(ctx, sourceID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到选中的替换曲目"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取选中的替换曲目"})
		return
	}
	if strings.TrimSpace(oldTrack.FilePath) == "" || strings.TrimSpace(sourceTrack.FilePath) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲没有本地文件"})
		return
	}
	oldAbs, err := lowBitrateLibraryPath(rootAbs, oldTrack.FilePath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲路径无效"})
		return
	}
	sourceAbs, err := lowBitrateLibraryPath(rootAbs, sourceTrack.FilePath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "选中的曲目路径无效"})
		return
	}
	if _, err := os.Stat(sourceAbs); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "选中的曲目文件不存在"})
		return
	}

	if !s.scanner.BeginMove() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "扫描或整理进行中，请稍后再替换"})
		return
	}
	defer s.scanner.EndMove()

	// Re-read after taking the library lock: the organizer may have moved the
	// files while the request was waiting.
	oldTrack, err = s.store.VisibleTrack(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到这首歌"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取歌曲"})
		return
	}
	sourceTrack, err = s.store.VisibleTrack(ctx, sourceID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "找不到选中的替换曲目"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取选中的替换曲目"})
		return
	}
	if strings.TrimSpace(oldTrack.FilePath) == "" || strings.TrimSpace(sourceTrack.FilePath) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "歌曲没有本地文件"})
		return
	}
	sourceAbs, err = lowBitrateLibraryPath(rootAbs, sourceTrack.FilePath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "选中的曲目路径无效"})
		return
	}
	if _, err := os.Stat(sourceAbs); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "选中的曲目文件不存在"})
		return
	}

	if err := s.store.MergeTrackInto(ctx, oldTrack.ID, sourceTrack.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "歌曲不存在"})
			return
		}
		s.log.Warn("merge library track failed", "old", oldTrack.ID, "into", sourceTrack.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法合并歌曲记录"})
		return
	}

	if err := s.removeLibraryFile(oldTrack.FilePath); err != nil {
		s.log.Warn("delete replaced low-bitrate file", "id", oldTrack.ID, "file", oldTrack.FilePath, "err", err)
	} else if dir := filepath.Dir(oldAbs); dir != rootAbs {
		_ = os.Remove(dir) // only removes the album folder when it became empty
	}
	if err := s.store.RefreshAlbumStats(ctx); err != nil {
		s.log.Warn("refresh album stats after merge", "old", oldTrack.ID, "into", sourceTrack.ID, "err", err)
	}

	spectrogram.RemoveTrack(s.cfg.AppDataPath(), oldTrack.ID)
	cleared := 0
	if s.transcoder != nil {
		if n, err := s.transcoder.RemoveTrackCache(oldTrack.ID); err != nil {
			s.log.Warn("clear transcode cache after merge", "id", oldTrack.ID, "err", err)
		} else {
			cleared = n
		}
	}
	clearedPlayback := false
	if s.online != nil && oldTrack.OriginType != "" && oldTrack.OriginID != "" {
		clearedPlayback = s.online.PurgePlaybackCache(oldTrack.OriginType, oldTrack.OriginID)
	}

	lyricsQueued := false
	if s.lyrics != nil {
		stored, err := s.store.Lyric(ctx, sourceTrack.ID)
		if err != nil {
			s.log.Warn("read selected track lyric after merge", "id", sourceTrack.ID, "err", err)
		} else if stored == nil || strings.TrimSpace(stored.Content) == "" {
			if err := s.lyrics.Enqueue(ctx, sourceTrack.ID); err != nil {
				s.log.Warn("queue lyric match after merge", "id", sourceTrack.ID, "err", err)
			} else {
				lyricsQueued = true
			}
		}
	}

	updated, err := s.store.VisibleTrack(ctx, sourceTrack.ID)
	if err != nil {
		s.log.Warn("reload merged track", "id", sourceTrack.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取替换后的歌曲"})
		return
	}
	s.log.Info("low-bitrate track merged into library track",
		"old", oldTrack.ID, "into", sourceTrack.ID, "oldBitRate", oldTrack.BitRate,
		"newBitRate", updated.BitRate, "clearedTranscode", cleared,
		"clearedPlayback", clearedPlayback, "lyricsQueued", lyricsQueued)
	writeJSON(w, http.StatusOK, lowBitrateMergeResult{
		Song:             s.lowBitrateSong(*updated),
		OldTrackID:       oldTrack.ID,
		OldBitRate:       oldTrack.BitRate,
		Threshold:        s.lowBitrateThreshold(ctx),
		ClearedTranscode: cleared,
		ClearedPlayback:  clearedPlayback,
		LyricsQueued:     lyricsQueued,
	})
}

// handleAudioQualityStatus reports read-only progress of the background audio
// quality detection queue. There are intentionally no manual management actions.
func (s *Server) handleAudioQualityStatus(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	st, err := s.store.AudioQualityQueueStatus(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取音频质检进度"})
		return
	}
	enabled, err := s.store.AudioQualityEnabled(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取音频质检设置"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, struct {
		store.AudioQualityQueueStatus
		Enabled bool `json:"enabled"`
	}{AudioQualityQueueStatus: st, Enabled: enabled})
}

// handleAudioQualitySettings toggles the background quality queue from the
// Web admin UI. There are no other manual queue-management actions.
func (s *Server) handleAudioQualitySettings(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		enabled, err := s.store.AudioQualityEnabled(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取音频质检设置"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
	case http.MethodPut, http.MethodPost:
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := jsonDecode(w, r, 4096, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求"})
			return
		}
		if err := s.store.SetAudioQualityEnabled(r.Context(), body.Enabled); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法保存音频质检设置"})
			return
		}
		if s.quality != nil {
			s.quality.NotifyEnabledChanged()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": body.Enabled})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or PUT required"})
	}
}

func lowBitrateLibraryPath(rootAbs, rel string) (string, error) {
	full, err := filepath.Abs(filepath.Join(rootAbs, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	inside, err := filepath.Rel(rootAbs, full)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes the library")
	}
	return full, nil
}

func nextAvailableTrackRel(ctx context.Context, st *store.Store, rootAbs string, libraryID int, oldRel, wanted string) string {
	if wanted == oldRel {
		return wanted
	}
	ext := filepath.Ext(wanted)
	base := strings.TrimSuffix(wanted, ext)
	for i := 1; ; i++ {
		candidate := wanted
		if i > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		abs := filepath.Join(rootAbs, filepath.FromSlash(candidate))
		if _, err := os.Stat(abs); err == nil {
			continue
		}
		if _, err := st.TrackStateByPath(ctx, libraryID, candidate); err == nil {
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return candidate
		}
		return candidate
	}
}

func receiveAudioUpload(w http.ResponseWriter, r *http.Request, dir string) (path, ext, contentType string, status int, message string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAudioUploadBytes+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		return "", "", "", http.StatusBadRequest, "请上传音频文件"
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if isRequestTooLarge(err) {
				return "", "", "", http.StatusRequestEntityTooLarge, "音频文件过大"
			}
			return "", "", "", http.StatusBadRequest, "无法读取上传文件"
		}
		if part.FormName() != "file" || part.FileName() == "" {
			_ = part.Close()
			continue
		}
		ext = strings.ToLower(filepath.Ext(part.FileName()))
		ct, ok := media.AudioContentType(ext)
		if !ok {
			_ = part.Close()
			return "", "", "", http.StatusBadRequest, "不支持的音频格式"
		}
		tmp, err := os.CreateTemp(dir, ".replace-*.tmp")
		if err != nil {
			_ = part.Close()
			return "", "", "", http.StatusInternalServerError, "无法保存上传文件"
		}
		tmpName := tmp.Name()
		n, copyErr := io.Copy(tmp, io.LimitReader(part, maxAudioUploadBytes+1))
		closeErr := tmp.Close()
		_ = part.Close()
		if copyErr != nil {
			_ = os.Remove(tmpName)
			if isRequestTooLarge(copyErr) {
				return "", "", "", http.StatusRequestEntityTooLarge, "音频文件过大"
			}
			return "", "", "", http.StatusBadRequest, "上传失败"
		}
		if n == 0 {
			_ = os.Remove(tmpName)
			return "", "", "", http.StatusBadRequest, "上传文件为空"
		}
		if n > maxAudioUploadBytes {
			_ = os.Remove(tmpName)
			return "", "", "", http.StatusRequestEntityTooLarge, "音频文件过大"
		}
		if closeErr != nil {
			_ = os.Remove(tmpName)
			return "", "", "", http.StatusInternalServerError, "无法保存上传文件"
		}
		_ = os.Chmod(tmpName, 0o644)
		return tmpName, ext, ct, 0, ""
	}
	return "", "", "", http.StatusBadRequest, "缺少音频文件"
}

func isRequestTooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

// replaceLibraryAudio moves temp into newAbs while keeping a backup of oldAbs
// until the database row has been rebuilt successfully.
func replaceLibraryAudio(temp, oldAbs, newAbs string) (backup string, err error) {
	hadOld := false
	if _, statErr := os.Stat(oldAbs); statErr == nil {
		hadOld = true
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	}
	if err := os.MkdirAll(filepath.Dir(newAbs), 0o755); err != nil {
		return "", err
	}
	if hadOld {
		bf, err := os.CreateTemp(filepath.Dir(oldAbs), ".backup-*.tmp")
		if err != nil {
			return "", err
		}
		backup = bf.Name()
		_ = bf.Close()
		if err := os.Remove(backup); err != nil {
			return "", err
		}
		if err := os.Rename(oldAbs, backup); err != nil {
			return "", err
		}
	}
	if err := os.Rename(temp, newAbs); err != nil {
		if backup != "" {
			_ = os.Rename(backup, oldAbs)
		}
		return "", err
	}
	_ = os.Chmod(newAbs, 0o644)
	return backup, nil
}

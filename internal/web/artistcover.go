package web

import (
	"net/http"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

func (s *Server) handleArtistCover(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	id := r.URL.Query().Get("id")
	if !browseCoverRe.MatchString(id) || !strings.HasPrefix(id, "ar-") {
		writeJSON(w, 400, map[string]string{"error": "艺人 ID 无效"})
		return
	}
	if _, err := s.store.Artist(ctx, id); err != nil {
		writeJSON(w, 404, map[string]string{"error": "未找到艺人"})
		return
	}
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "请手动上传艺人头像"})
		return
	}
	dir := libraryfs.CoversDir(s.cfg.AppDataPath())
	r.Body = http.MaxBytesReader(w, r.Body, maxImageBytes)
	if err := r.ParseMultipartForm(maxImageBytes); err != nil {
		writeJSON(w, 400, map[string]string{"error": "头像文件无效"})
		return
	}
	s.portraitWriteMu.Lock()
	defer s.portraitWriteMu.Unlock()
	if status, msg := saveJPEGPart(w, r, "cover", libraryfs.CoverPath(dir, id), "头像"); status != 0 {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	if err := s.store.SetArtistCover(ctx, id); err != nil {
		writeJSON(w, 500, map[string]string{"error": "无法记录艺人头像"})
		return
	}
	_ = s.store.ClearArtistCoverAttempt(ctx, id)
	writeJSON(w, 200, map[string]string{"cover": id})
}

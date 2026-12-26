package web

import (
	"net/http"
	"os"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
)

func (s *Server) avatarDir() string {
	return libraryfs.AvatarsDir(s.cfg.AppDataPath())
}

func (s *Server) avatarPath(userID string) string {
	return libraryfs.AvatarPath(s.avatarDir(), userID)
}

func (s *Server) avatarInfo(userID string) (bool, int64) {
	return libraryfs.AvatarInfo(s.avatarDir(), userID)
}

// handleAvatar serves and replaces the current user's avatar. Every user may
// only touch their own file; the id comes from the authenticated session, not
// from the request.
func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	path := s.avatarPath(user.ID)

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		f, err := os.Open(path)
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
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeContent(w, r, "avatar.jpg", st.ModTime(), f)

	case http.MethodPost:
		if status, msg := saveJPEGPart(w, r, "avatar", path, "头像"); status != 0 {
			writeJSON(w, status, map[string]string{"error": msg})
			return
		}
		_, version := s.avatarInfo(user.ID)
		writeJSON(w, http.StatusOK, map[string]int64{"avatarVersion": version})

	case http.MethodDelete:
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法删除头像"})
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		w.Header().Set("Allow", "GET, HEAD, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

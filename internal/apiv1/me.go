package apiv1

import (
	"net/http"
	"os"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/media"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// profileForUser builds the UserProfile returned by /me and login responses.
func (s *Server) profileForUser(user *store.User) UserProfile {
	hasAvatar, version := libraryfs.AvatarInfo(s.avatarsDir, user.ID)
	var avatarVersion *int64
	if hasAvatar {
		avatarVersion = formatUnixMillisOrEmpty(version)
	}
	return UserProfile{
		ID:                      user.ID,
		Username:                user.Username,
		DisplayName:             user.DisplayName,
		Email:                   user.Email,
		Admin:                   user.IsAdmin,
		HasAvatar:               hasAvatar,
		AvatarVersion:           avatarVersion,
		AIRecommendationEnabled: user.AIRecommendationEnabled,
		CacheSongs:              user.CacheSongs,
	}
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	profile := s.profileForUser(out.user)
	profile.NeedsRebind = out.needsRebind
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, profile)
}

// handleMePreferences updates user-controlled playback preferences. Only
// fields present in the request are changed.
func (s *Server) handleMePreferences(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, CodeBadRequest, "PATCH required", nil)
		return
	}
	var req UpdatePreferencesRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	if req.CacheSongs == nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "cacheSongs is required", nil)
		return
	}
	if err := s.store.SetUserCacheSongs(r.Context(), user.ID, *req.CacheSongs); err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 update preferences", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not update preferences", nil)
		return
	}
	updated, err := s.store.UserByID(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read profile", nil)
		return
	}
	if *req.CacheSongs && s.online != nil {
		// Reading FM queues its newest temporary songs for caching immediately
		// instead of waiting for the next batch refresh.
		_, _ = s.online.FM(r.Context(), user.ID)
	}
	profile := s.profileForUser(updated)
	profile.NeedsRebind = false
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) handleMeAvatar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var userID string
	if q.Get("uid") != "" || q.Get("exp") != "" || q.Get("sig") != "" {
		user, ok := s.VerifySignedMedia(r, "avatar")
		if !ok {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Invalid or expired signed media URL", nil)
			return
		}
		userID = user.ID
	} else {
		user, ok := s.requireUser(w, r)
		if !ok {
			return
		}
		userID = user.ID
	}

	path := libraryfs.AvatarPath(s.avatarsDir, userID)
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, CodeNotFound, "Avatar not found", nil)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, CodeNotFound, "Avatar not found", nil)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", media.FileETag("avatar-"+userID, st))
	_ = media.ServeFileWithModTime(w, r, f, "avatar.jpg", "image/jpeg", st.ModTime())
}

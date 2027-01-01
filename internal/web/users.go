package web

import (
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/libraryfs"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type userJSON struct {
	ID                      string `json:"id"`
	Username                string `json:"username"`
	DisplayName             string `json:"displayName"`
	Email                   string `json:"email"`
	Issuer                  string `json:"issuer"`
	IsAdmin                 bool   `json:"isAdmin"`
	LyricApprovalRequired   bool   `json:"lyricApprovalRequired"`
	AIRecommendationEnabled bool   `json:"aiRecommendationEnabled"`
	CreatedAt               string `json:"createdAt"`
	LastLoginAt             string `json:"lastLoginAt"`
}

type usersJSON struct {
	Users  []userJSON `json:"users"`
	SelfID string     `json:"selfId"`
}

// handleUsers lists accounts and lets administrators provision regular users.
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	self := s.requireAdmin(w, r)
	if self == nil {
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Username string `json:"username"`
		}
		if jsonDecode(w, r, 4096, &body) != nil {
			writeJSON(w, 400, map[string]string{"error": "请求格式无效"})
			return
		}
		name := strings.TrimSpace(body.Username)
		if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsAny(name, "|/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			writeJSON(w, 400, map[string]string{"error": "用户名需为 1–100 个字符，不能包含斜杠、竖线或控制字符"})
			return
		}
		if err := s.store.ProvisionUser(r.Context(), name, ""); err != nil {
			if err == store.ErrUsernameTaken {
				writeJSON(w, 409, map[string]string{"error": "用户名已存在"})
				return
			}
			writeJSON(w, 500, map[string]string{"error": "无法创建用户"})
			return
		}
		s.log.Info("user provisioned", "actor", self.ID, "username", name)
	} else if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		return
	}
	s.writeUsers(w, r, self)
}

// handleUser promotes, demotes or deletes one account.
// PATCH {isAdmin:bool} and DELETE /api/admin/users/<id>.
func (s *Server) handleUser(w http.ResponseWriter, r *http.Request) {
	self := s.requireAdmin(w, r)
	if self == nil {
		return
	}
	id, tail, nested := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/admin/users/"), "/")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing user id"})
		return
	}
	target, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		if err == store.ErrNotFound {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such user"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read user"})
		return
	}

	if nested {
		if tail == "tokens" {
			s.tokensFor(w, r, self, target)
			return
		}
		if tokenID, ok := strings.CutPrefix(tail, "tokens/"); ok && tokenID != "" && !strings.Contains(tokenID, "/") {
			switch r.Method {
			case http.MethodPatch:
				s.renameTokenFor(w, r, self, target, tokenID)
			case http.MethodDelete:
				s.deleteTokenFor(w, r, self, target, tokenID)
			default:
				w.WriteHeader(405)
			}
			return
		}
		w.WriteHeader(404)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var body struct {
			IsAdmin                 *bool `json:"isAdmin"`
			LyricApprovalRequired   *bool `json:"lyricApprovalRequired"`
			AIRecommendationEnabled *bool `json:"aiRecommendationEnabled"`
		}
		if err := jsonDecode(w, r, 16<<10, &body); err != nil || (body.IsAdmin == nil && body.LyricApprovalRequired == nil && body.AIRecommendationEnabled == nil) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "isAdmin, lyricApprovalRequired or aiRecommendationEnabled is required"})
			return
		}
		if body.IsAdmin != nil {
			if target.ID == self.ID {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不能修改自己的管理员状态"})
				return
			}
			if target.IsAdmin && !*body.IsAdmin {
				if n, err := s.store.CountAdmins(r.Context()); err != nil || n <= 1 {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "至少要保留一名管理员"})
					return
				}
			}
			if err := s.store.SetUserAdmin(r.Context(), target.ID, *body.IsAdmin); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update user"})
				return
			}
		}
		if body.LyricApprovalRequired != nil {
			if err := s.store.SetUserLyricApproval(r.Context(), target.ID, *body.LyricApprovalRequired); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update user"})
				return
			}
		}
		if body.AIRecommendationEnabled != nil {
			if err := s.store.SetUserAIRecommendation(r.Context(), target.ID, *body.AIRecommendationEnabled); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot update user"})
				return
			}
			if !*body.AIRecommendationEnabled {
				if err := s.store.ResetFM(r.Context(), target.ID, false); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot reset recommendations"})
					return
				}
			}
		}

	case http.MethodDelete:
		if target.ID == self.ID {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不能删除当前登录用户"})
			return
		}
		if target.IsAdmin {
			if n, err := s.store.CountAdmins(r.Context()); err != nil || n <= 1 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "至少要保留一名管理员"})
				return
			}
		}
		// The playlists and covers disappear with the account; clean the files
		// that the cascade in SQLite cannot reach.
		if playlists, err := s.store.Playlists(r.Context(), target.ID); err == nil {
			covers := libraryfs.CoversDir(s.cfg.AppDataPath())
			for _, p := range playlists {
				if p.OwnerID == target.ID {
					_ = os.Remove(libraryfs.PlaylistCoverPath(covers, p.ID))
				}
			}
		}
		if err := s.store.DeleteUser(r.Context(), target.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot delete user"})
			return
		}
		_ = os.Remove(s.avatarPath(target.ID))

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "PATCH or DELETE required"})
		return
	}

	s.writeUsers(w, r, self)
}

func (s *Server) writeUsers(w http.ResponseWriter, r *http.Request, self *store.User) {
	users, err := s.store.Users(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list users"})
		return
	}
	out := usersJSON{Users: make([]userJSON, 0, len(users)), SelfID: self.ID}
	for _, u := range users {
		out.Users = append(out.Users, userJSON{
			ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email,
			Issuer: u.Issuer, IsAdmin: u.IsAdmin, LyricApprovalRequired: u.LyricApprovalRequired,
			AIRecommendationEnabled: u.AIRecommendationEnabled,
			CreatedAt:               u.CreatedAt, LastLoginAt: u.LastLoginAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

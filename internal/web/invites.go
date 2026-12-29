package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/auth"
)

type inviteCreateRequest struct {
	Purpose        string `json:"purpose"`
	IsAdmin        bool   `json:"isAdmin"`
	MaxUses        int    `json:"maxUses"`
	ExpiresInHours int    `json:"expiresInHours"`
}

type inviteJSON struct {
	ID        string `json:"id"`
	Prefix    string `json:"prefix,omitempty"`
	Purpose   string `json:"purpose"`
	IsAdmin   bool   `json:"isAdmin"`
	ExpiresAt int64  `json:"expiresAt"`
	MaxUses   int    `json:"maxUses"`
	Uses      int    `json:"uses"`
	Revoked   bool   `json:"revoked"`
	CreatedAt string `json:"createdAt"`
	UsedBy    string `json:"usedBy,omitempty"`
	UsedAt    string `json:"usedAt,omitempty"`
}

func (s *Server) inviteBaseURL(r *http.Request) string {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	if base != "" {
		return base
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleInvites(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if s.authn == nil || !s.authn.Enabled() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "built-in auth is disabled"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		list, err := s.authn.ListInvites(r.Context())
		if err != nil {
			s.log.Warn("list invites", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list invites"})
			return
		}
		out := make([]inviteJSON, 0, len(list))
		for _, inv := range list {
			prefix := inv.TokenHash
			if len(prefix) > 8 {
				prefix = prefix[:8]
			}
			usedBy := inv.UsedByName
			if usedBy == "" {
				usedBy = inv.UsedBy
			}
			out = append(out, inviteJSON{
				ID: inv.ID, Prefix: prefix, Purpose: inv.Purpose, IsAdmin: inv.IsAdmin,
				ExpiresAt: inv.ExpiresAt, MaxUses: inv.MaxUses, Uses: inv.Uses,
				Revoked: inv.RevokedAt != "", CreatedAt: inv.CreatedAt,
				UsedBy: usedBy, UsedAt: inv.UsedAt,
			})
		}
		writeJSON(w, http.StatusOK, out)
	case http.MethodPost:
		var body inviteCreateRequest
		if err := jsonDecode(w, r, 4096, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if body.MaxUses < 0 || body.ExpiresInHours < 0 || body.ExpiresInHours > 24*365 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid maxUses or expiresInHours"})
			return
		}
		var expiresAt int64
		if body.ExpiresInHours > 0 {
			expiresAt = time.Now().Add(time.Duration(body.ExpiresInHours) * time.Hour).UnixMilli()
		}
		inv, token, err := s.authn.CreateInvite(r.Context(), admin.ID, body.Purpose, body.IsAdmin,
			body.MaxUses, expiresAt, auth.ClientIP(r.RemoteAddr), r.UserAgent())
		if err != nil {
			s.log.Warn("create invite", "err", err)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot create invite"})
			return
		}
		url := s.inviteBaseURL(r) + "/register#" + token
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": inv.ID, "token": token, "url": url, "purpose": inv.Purpose,
			"isAdmin": inv.IsAdmin, "expiresAt": inv.ExpiresAt,
			"maxUses": inv.MaxUses, "createdAt": inv.CreatedAt,
		})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleInviteRevoke(w http.ResponseWriter, r *http.Request) {
	admin := s.requireAdmin(w, r)
	if admin == nil {
		return
	}
	if s.authn == nil || !s.authn.Enabled() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "built-in auth is disabled"})
		return
	}
	if r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "DELETE required"})
		return
	}
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/admin/invites/"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing invite id"})
		return
	}
	if err := s.authn.RevokeInvite(r.Context(), id, admin.ID, auth.ClientIP(r.RemoteAddr), r.UserAgent()); err != nil {
		s.log.Warn("revoke invite", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot revoke invite"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

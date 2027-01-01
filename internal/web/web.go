// Package web implements the session layer and the JSON
// admin API. It renders no HTML: the SPA in ../web consumes these endpoints.
package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/ai"
	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/authn"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/imagetransform"
	"github.com/macheteHot/mingyu-server/internal/lyric"
	"github.com/macheteHot/mingyu-server/internal/lyricgen"
	"github.com/macheteHot/mingyu-server/internal/online"
	"github.com/macheteHot/mingyu-server/internal/scanner"
	"github.com/macheteHot/mingyu-server/internal/store"
	"github.com/macheteHot/mingyu-server/internal/transcode"
)

const (
	sessionCookie = "oms_session"
	sessionTTL    = 12 * time.Hour
)

type Server struct {
	cfg         config.Config
	store       *store.Store
	auth        *auth.Service
	authn       *authn.Service
	log         *slog.Logger
	secret      []byte
	scanner     *scanner.Scanner
	ai          *ai.Service
	online      *online.Service
	lyrics      *lyric.Service
	lyricGen    lyricGenerator
	quality     audioQualityController
	libraryPath string
	transcoder  *transcode.Service

	organizer organizer

	portraitWriteMu sync.Mutex
}

func New(cfg config.Config, st *store.Store, a *auth.Service, sc *scanner.Scanner, aiSvc *ai.Service, on *online.Service, lyr *lyric.Service, libraryPath string, tr *transcode.Service, log *slog.Logger) (*Server, error) {
	authnSvc, err := authn.New(st, cfg, log)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, store: st, auth: a, authn: authnSvc, log: log, secret: []byte(cfg.SessionSecret),
		scanner: sc, ai: aiSvc, online: on, lyrics: lyr, libraryPath: libraryPath, transcoder: tr}
	return s, nil
}

// SetLyricGenerator wires the high-precision lyric generator after construction.
func (s *Server) SetLyricGenerator(g *lyricgen.Service) {
	s.lyricGen = g
}

// audioQualityController is the quality worker wake-up surface used by the
// admin toggle.
type audioQualityController interface {
	NotifyEnabledChanged()
	Notify()
}

// SetAudioQuality wires the background audio quality service so admin settings
// take effect immediately.
func (s *Server) SetAudioQuality(q audioQualityController) {
	s.quality = q
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	imagetransform.MiddlewareWithCacheLimit(
		http.HandlerFunc(s.serveHTTP),
		imagetransform.CacheDir(s.cfg.AppDataPath()),
		s.cfg.ImageCacheMaxBytes(),
	).ServeHTTP(w, r)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if s.requiresSameOrigin(r) && !s.sameOriginRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site request rejected"})
		return
	}
	switch {
	case r.URL.Path == "/api/admin/player/heartbeat":
		s.handleHeartbeat(w, r)
	case r.URL.Path == "/logout":
		s.handleLogout(w, r)
	case r.URL.Path == "/api/admin/me":
		s.handleMe(w, r)
	case r.URL.Path == "/api/admin/me/avatar":
		s.handleAvatar(w, r)
	case r.URL.Path == "/api/admin/login":
		s.handleDevLogin(w, r)
	case r.URL.Path == "/api/admin/logout":
		s.handleLogoutAPI(w, r)
	case r.URL.Path == "/api/admin/users":
		s.handleUsers(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/admin/users/"):
		s.handleUser(w, r)
	case r.URL.Path == "/api/admin/invites":
		s.handleInvites(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/admin/invites/"):
		s.handleInviteRevoke(w, r)
	case r.URL.Path == "/api/admin/tokens":
		s.handleTokens(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/admin/tokens/"):
		s.handleTokenItem(w, r)
	case r.URL.Path == "/api/admin/plugins":
		s.handlePlugins(w, r)
	case r.URL.Path == "/api/admin/plugins/refresh":
		s.handlePluginsRefresh(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/admin/plugins/"):
		s.handlePlugin(w, r)
	case strings.HasPrefix(r.URL.Path, "/plugins/"):
		s.handlePluginUI(w, r)
	case r.URL.Path == "/api/admin/sources":
		s.handleSources(w, r)
	case r.URL.Path == "/api/admin/library":
		s.handleLibrary(w, r)
	case r.URL.Path == "/api/admin/library/events":
		s.handleLibraryEvents(w, r)
	case r.URL.Path == "/api/admin/library/track":
		s.handleLibraryTrack(w, r)
	case r.URL.Path == "/api/admin/library/low-bitrate":
		s.handleLowBitrate(w, r)
	case r.URL.Path == "/api/admin/library/low-bitrate/settings":
		s.handleLowBitrateSettings(w, r)
	case r.URL.Path == "/api/admin/library/low-bitrate/replace":
		s.handleLowBitrateReplace(w, r)
	case r.URL.Path == "/api/admin/library/low-bitrate/replace-from-library":
		s.handleLowBitrateReplaceFromLibrary(w, r)
	case r.URL.Path == "/api/admin/library/low-bitrate/export":
		s.handleLowBitrateExport(w, r)
	case r.URL.Path == "/api/admin/library/song-issues":
		s.handleSongIssues(w, r)
	case r.URL.Path == "/api/admin/library/song-issues/replace":
		s.handleSongIssueReplace(w, r)
	case r.URL.Path == "/api/admin/library/quality/status":
		s.handleAudioQualityStatus(w, r)
	case r.URL.Path == "/api/admin/library/quality/settings":
		s.handleAudioQualitySettings(w, r)
	case r.URL.Path == "/api/admin/library/browse":
		s.handleLibraryBrowse(w, r)
	case r.URL.Path == "/api/admin/library/cover":
		s.handleLibraryCover(w, r)
	case r.URL.Path == "/api/admin/library/covers":
		s.handleLibraryCovers(w, r)
	case r.URL.Path == "/api/admin/library/album":
		s.handleAlbumInfo(w, r)
	case r.URL.Path == "/api/admin/library/album/merge":
		s.handleAlbumMerge(w, r)
	case r.URL.Path == "/api/admin/library/album/cover/search":
		s.handleAlbumCoverSearch(w, r)
	case r.URL.Path == "/api/admin/library/album/cover/candidate":
		s.handleAlbumCoverCandidate(w, r)
	case r.URL.Path == "/api/admin/library/album/cover/apply":
		s.handleAlbumCoverApply(w, r)
	case r.URL.Path == "/api/admin/library/album/cover":
		s.handleAlbumCover(w, r)
	case r.URL.Path == "/api/admin/library/artist/avatar/search":
		s.handleArtistAvatarSearch(w, r)
	case r.URL.Path == "/api/admin/library/artist/avatar/candidate":
		s.handleArtistAvatarCandidate(w, r)
	case r.URL.Path == "/api/admin/library/artist/avatar":
		s.handleArtistAvatarApply(w, r)
	case r.URL.Path == "/api/admin/library/artist/cover":
		s.handleArtistCover(w, r)
	case r.URL.Path == "/api/admin/library/organize":
		s.handleLibraryOrganize(w, r)
	case r.URL.Path == "/api/admin/fm":
		s.handleFM(w, r)
	case r.URL.Path == "/api/admin/playlists":
		s.handlePlaylists(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/admin/playlists/"):
		s.handlePlaylist(w, r)
	case r.URL.Path == "/api/admin/ai":
		s.handleAI(w, r)
	case r.URL.Path == "/api/admin/ai/test":
		s.handleAITest(w, r)
	case r.URL.Path == "/api/admin/ai/models":
		s.handleAIModels(w, r)
	case r.URL.Path == "/api/admin/ai/clean":
		s.handleClean(w, r)
	case r.URL.Path == "/api/admin/ai/clean/settings":
		s.handleCleanSettings(w, r)
	case r.URL.Path == "/api/admin/ai/clean/sources":
		s.handleCleanSources(w, r)
	case r.URL.Path == "/api/admin/ai/clean/tracks":
		s.handleCleanTracks(w, r)
	case r.URL.Path == "/api/admin/ai/clean/ingest":
		s.handleCleanIngest(w, r)
	case r.URL.Path == "/api/admin/ai/clean/track":
		s.handleCleanTrack(w, r)
	case r.URL.Path == "/api/admin/ai/clean/track/preview":
		s.handleCleanTrackPreview(w, r)
	case r.URL.Path == "/api/admin/ai/clean/cover":
		s.handleCleanCover(w, r)
	case r.URL.Path == "/api/admin/ai/clean/cover-status":
		s.handleCoverStatus(w, r)
	case r.URL.Path == "/api/admin/lyrics/model/models":
		s.handleLyricModelList(w, r)
	case r.URL.Path == "/api/admin/lyrics/model":
		s.handleLyricModel(w, r)
	case r.URL.Path == "/api/admin/lyrics/queue":
		s.handleLyricQueue(w, r)
	case r.URL.Path == "/api/admin/lyrics/queue/approve":
		s.handleLyricQueueDecision(w, r, true)
	case r.URL.Path == "/api/admin/lyrics/queue/reject":
		s.handleLyricQueueDecision(w, r, false)
	case r.URL.Path == "/api/admin/lyrics/queue/delete":
		s.handleLyricQueueDelete(w, r)
	case r.URL.Path == "/api/admin/lyrics/queue/force":
		s.handleLyricQueueForce(w, r)
	case r.URL.Path == "/api/admin/lyrics/translation-queue":
		s.handleLyricTranslationQueue(w, r)
	case r.URL.Path == "/api/admin/lyrics/translation-queue/approve":
		s.handleLyricTranslationQueueDecision(w, r, true)
	case r.URL.Path == "/api/admin/lyrics/translation-queue/reject":
		s.handleLyricTranslationQueueDecision(w, r, false)
	case r.URL.Path == "/api/admin/lyrics/translation-queue/delete":
		s.handleLyricTranslationQueueDelete(w, r)
	case r.URL.Path == "/api/admin/lyrics/translation-queue/force":
		s.handleLyricTranslationQueueForce(w, r)
	case r.URL.Path == "/api/admin/lyrics/instrumental":
		s.handleLyricInstrumental(w, r)
	case r.URL.Path == "/api/admin/lyrics/issues":
		s.handleLyricIssues(w, r)
	case r.URL.Path == "/api/admin/lyrics/issues/resolve":
		s.handleLyricIssueResolve(w, r)
	case r.URL.Path == "/api/admin/lyrics/history":
		s.handleLyricHistory(w, r)
	case r.URL.Path == "/api/admin/lyrics/history/restore":
		s.handleLyricHistoryRestore(w, r)
	case r.URL.Path == "/api/admin/lyrics/upload":
		s.handleLyricUpload(w, r)
	case r.URL.Path == "/api/admin/lyrics/matches":
		s.handleLyricMatches(w, r)
	case r.URL.Path == "/api/admin/lyrics":
		s.handleLyrics(w, r)
	case r.URL.Path == "/api/admin/lyrics/search":
		s.handleLyricSearch(w, r)
	case r.URL.Path == "/api/admin/lyrics/parse":
		s.handleLyricParse(w, r)
	case r.URL.Path == "/api/admin/lyrics/track":
		s.handleLyricTrack(w, r)
	case r.URL.Path == "/api/admin/lyrics/backfill":
		s.handleLyricBackfill(w, r)
	case r.URL.Path == "/api/admin/lyrics/synced":
		s.handleLyricSynced(w, r)
	case r.URL.Path == "/api/admin/lyrics/events":
		s.handleLyricEvents(w, r)
	case r.URL.Path == "/api/admin/lyrics/settings":
		s.handleLyricSettings(w, r)
	case r.URL.Path == "/api/admin/download":
		s.handleDownload(w, r)
	case r.URL.Path == "/api/admin/player/music":
		s.handleMusic(w, r)
	case r.URL.Path == "/api/admin/player/search":
		s.handlePlayerSearch(w, r)
	case r.URL.Path == "/api/admin/player/queue":
		s.handlePlayerQueue(w, r)
	case r.URL.Path == "/api/admin/player/played":
		s.handlePlayerPlayed(w, r)
	case r.URL.Path == "/api/admin/player/stream":
		s.handlePlayerStream(w, r)
	case r.URL.Path == "/api/admin/player/lyrics":
		s.handlePlayerLyrics(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such endpoint"})
	}
}

// ---------------------------------------------------------------------------
// session
// ---------------------------------------------------------------------------

func (s *Server) sign(v string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(v))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) setSession(w http.ResponseWriter, username string) {
	payload := fmt.Sprintf("%s|%d", username, time.Now().Add(sessionTTL).Unix())
	value := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + s.sign(payload)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(s.cfg.BaseURL, "https://"),
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) *store.User {
	if s.authn != nil && s.authn.Enabled() {
		u, sess, err := s.authn.AuthenticateRequestWithWriter(r.Context(), r, w)
		if err != nil || u == nil || (sess != nil && sess.NeedsRebind) {
			return nil
		}
		return u
	}
	if len(s.secret) == 0 {
		return nil
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	enc, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil || !hmac.Equal([]byte(sig), []byte(s.sign(string(payload)))) {
		return nil
	}
	username, expStr, ok := strings.Cut(string(payload), "|")
	if !ok {
		return nil
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return nil
	}
	u, err := s.store.UserByUsername(r.Context(), username)
	if err != nil {
		return nil
	}
	if s.cfg.IsDemoAuth() && u.IsAdmin {
		return nil
	}
	return u
}

// ---------------------------------------------------------------------------
// admin API
// ---------------------------------------------------------------------------

type meResponse struct {
	Username      string `json:"username"`
	IsAdmin       bool   `json:"isAdmin"`
	DevMode       bool   `json:"devMode"`
	Builtin       bool   `json:"builtin"`
	HasAvatar     bool   `json:"hasAvatar"`
	AvatarVersion int64  `json:"avatarVersion"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":   "unauthenticated",
			"devMode": s.cfg.EffectiveAuthMode() == "dev",
			"builtin": s.cfg.EffectiveAuthMode() == "builtin",
			"demo":    s.cfg.IsDemoAuth(),
		})
		return
	}
	hasAvatar, avatarVersion := s.avatarInfo(user.ID)
	writeJSON(w, http.StatusOK, meResponse{
		Username:      user.Username,
		IsAdmin:       user.IsAdmin,
		DevMode:       s.cfg.EffectiveAuthMode() == "dev",
		Builtin:       s.cfg.EffectiveAuthMode() == "builtin",
		HasAvatar:     hasAvatar,
		AvatarVersion: avatarVersion,
	})
}

func (s *Server) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.cfg.EffectiveAuthMode() != "dev" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "dev login is disabled"})
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username is required"})
		return
	}
	user, err := s.store.EnsureDevUser(r.Context(), username)
	if err != nil {
		s.log.Error("dev login", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "login failed"})
		return
	}
	s.setSession(w, username)
	writeJSON(w, http.StatusOK, meResponse{
		Username: user.Username,
		IsAdmin:  user.IsAdmin,
		DevMode:  true,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.authn != nil && s.authn.Enabled() {
		_ = s.authn.RevokeCurrentSession(r.Context(), r, "", w)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogoutAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if s.authn != nil && s.authn.Enabled() {
		if sess := s.authn.CurrentSession(r.Context(), r); sess != nil {
			_ = s.authn.RevokeSessionByID(r.Context(), sess.UserID, sess.ID)
		}
		s.authn.ClearSessionCookie(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	w.WriteHeader(http.StatusNoContent)
}

type tokenJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt"`
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}

	s.tokensFor(w, r, user, user)
}

func (s *Server) tokensFor(w http.ResponseWriter, r *http.Request, actor, user *store.User) {
	w.Header().Set("Cache-Control", "private, no-store")
	switch r.Method {
	case http.MethodGet:
		tokens, err := s.auth.ListTokens(r.Context(), user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot list tokens"})
			return
		}
		out := make([]tokenJSON, 0, len(tokens))
		for _, t := range tokens {
			out = append(out, tokenJSON{ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt})
		}
		writeJSON(w, http.StatusOK, out)

	case http.MethodPost:
		var body struct {
			Name string `json:"name"`
		}
		if err := jsonDecode(w, r, 4096, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		name := strings.TrimSpace(body.Name)
		if name == "" {
			name = "未命名设备"
		}
		plain, id, err := s.auth.CreateToken(r.Context(), user.ID, name)
		if err != nil {
			s.log.Error("create token", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot create token"})
			return
		}
		s.log.Info("client token created", "actor", actor.ID, "owner", user.ID, "tokenID", id)
		writeJSON(w, http.StatusCreated, map[string]string{"id": id, "token": plain, "name": name})

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleTokenItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPatch {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "DELETE or PATCH required"})
		return
	}
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/admin/tokens/")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing token id"})
		return
	}
	if r.Method == http.MethodPatch {
		s.renameTokenFor(w, r, user, user, id)
		return
	}
	s.deleteTokenFor(w, r, user, user, id)
}

func (s *Server) renameTokenFor(w http.ResponseWriter, r *http.Request, actor, user *store.User, id string) {
	var body struct {
		Name string `json:"name"`
	}
	if err := jsonDecode(w, r, 4096, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "令牌名称需为 1–120 个字符"})
		return
	}
	if err := s.auth.RenameToken(r.Context(), user.ID, id, name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such token"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot rename token"})
		return
	}
	s.log.Info("client token renamed", "actor", actor.ID, "owner", user.ID, "tokenID", id)
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "name": name})
}

func (s *Server) deleteTokenFor(w http.ResponseWriter, r *http.Request, actor, user *store.User, id string) {
	if err := s.auth.DeleteToken(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such token"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot delete token"})
		return
	}
	s.log.Info("client token revoked", "actor", actor.ID, "owner", user.ID, "tokenID", id)
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonDecode(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
}

func (s *Server) requiresSameOrigin(r *http.Request) bool {
	if r.URL.Path == "/logout" {
		return true
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/admin/") || strings.HasPrefix(r.URL.Path, "/plugins/")
}

func (s *Server) sameOriginRequest(r *http.Request) bool {
	if site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); site != "" {
		switch site {
		case "same-origin", "none":
		default:
			return false
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/"); base != "" {
		if baseURL, err := url.Parse(base); err == nil && baseURL.Host != "" {
			return strings.EqualFold(u.Scheme, baseURL.Scheme) && strings.EqualFold(u.Host, baseURL.Host)
		}
	}
	if !strings.EqualFold(u.Host, r.Host) {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto != "" {
		scheme = strings.ToLower(proto)
	}
	return strings.EqualFold(u.Scheme, scheme)
}

// requireAdmin resolves the session and rejects anything that is not an admin.
func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) *store.User {
	user := s.currentUser(w, r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return nil
	}
	if !user.IsAdmin {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin only"})
		return nil
	}
	return user
}

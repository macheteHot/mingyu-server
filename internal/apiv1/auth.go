package apiv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const sessionCookieName = "oms_session"

// ---------------------------------------------------------------------------
// request authentication
// ---------------------------------------------------------------------------

var (
	errInvalidToken     = errors.New("missing or invalid token")
	errCrossSiteRequest = errors.New("cross-site request rejected")
)

type authMethod int

const (
	authNone authMethod = iota
	authBearer
	authAPIKey
	authCookie
)

type authOutcome struct {
	user        *store.User
	token       string
	method      authMethod
	session     *store.UserSession
	needsRebind bool
}

// authenticate resolves one of: Bearer token, X-API-Key, or the same-origin
// Web session cookie.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (*authOutcome, error) {
	if s.store == nil {
		return nil, errInvalidToken
	}
	ctx := r.Context()

	var token string
	method := authNone
	if header := strings.TrimSpace(r.Header.Get("Authorization")); header != "" {
		scheme, rest, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(rest) == "" {
			return nil, errInvalidToken
		}
		token = strings.TrimSpace(rest)
		method = authBearer
	} else if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
		token = key
		method = authAPIKey
	}
	if token != "" {
		if s.auth == nil {
			return nil, errInvalidToken
		}
		user, err := s.auth.AuthenticateAPIKey(ctx, token, auth.ClientIP(r.RemoteAddr))
		if err != nil {
			return nil, errInvalidToken
		}
		if s.cfg.IsDemoAuth() && user.IsAdmin {
			return nil, errInvalidToken
		}
		return &authOutcome{user: user, token: token, method: method}, nil
	}

	if s.authn != nil && s.authn.Enabled() {
		// Built-in mode never trusts reverse-proxy auth headers.
		if !s.sameOriginRequest(r) {
			u, _, err := s.authn.AuthenticateRequest(ctx, r)
			if err == nil && u != nil {
				return nil, errCrossSiteRequest
			}
			return nil, errInvalidToken
		}
		u, sess, err := s.authn.AuthenticateRequestWithWriter(ctx, r, w)
		if err == nil && u != nil {
			return &authOutcome{
				user: u, method: authCookie, session: sess,
				needsRebind: sess != nil && sess.NeedsRebind,
			}, nil
		}
		return nil, errInvalidToken
	}

	if c, err := r.Cookie(sessionCookieName); err == nil {
		if user := s.sessionUser(r, c.Value); user != nil {
			if !s.sameOriginRequest(r) {
				return nil, errCrossSiteRequest
			}
			return &authOutcome{user: user, method: authCookie}, nil
		}
	}
	return nil, errInvalidToken
}

// sessionUser validates the Web session cookie format:
// base64url(payload) + "." + base64url(HMAC-SHA256(secret, payload)), where
// payload is "username|unixExpiry".
func (s *Server) sessionUser(r *http.Request, value string) *store.User {
	if s.cfg.SessionSecret == "" || s.store == nil {
		return nil
	}
	enc, sig, ok := strings.Cut(value, ".")
	if !ok {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	_, _ = mac.Write(payload)
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return nil
	}
	username, expStr, ok := strings.Cut(string(payload), "|")
	if !ok || username == "" {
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

// sameOriginRequest blocks cross-site browser requests against
// cookie-authenticated requests. Native clients send no Origin or
// Sec-Fetch-Site and are allowed. same-site is rejected because sibling
// subdomains can still send cookies.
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
		baseURL, err := url.Parse(base)
		if err == nil && baseURL.Host != "" {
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

func (s *Server) clientIP(r *http.Request) string {
	return auth.ClientIP(r.RemoteAddr)
}
func (s *Server) requireAuth(w http.ResponseWriter, r *http.Request) (*authOutcome, bool) {
	out, err := s.authenticate(w, r)
	if err != nil {
		if errors.Is(err, errCrossSiteRequest) {
			writeError(w, http.StatusForbidden, CodeCrossSiteRequest,
				"Cross-site request rejected for session authentication", nil)
		} else {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken,
				"Missing or invalid bearer token", nil)
		}
		return nil, false
	}
	if out.needsRebind && !rebindAllowedPath(r.URL.Path, r.Method) {
		writeError(w, http.StatusForbidden, CodeForbidden,
			"Please finish rebinding security credentials first", nil)
		return nil, false
	}
	return out, true
}

// rebindAllowedPath lists the endpoints a recovery-login session may use until
// it binds a fresh credential and regenerates recovery codes.
func rebindAllowedPath(path, method string) bool {
	switch path {
	case "/api/v1/me", "/api/v1/me/security":
		return method == http.MethodGet
	case "/api/v1/auth/rebind/complete", "/api/v1/auth/logout":
		return true
	}
	if strings.HasPrefix(path, "/api/v1/me/passkeys") || strings.HasPrefix(path, "/api/v1/me/totp") {
		return true
	}
	if path == "/api/v1/me/sessions" || strings.HasPrefix(path, "/api/v1/me/sessions/") {
		return true
	}
	return false
}

// requireUser authenticates r and writes the v1 401/403 error body on failure.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	out, ok := s.requireAuth(w, r)
	if !ok {
		return nil, false
	}
	return out.user, true
}

// ---------------------------------------------------------------------------
// token revocation
// ---------------------------------------------------------------------------

func (s *Server) handleAuthRevoke(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	switch out.method {
	case authBearer, authAPIKey:
		if out.token == "" || s.store == nil {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Token is no longer valid", nil)
			return
		}
		tok, err := s.store.TokenByHash(r.Context(), auth.Hash(out.token))
		if err != nil {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Token is no longer valid", nil)
			return
		}
		if tok.UserID != out.user.ID {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Token is no longer valid", nil)
			return
		}
		if err := s.store.DeleteToken(r.Context(), out.user.ID, tok.ID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Token is no longer valid", nil)
				return
			}
			if s.log != nil {
				s.log.Warn("apiv1 revoke token", "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not revoke token", nil)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusBadRequest, CodeBadRequest,
			"Current authentication is not a revocable API token", nil)
	}
}

package apiv1

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/auth"
)

// ---------------------------------------------------------------------------
// DTOs and route metadata for Web -> App login handoff
// ---------------------------------------------------------------------------

type AppHandoffRequest struct {
	Name string `json:"name,omitempty"`
}

type AppHandoffResponse struct {
	Code      string `json:"code"`
	ServerURL string `json:"serverUrl"`
	ExpiresAt string `json:"expiresAt"`
}

type AppHandoffExchangeRequest struct {
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
}

type AppHandoffExchangeResponse struct {
	Token     string  `json:"token"`
	TokenID   string  `json:"tokenId"`
	Username  string  `json:"username"`
	ExpiresAt *string `json:"expiresAt"`
}

func appHandoffRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/app-handoff",
			Summary:     "Create a one-time App login handoff code",
			Description: "Creates a high-entropy one-time code bound to the authenticated user for Web-to-App login. The code is valid for 120 seconds and can be exchanged once. Optional name is trimmed, defaults to \"empty\" and is capped at 120 characters. serverUrl is the configured canonical BaseURL (or the request origin when BaseURL is empty) without a trailing slash. Responses are private and not cached.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleCreateAppHandoff,
			RequestType: AppHandoffRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: AppHandoffResponse{}, Description: "One-time code and canonical server URL"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "name exceeds 120 characters"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not create handoff code"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/app-handoff/exchange",
			Summary:     "Exchange an App login handoff code for a client token",
			Description: "Public endpoint called by the native App after receiving mingyu://login?server=...&code=.... Atomically consumes a valid one-time code and creates a new long-lived API token for the bound user. Optional name overrides the token name stored when the code was created and is capped at 120 characters. Invalid, expired and already-used codes return 401 without revealing which state failed. Rate limited by client IP.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleExchangeAppHandoff,
			RequestType: AppHandoffExchangeRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: AppHandoffExchangeResponse{}, Description: "Client token issued"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Invalid, expired or already-used code"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "code is required or name exceeds 120 characters"},
				{Status: http.StatusTooManyRequests, Type: ErrorResponse{}, Description: "Too many attempts"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not exchange handoff code"},
			},
		},
	}
}

const (
	appHandoffFailBurst  = 10.0
	appHandoffFailRefill = 30 * time.Second
	appHandoffFailIdle   = 10 * time.Minute
	appHandoffFailPrune  = 256
)

type appHandoffBucket struct {
	tokens float64
	at     time.Time
}

type appHandoffLimiter struct {
	mu      sync.Mutex
	buckets map[string]*appHandoffBucket
}

func (l *appHandoffLimiter) bucketLocked(ip string, now time.Time) *appHandoffBucket {
	if l.buckets == nil {
		l.buckets = map[string]*appHandoffBucket{}
	}
	if len(l.buckets) >= appHandoffFailPrune {
		for key, b := range l.buckets {
			if now.Sub(b.at) > appHandoffFailIdle {
				delete(l.buckets, key)
			}
		}
	}
	b, ok := l.buckets[ip]
	if !ok {
		b = &appHandoffBucket{tokens: appHandoffFailBurst, at: now}
		l.buckets[ip] = b
		return b
	}
	b.tokens += now.Sub(b.at).Seconds() / appHandoffFailRefill.Seconds()
	if b.tokens > appHandoffFailBurst {
		b.tokens = appHandoffFailBurst
	}
	b.at = now
	return b
}

func (l *appHandoffLimiter) rateLimited(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.bucketLocked(ip, time.Now())
	if b.tokens >= 1 {
		b.tokens--
		return false, 0
	}
	waitSec := (1 - b.tokens) * appHandoffFailRefill.Seconds()
	wait := time.Duration(math.Ceil(waitSec)) * time.Second
	if wait < time.Second {
		wait = time.Second
	}
	return true, wait
}

func (l *appHandoffLimiter) succeeded(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.bucketLocked(ip, time.Now())
	if b.tokens < appHandoffFailBurst {
		b.tokens++
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (s *Server) handleCreateAppHandoff(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req AppHandoffRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
			return
		}
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = auth.AppHandoffDefaultName
	}
	if utf8.RuneCountInString(name) > maxTokenNameLen {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"name must be at most 120 characters", nil)
		return
	}
	if s.auth == nil || s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Auth service unavailable", nil)
		return
	}
	code, expiresAt, err := s.auth.IssueAppHandoffCode(r.Context(), user.ID, name)
	if err != nil {
		if s.log != nil {
			s.log.Warn("apiv1 create app handoff", "user", user.ID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create handoff code", nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, AppHandoffResponse{
		Code:      code,
		ServerURL: s.mediaBaseURL(r),
		ExpiresAt: formatISO(expiresAt),
	})
}

func (s *Server) handleExchangeAppHandoff(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if limited, wait := s.handoffLimiter.rateLimited(ip); limited {
		secs := int(wait.Seconds())
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "Too many attempts, please try again later", nil)
		return
	}
	var req AppHandoffExchangeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "code is required", nil)
		return
	}
	nameOverride := strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(nameOverride) > maxTokenNameLen {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			fmt.Sprintf("name must be at most %d characters", maxTokenNameLen), nil)
		return
	}
	if s.auth == nil || s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Auth service unavailable", nil)
		return
	}
	cred, err := s.auth.ExchangeAppHandoffCode(r.Context(), code, nameOverride)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidAppHandoffCode) {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Invalid or expired app handoff code", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 exchange app handoff", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not exchange handoff code", nil)
		return
	}
	s.handoffLimiter.succeeded(ip)
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, AppHandoffExchangeResponse{
		Token:     cred.APIKey,
		TokenID:   cred.TokenID,
		Username:  cred.Username,
		ExpiresAt: nil,
	})
}

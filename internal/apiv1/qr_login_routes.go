package apiv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/authn"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// ---------------------------------------------------------------------------
// DTOs and route metadata for QR-code Web login
// ---------------------------------------------------------------------------

type QRLoginStartResponse struct {
	ID        string `json:"id"`
	Secret    string `json:"secret"`
	QRURL     string `json:"qrUrl"`
	ExpiresAt string `json:"expiresAt"`
}

type QRLoginScanRequest struct {
	Ticket string `json:"ticket"`
}

type QRLoginConfirmRequest struct {
	Ticket string `json:"ticket"`
}

type QRLoginClaimRequest struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

type QRLoginStatusResponse struct {
	Status    string `json:"status"`
	ExpiresAt string `json:"expiresAt"`
}

func qrLoginRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/qr/start",
			Summary:     "Create a QR-code login session",
			Description: "Public endpoint called by the waiting browser. Creates a short-lived (120 second) QR login session and returns the QR payload URL (containing a scan ticket), the waiting device secret plus id used for status streaming and claiming. The secret is never embedded in the QR code.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleQRLoginStart,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: QRLoginStartResponse{}, Description: "QR login session created"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not start QR login"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/qr/scan",
			Summary:     "Validate a scanned QR ticket",
			Description: "Public endpoint called by the phone page after scanning. Validates the ticket, marks a pending session as scanned (notifying SSE watchers) and returns the current status and expiry. Invalid or expired tickets return 404.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleQRLoginScan,
			RequestType: QRLoginScanRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: QRLoginStatusResponse{}, Description: "Ticket status"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "QR code is invalid or expired"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "QR login service unavailable"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/qr/confirm",
			Summary:     "Confirm QR login as the signed-in user",
			Description: "Authenticated endpoint called by the phone after scanning. Binds the caller's existing account to the QR session; the phone keeps its own session. The waiting device then receives confirmed over SSE and claims a new session for the same user. Requires a normal user session (recovery-login rebind sessions are rejected).",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleQRLoginConfirm,
			RequestType: QRLoginConfirmRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: QRLoginStatusResponse{}, Description: "Login confirmed for the waiting device"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid authentication"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Cross-site cookie-authenticated request rejected or session must rebind first"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "QR code is invalid or expired"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "QR code has already been used"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/auth/qr/{id}/events",
			Summary:     "Stream QR login status over SSE",
			Description: "Server-Sent Events stream for the waiting browser. Each data event is a QRLoginStatusResponse JSON object with status pending, scanned, confirmed, expired or consumed. Requires the id and secret returned by /api/v1/auth/qr/start. Sends periodic ': ping' comments as keep-alives and ends after expired or consumed.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleQRLoginEvents,
			PathParams:  []ParamSpec{{Name: "id", Type: "string", Description: "QR login session id", Required: true}},
			QueryParams: []ParamSpec{{Name: "secret", Type: "string", Description: "Waiting device secret", Required: true}},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: nil, Description: "text/event-stream of QRLoginStatusResponse JSON events"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "QR login session is invalid or expired"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Streaming unsupported or QR login service unavailable"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/qr/claim",
			Summary:     "Claim the confirmed QR login session",
			Description: "Public endpoint called by the waiting browser after receiving status confirmed over SSE. Verifies id and secret, atomically consumes the one-time QR session, creates a Web session for the bound user and sets the session cookie. Returns the same LoginResponse as other sign-in endpoints.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleQRLoginClaim,
			RequestType: QRLoginClaimRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LoginResponse{}, Description: "Signed in; session cookie set"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Administrator login is disabled in demo mode"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "QR login session is invalid or expired"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "QR code is not confirmed yet or has already been used"},
				{Status: http.StatusInternalServerError, Type: ErrorResponse{}, Description: "Could not complete QR login"},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (s *Server) requireQRLoginService(w http.ResponseWriter) bool {
	if s.authn == nil || s.store == nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "QR login service unavailable", nil)
		return false
	}
	return true
}

func (s *Server) qrLoginError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, authn.ErrQRLoginInvalid):
		writeError(w, http.StatusNotFound, CodeNotFound, "QR code is invalid or expired", nil)
	case errors.Is(err, authn.ErrQRLoginUsed):
		writeError(w, http.StatusConflict, CodeConflict, "QR code has already been used", nil)
	case errors.Is(err, authn.ErrQRLoginNotConfirmed):
		writeError(w, http.StatusConflict, CodeConflict, "QR code has not been confirmed yet", nil)
	case errors.Is(err, authn.ErrBadRequest):
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid request parameters", nil)
	default:
		if s.log != nil {
			s.log.Warn("apiv1 qr login", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, fallback, nil)
	}
}

func (s *Server) handleQRLoginStart(w http.ResponseWriter, r *http.Request) {
	if !s.requireQRLoginService(w) {
		return
	}
	start, err := s.authn.StartQRLogin()
	if err != nil {
		s.qrLoginError(w, err, "Could not start QR login")
		return
	}
	qrURL := s.mediaBaseURL(r) + "/qr-login?ticket=" + url.QueryEscape(start.Ticket)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, QRLoginStartResponse{
		ID:        start.ID,
		Secret:    start.Secret,
		QRURL:     qrURL,
		ExpiresAt: formatISO(start.ExpiresAt),
	})
}

func (s *Server) handleQRLoginScan(w http.ResponseWriter, r *http.Request) {
	if !s.requireQRLoginService(w) {
		return
	}
	var req QRLoginScanRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	state, err := s.authn.ScanQRLogin(req.Ticket)
	if err != nil {
		s.qrLoginError(w, err, "QR login service unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, QRLoginStatusResponse{Status: state.Status, ExpiresAt: formatISO(state.ExpiresAt)})
}

func (s *Server) handleQRLoginConfirm(w http.ResponseWriter, r *http.Request) {
	if !s.requireQRLoginService(w) {
		return
	}
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req QRLoginConfirmRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	state, err := s.authn.ConfirmQRLogin(r.Context(), req.Ticket, user.ID, user.Username, s.clientIP(r), r.UserAgent())
	if err != nil {
		s.qrLoginError(w, err, "Could not confirm QR login")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, QRLoginStatusResponse{Status: state.Status, ExpiresAt: formatISO(state.ExpiresAt)})
}

func (s *Server) handleQRLoginEvents(w http.ResponseWriter, r *http.Request) {
	if !s.requireQRLoginService(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	secret := strings.TrimSpace(r.URL.Query().Get("secret"))
	state, updates, cancel, err := s.authn.WatchQRLogin(id, secret)
	if err != nil {
		s.qrLoginError(w, err, "QR login service unavailable")
		return
	}
	defer cancel()

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(st authn.QRLoginState) bool {
		payload, err := json.Marshal(QRLoginStatusResponse{Status: st.Status, ExpiresAt: formatISO(st.ExpiresAt)})
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
			return false
		}
		_ = rc.Flush()
		return true
	}
	terminal := func(status string) bool {
		return status == authn.QRLoginExpired || status == authn.QRLoginConsumed
	}

	lastStatus := state.Status
	if !send(state) || terminal(state.Status) {
		return
	}

	delay := time.Until(state.ExpiresAt)
	if delay < 0 {
		delay = 0
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-updates:
			cur, err := s.authn.QRLoginStatus(id, secret)
			if err != nil {
				s.qrLoginError(w, err, "QR login service unavailable")
				return
			}
			if cur.Status != lastStatus {
				lastStatus = cur.Status
				if !send(cur) || terminal(cur.Status) {
					return
				}
			}
		case <-timer.C:
			cur, err := s.authn.QRLoginStatus(id, secret)
			if err != nil {
				cur = authn.QRLoginState{Status: authn.QRLoginExpired, ExpiresAt: state.ExpiresAt}
			}
			if cur.Status != lastStatus {
				lastStatus = cur.Status
				_ = send(cur)
			}
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (s *Server) handleQRLoginClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireQRLoginService(w) {
		return
	}
	var req QRLoginClaimRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	userID, err := s.authn.ClaimQRLogin(req.ID, req.Secret)
	if err != nil {
		s.qrLoginError(w, err, "Could not complete QR login")
		return
	}
	user, err := s.store.UserByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "QR code is invalid or expired", nil)
			return
		}
		if s.log != nil {
			s.log.Warn("apiv1 qr login load user", "user", userID, "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not complete QR login", nil)
		return
	}
	if s.cfg.IsDemoAuth() && user.IsAdmin {
		writeError(w, http.StatusForbidden, CodeForbidden, "Administrator login is disabled in demo mode", nil)
		return
	}
	if s.authn.Enabled() {
		raw, expires, err := s.authn.CreateSession(r.Context(), user.ID, r.UserAgent(), s.clientIP(r), false)
		if err != nil {
			if s.log != nil {
				s.log.Warn("apiv1 qr login create session", "user", user.ID, "err", err)
			}
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not complete QR login", nil)
			return
		}
		s.authn.SetSessionCookie(w, raw, expires)
	} else {
		s.setWebSessionCookie(w, user.Username)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, LoginResponse{User: s.profileForUser(user), NeedsRebind: false})
}

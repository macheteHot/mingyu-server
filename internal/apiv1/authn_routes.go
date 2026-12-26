package apiv1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/authn"
	"github.com/macheteHot/mingyu-server/internal/store"
)

// ---------------------------------------------------------------------------
// DTOs and route metadata for built-in zero-password auth
// ---------------------------------------------------------------------------

type InviteCheckRequest struct {
	Token string `json:"token"`
}

type InviteCheckResponse struct {
	Valid     bool   `json:"valid"`
	Purpose   string `json:"purpose"`
	IsAdmin   bool   `json:"isAdmin"`
	ExpiresAt int64  `json:"expiresAt"`
}

type RegisterStartRequest struct {
	InviteToken string `json:"inviteToken"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Method      string `json:"method"`
}

type RegisterStartResponse struct {
	ChallengeID string           `json:"challengeId"`
	Method      string           `json:"method"`
	PublicKey   interface{}      `json:"publicKey,omitempty"`
	TOTP        *authn.TOTPSetup `json:"totp,omitempty"`
}

type RegisterFinishRequest struct {
	ChallengeID string          `json:"challengeId"`
	Credential  json.RawMessage `json:"credential"`
	Code        string          `json:"code"`
}

type RegisterFinishResponse struct {
	User          UserProfile `json:"user"`
	RecoveryCodes []string    `json:"recoveryCodes"`
}

type PasskeyLoginStartRequest struct {
	Username string `json:"username,omitempty"`
}

type PasskeyLoginStartResponse struct {
	ChallengeID string      `json:"challengeId"`
	PublicKey   interface{} `json:"publicKey"`
}

type PasskeyLoginFinishRequest struct {
	ChallengeID string          `json:"challengeId"`
	Credential  json.RawMessage `json:"credential"`
}

type LoginResponse struct {
	User        UserProfile `json:"user"`
	NeedsRebind bool        `json:"needsRebind"`
}

type TOTPLoginRequest struct {
	Username string `json:"username"`
	Code     string `json:"code"`
}

type RecoveryLoginRequest struct {
	Username string `json:"username"`
	Code     string `json:"code"`
}

type RecoveryCodesResponse struct {
	RecoveryCodes []string `json:"recoveryCodes"`
}

type PasskeyStartResponse struct {
	ChallengeID string      `json:"challengeId"`
	PublicKey   interface{} `json:"publicKey"`
}

type PasskeyFinishRequest struct {
	ChallengeID string          `json:"challengeId"`
	Credential  json.RawMessage `json:"credential"`
	Name        string          `json:"name"`
}

type PasskeyDTO struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CreatedAt      string `json:"createdAt"`
	LastUsedAt     string `json:"lastUsedAt"`
	BackupEligible bool   `json:"backupEligible"`
}

type TOTPEnableRequest struct {
	Code string `json:"code"`
}

type TOTPEnabledResponse struct {
	Enabled bool `json:"enabled"`
}

type SecuritySummaryResponse = authn.SecuritySummary
type PasskeyInfo = authn.PasskeyInfo
type SessionInfo = authn.SessionInfo

func authnRoutes() []RouteSpec {
	return []RouteSpec{
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/invite/check",
			Summary:     "Check an invite token",
			Description: "Validates a registration invite token without consuming it. Only available when built-in auth is enabled.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleInviteCheck,
			RequestType: InviteCheckRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: InviteCheckResponse{}, Description: "Invite validity and metadata"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON body"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/register/start",
			Summary:     "Start invite-only registration",
			Description: "Validates the invite and username and begins Passkey registration or TOTP enrollment. Returns ceremony options or TOTP provisioning info.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleRegisterStart,
			RequestType: RegisterStartRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: RegisterStartResponse{}, Description: "Registration ceremony started"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON or invalid invite"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid username or missing method"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Username already exists"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/register/finish",
			Summary:     "Finish registration and issue recovery codes",
			Description: "Verifies the Passkey attestation or TOTP code, creates the user, consumes the invite, issues recovery codes and sets the session cookie.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleRegisterFinish,
			RequestType: RegisterFinishRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: RegisterFinishResponse{}, Description: "User created; recovery codes shown once"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON or invalid/expired challenge"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Passkey or TOTP verification failed"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
				{Status: http.StatusTooManyRequests, Type: ErrorResponse{}, Description: "Too many failed attempts"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/passkey/login/start",
			Summary:     "Start Passkey login",
			Description: "Begins a WebAuthn assertion for a username with at least one registered Passkey. Omit username (or send an empty string) to start a client-side discoverable/usernameless Passkey login.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handlePasskeyLoginStart,
			RequestType: PasskeyLoginStartRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PasskeyLoginStartResponse{}, Description: "Assertion options"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Unknown user or no Passkey"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/passkey/login/finish",
			Summary:     "Finish Passkey login",
			Description: "Verifies the WebAuthn assertion and sets a server-side session cookie.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handlePasskeyLoginFinish,
			RequestType: PasskeyLoginFinishRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LoginResponse{}, Description: "Signed in"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON or invalid challenge"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Passkey verification failed"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
				{Status: http.StatusTooManyRequests, Type: ErrorResponse{}, Description: "Too many failed attempts"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/totp/login",
			Summary:     "TOTP login",
			Description: "Validates username and a 6-digit TOTP code and sets a server-side session cookie.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleTOTPLogin,
			RequestType: TOTPLoginRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LoginResponse{}, Description: "Signed in"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Invalid username or code"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
				{Status: http.StatusTooManyRequests, Type: ErrorResponse{}, Description: "Too many failed attempts"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/recovery/login",
			Summary:     "Recovery-code login",
			Description: "Consumes a one-time recovery code and starts a restricted session that must bind a fresh credential and regenerate recovery codes.",
			Tag:         TagAuth,
			Auth:        AuthPublic,
			Handler:     (*Server).handleRecoveryLogin,
			RequestType: RecoveryLoginRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: LoginResponse{}, Description: "Signed in with needsRebind=true"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Invalid username or recovery code"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled"},
				{Status: http.StatusTooManyRequests, Type: ErrorResponse{}, Description: "Too many failed attempts"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/auth/rebind/complete",
			Summary:     "Finish forced rebind after recovery login",
			Description: "Clears needsRebind, re-issues recovery codes and returns them once. Requires a fresh Passkey or TOTP credential to already be bound.",
			Tag:         TagAuth,
			Auth:        AuthUser,
			Handler:     (*Server).handleRebindComplete,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: RecoveryCodesResponse{}, Description: "Fresh recovery codes"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
				{Status: http.StatusPreconditionFailed, Type: ErrorResponse{}, Description: "No Passkey or TOTP is bound yet"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled or cross-site request"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/security",
			Summary:     "Current user's security settings",
			Description: "Lists Passkeys, TOTP state, remaining recovery codes and active/revoked sessions.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleSecuritySummary,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: SecuritySummaryResponse{}, Description: "Security summary"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled or cross-site request"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/passkeys/start",
			Summary:     "Start adding a Passkey",
			Description: "Begins WebAuthn registration for the authenticated user's additional Passkey.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handlePasskeyAddStart,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PasskeyStartResponse{}, Description: "Creation options"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
				{Status: http.StatusForbidden, Type: ErrorResponse{}, Description: "Built-in auth is disabled, Passkeys unavailable or cross-site request"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/passkeys/finish",
			Summary:     "Finish adding a Passkey",
			Description: "Verifies the attestation and stores the new Passkey.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handlePasskeyAddFinish,
			RequestType: PasskeyFinishRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: PasskeyDTO{}, Description: "Passkey stored"},
				{Status: http.StatusBadRequest, Type: ErrorResponse{}, Description: "Malformed JSON or invalid challenge"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Passkey verification failed"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/me/passkeys/{id}",
			Summary:     "Delete a Passkey",
			Description: "Removes a Passkey from the current account. The last usable credential cannot be removed while no recovery codes remain.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handlePasskeyDelete,
			PathParams:  []ParamSpec{{Name: "id", Type: "string", Description: "Passkey id", Required: true}},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Passkey deleted"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Passkey not found"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Would remove the last credential"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/totp/start",
			Summary:     "Start TOTP enrollment",
			Description: "Generates and stores a pending TOTP secret and returns the secret and otpauth URI.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleTOTPStart,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: authn.TOTPSetup{}, Description: "TOTP secret and provisioning URI"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "TOTP already enabled"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/totp/enable",
			Summary:     "Enable TOTP",
			Description: "Verifies the first 6-digit code against the pending secret and enables TOTP login.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleTOTPEnable,
			RequestType: TOTPEnableRequest{},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: TOTPEnabledResponse{}, Description: "TOTP enabled"},
				{Status: http.StatusUnprocessableEntity, Type: ErrorResponse{}, Description: "Invalid code"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "TOTP already enabled"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/me/totp",
			Summary:     "Disable TOTP",
			Description: "Removes the TOTP secret. Refuses when it is the last credential and no recovery codes remain.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleTOTPDisable,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "TOTP disabled"},
				{Status: http.StatusConflict, Type: ErrorResponse{}, Description: "Would remove the last credential"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/recovery/regenerate",
			Summary:     "Regenerate recovery codes",
			Description: "Replaces all recovery codes and returns the new plaintext codes once.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleRecoveryRegenerate,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: RecoveryCodesResponse{}, Description: "New recovery codes"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodGet,
			Pattern:     "/api/v1/me/sessions",
			Summary:     "List login sessions",
			Description: "Lists the current user's sessions including revoked ones and marks the current session.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleSessionsList,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusOK, Type: ItemsOnly[SessionInfo]{}, Description: "Sessions"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodDelete,
			Pattern:     "/api/v1/me/sessions/{id}",
			Summary:     "Revoke one session",
			Description: "Revokes one of the current user's sessions by id.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleSessionRevoke,
			PathParams:  []ParamSpec{{Name: "id", Type: "string", Description: "Session id", Required: true}},
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Session revoked"},
				{Status: http.StatusNotFound, Type: ErrorResponse{}, Description: "Session not found"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
		{
			Method:      http.MethodPost,
			Pattern:     "/api/v1/me/sessions/revoke-others",
			Summary:     "Revoke all other sessions",
			Description: "Revokes every session for the current user except the current one.",
			Tag:         TagMe,
			Auth:        AuthUser,
			Handler:     (*Server).handleSessionsRevokeOthers,
			ResponseTypes: []ResponseSpec{
				{Status: http.StatusNoContent, Type: nil, Description: "Other sessions revoked"},
				{Status: http.StatusUnauthorized, Type: ErrorResponse{}, Description: "Missing or invalid session"},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (s *Server) builtinAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.authn == nil || !s.authn.Enabled() {
		writeError(w, http.StatusForbidden, CodeForbidden, "Built-in auth is disabled", nil)
		return false
	}
	return true
}

// requireWebSession restricts credential management to an interactive
// same-origin Web session (not a long-lived Bearer/API token).
func (s *Server) requireWebSession(w http.ResponseWriter, r *http.Request) (*authOutcome, bool) {
	if !s.builtinAuth(w, r) {
		return nil, false
	}
	out, ok := s.requireAuth(w, r)
	if !ok {
		return nil, false
	}
	if out.session == nil || out.method != authCookie {
		writeError(w, http.StatusForbidden, CodeForbidden, "A Web login session is required to manage credentials", nil)
		return nil, false
	}
	return out, true
}

func (s *Server) authnError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, authn.ErrInvalidInvite):
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invite code is invalid or expired", nil)
	case errors.Is(err, authn.ErrUsernameTaken):
		writeError(w, http.StatusConflict, CodeConflict, "Username is already taken", nil)
	case errors.Is(err, authn.ErrBadUsername):
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Invalid username format", nil)
	case errors.Is(err, authn.ErrPasskeyUnavailable):
		writeError(w, http.StatusForbidden, CodeForbidden, "Passkey is not enabled", nil)
	case errors.Is(err, authn.ErrInvalidCode):
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Verification failed, please try again", nil)
	case errors.Is(err, authn.ErrInvalidChallenge):
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Verification expired or is invalid, please try again", nil)
	case errors.Is(err, authn.ErrLastCredential):
		writeError(w, http.StatusConflict, CodeConflict, "This is the last credential; bind another credential or regenerate recovery codes first", nil)
	case errors.Is(err, authn.ErrAlreadyEnabled):
		writeError(w, http.StatusConflict, CodeConflict, "This verification method is already enabled", nil)
	case errors.Is(err, authn.ErrNoCredentials):
		writeError(w, http.StatusPreconditionFailed, CodePreconditionFailed, "Bind a new Passkey or TOTP first", nil)
	case errors.Is(err, authn.ErrBadRequest):
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid request parameters", nil)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "Record not found", nil)
	default:
		if s.log != nil {
			s.log.Warn("apiv1 builtin auth", "err", err)
		}
		writeError(w, http.StatusInternalServerError, CodeInternalError, fallback, nil)
	}
}

func authnRateCheck(s *Server, w http.ResponseWriter, r *http.Request) (string, bool) {
	ip := s.clientIP(r)
	if ok, wait := s.authn.Allow(ip); !ok {
		secs := int(wait.Seconds())
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "Too many attempts, please try again later", nil)
		return ip, false
	}
	return ip, true
}

func (s *Server) handleInviteCheck(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	if _, ok := authnRateCheck(s, w, r); !ok {
		return
	}
	var req InviteCheckRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	inv, err := s.authn.CheckInvite(r.Context(), req.Token)
	if err != nil {
		writeJSON(w, http.StatusOK, InviteCheckResponse{Valid: false})
		return
	}
	writeJSON(w, http.StatusOK, InviteCheckResponse{
		Valid: true, Purpose: inv.Purpose, IsAdmin: inv.IsAdmin || inv.Purpose == "admin", ExpiresAt: inv.ExpiresAt,
	})
}

func (s *Server) handleRegisterStart(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	if _, ok := authnRateCheck(s, w, r); !ok {
		return
	}
	var req RegisterStartRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	start, err := s.authn.StartRegistration(r.Context(), req.InviteToken, req.Username, req.DisplayName, req.Method)
	if err != nil {
		s.authnError(w, err, "Could not start registration")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, RegisterStartResponse{
		ChallengeID: start.ChallengeID, Method: start.Method, PublicKey: start.PublicKey, TOTP: start.TOTP,
	})
}

func (s *Server) handleRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	ip, ok := authnRateCheck(s, w, r)
	if !ok {
		return
	}
	var req RegisterFinishRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	user, codes, err := s.authn.FinishRegistration(r.Context(), req.ChallengeID, []byte(req.Credential), req.Code)
	if err != nil {
		s.authn.Fail(ip)
		s.authnError(w, err, "Registration failed")
		return
	}
	s.authn.Reset(ip)
	raw, expires, err := s.authn.CreateSession(r.Context(), user.ID, r.UserAgent(), ip, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create session", nil)
		return
	}
	s.authn.SetSessionCookie(w, raw, expires)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, RegisterFinishResponse{User: s.profileForUser(user), RecoveryCodes: codes})
}

func (s *Server) handlePasskeyLoginStart(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	if _, ok := authnRateCheck(s, w, r); !ok {
		return
	}
	var req PasskeyLoginStartRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	start, err := s.authn.StartPasskeyLogin(r.Context(), req.Username)
	if err != nil {
		if errors.Is(err, authn.ErrInvalidCode) || errors.Is(err, authn.ErrInvalidChallenge) {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "User not found or has no Passkey bound", nil)
			return
		}
		s.authnError(w, err, "Could not start Passkey login")
		return
	}
	writeJSON(w, http.StatusOK, PasskeyLoginStartResponse{ChallengeID: start.ChallengeID, PublicKey: start.PublicKey})
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	ip, ok := authnRateCheck(s, w, r)
	if !ok {
		return
	}
	var req PasskeyLoginFinishRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	user, err := s.authn.FinishPasskeyLogin(r.Context(), req.ChallengeID, []byte(req.Credential), ip, r.UserAgent())
	if err != nil {
		s.authn.Fail(ip)
		if errors.Is(err, authn.ErrInvalidCode) {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Passkey verification failed", nil)
			return
		}
		s.authnError(w, err, "Passkey login failed")
		return
	}
	s.authn.Reset(ip)
	raw, expires, err := s.authn.CreateSession(r.Context(), user.ID, r.UserAgent(), ip, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create session", nil)
		return
	}
	s.authn.SetSessionCookie(w, raw, expires)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, LoginResponse{User: s.profileForUser(user), NeedsRebind: false})
}

func (s *Server) handleTOTPLogin(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	ip, ok := authnRateCheck(s, w, r)
	if !ok {
		return
	}
	var req TOTPLoginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	user, err := s.authn.LoginTOTP(r.Context(), req.Username, req.Code, ip, r.UserAgent())
	if err != nil {
		s.authn.Fail(ip)
		if errors.Is(err, authn.ErrInvalidCode) {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Incorrect username or code", nil)
			return
		}
		s.authnError(w, err, "TOTP login failed")
		return
	}
	s.authn.Reset(ip)
	raw, expires, err := s.authn.CreateSession(r.Context(), user.ID, r.UserAgent(), ip, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create session", nil)
		return
	}
	s.authn.SetSessionCookie(w, raw, expires)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, LoginResponse{User: s.profileForUser(user), NeedsRebind: false})
}

func (s *Server) handleRecoveryLogin(w http.ResponseWriter, r *http.Request) {
	if !s.builtinAuth(w, r) {
		return
	}
	ip, ok := authnRateCheck(s, w, r)
	if !ok {
		return
	}
	var req RecoveryLoginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	user, err := s.authn.LoginRecovery(r.Context(), req.Username, req.Code, ip, r.UserAgent())
	if err != nil {
		s.authn.Fail(ip)
		if errors.Is(err, authn.ErrInvalidCode) {
			writeError(w, http.StatusUnauthorized, CodeInvalidToken, "Incorrect username or recovery code", nil)
			return
		}
		s.authnError(w, err, "Recovery code login failed")
		return
	}
	s.authn.Reset(ip)
	raw, expires, err := s.authn.CreateSession(r.Context(), user.ID, r.UserAgent(), ip, true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not create session", nil)
		return
	}
	s.authn.SetSessionCookie(w, raw, expires)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, LoginResponse{User: s.profileForUser(user), NeedsRebind: true})
}

func (s *Server) handleRebindComplete(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	if out.session == nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Web session required", nil)
		return
	}
	ip := s.clientIP(r)
	codes, err := s.authn.CompleteRebind(r.Context(), out.user.ID, out.session, ip, r.UserAgent())
	if err != nil {
		s.authnError(w, err, "Could not complete rebind")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, RecoveryCodesResponse{RecoveryCodes: codes})
}

func (s *Server) handleSecuritySummary(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	currentID := ""
	if out.session != nil {
		currentID = out.session.ID
	}
	needsRebind := out.session != nil && out.session.NeedsRebind
	summary, err := s.authn.Security(r.Context(), out.user.ID, currentID, needsRebind)
	if err != nil {
		s.authnError(w, err, "Could not load security settings")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handlePasskeyAddStart(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	challengeID, publicKey, err := s.authn.StartAddPasskey(r.Context(), out.user)
	if err != nil {
		s.authnError(w, err, "Could not start Passkey binding")
		return
	}
	writeJSON(w, http.StatusOK, PasskeyStartResponse{ChallengeID: challengeID, PublicKey: publicKey})
}

func (s *Server) handlePasskeyAddFinish(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	var req PasskeyFinishRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	p, err := s.authn.FinishAddPasskey(r.Context(), out.user, req.ChallengeID, []byte(req.Credential), req.Name, s.clientIP(r), r.UserAgent())
	if err != nil {
		s.authnError(w, err, "Passkey binding failed")
		return
	}
	writeJSON(w, http.StatusOK, PasskeyDTO{
		ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt, BackupEligible: p.BackupEligible,
	})
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.authn.DeletePasskey(r.Context(), out.user, id, s.clientIP(r), r.UserAgent()); err != nil {
		s.authnError(w, err, "Could not delete Passkey")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTOTPStart(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	setup, err := s.authn.StartTOTPSetup(r.Context(), out.user)
	if err != nil {
		s.authnError(w, err, "Could not start TOTP binding")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, setup)
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	var req TOTPEnableRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "Invalid JSON body", nil)
		return
	}
	if err := s.authn.EnableTOTP(r.Context(), out.user, req.Code, s.clientIP(r), r.UserAgent()); err != nil {
		if errors.Is(err, authn.ErrInvalidCode) {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "Incorrect code", nil)
			return
		}
		s.authnError(w, err, "Could not enable TOTP")
		return
	}
	writeJSON(w, http.StatusOK, TOTPEnabledResponse{Enabled: true})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	var err error
	if out.needsRebind {
		err = s.authn.DisableTOTPForRebind(r.Context(), out.user, s.clientIP(r), r.UserAgent())
	} else {
		err = s.authn.DisableTOTP(r.Context(), out.user, s.clientIP(r), r.UserAgent())
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.authnError(w, err, "Could not disable TOTP")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRecoveryRegenerate(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	if out.needsRebind {
		writeError(w, http.StatusForbidden, CodeForbidden, "Please finish rebinding security credentials first", nil)
		return
	}
	codes, err := s.authn.RegenerateRecoveryCodes(r.Context(), out.user.ID, s.clientIP(r), r.UserAgent())
	if err != nil {
		s.authnError(w, err, "Could not regenerate recovery codes")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, RecoveryCodesResponse{RecoveryCodes: codes})
}

func (s *Server) handleSessionsList(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	currentID := ""
	if out.session != nil {
		currentID = out.session.ID
	}
	summary, err := s.authn.Security(r.Context(), out.user.ID, currentID, out.session != nil && out.session.NeedsRebind)
	if err != nil {
		s.authnError(w, err, "Could not load sessions")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, ItemsOnly[SessionInfo]{Items: summary.Sessions})
}

func (s *Server) handleSessionRevoke(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.authn.RevokeSessionByID(r.Context(), out.user.ID, id); err != nil {
		s.authnError(w, err, "Could not revoke session")
		return
	}
	if out.session != nil && out.session.ID == id {
		s.authn.ClearSessionCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSessionsRevokeOthers(w http.ResponseWriter, r *http.Request) {
	out, ok := s.requireWebSession(w, r)
	if !ok {
		return
	}
	if err := s.authn.RevokeOtherSessions(r.Context(), r, out.user.ID); err != nil {
		s.authnError(w, err, "Could not revoke other sessions")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// keep time import used by generated DTO check if authn route file changes.
var _ = time.Second

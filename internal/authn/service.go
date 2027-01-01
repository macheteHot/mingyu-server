// Package authn implements Mingyu's built-in zero-password authentication:
// WebAuthn Passkeys, optional TOTP (also usable as a primary factor for users
// without a Passkey), one-time recovery codes, invite-only registration and
// revocable server-side sessions.
package authn

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	SessionCookieName = "oms_session"
	RecoveryCodeCount = 10
	// sessionTouchInterval bounds how often an active session writes to the
	// store and refreshes its sliding expiration / cookie.
	sessionTouchInterval = 5 * time.Minute
)

var (
	ErrNoSession          = errors.New("no session")
	ErrInvalidInvite      = errors.New("invalid or expired invite")
	ErrUsernameTaken      = errors.New("username already exists")
	ErrBadUsername        = errors.New("invalid username")
	ErrInvalidCode        = errors.New("invalid code")
	ErrInvalidChallenge   = errors.New("invalid or expired challenge")
	ErrPasskeyUnavailable = errors.New("passkeys are not configured")
	ErrNoCredentials      = errors.New("no passkey or TOTP is bound")
	ErrLastCredential     = errors.New("cannot remove the last credential")
	ErrAlreadyEnabled     = errors.New("already enabled")
	ErrRateLimited        = errors.New("too many attempts")
	ErrBadRequest         = errors.New("bad request")
)

// Service owns built-in auth ceremonies, sessions and security settings.
type Service struct {
	st         *store.Store
	cfg        config.Config
	log        *slog.Logger
	mode       string
	wa         *webauthnRP
	signKey    []byte
	tokenKey   []byte
	ceremonyMu sync.Mutex
	ceremonies map[string]*ceremony
	credMu     sync.Mutex
	limitMu    sync.Mutex
	limits     map[string]*rateBucket
	qrMu       sync.Mutex
	qrSessions map[string]*qrLoginSession
	qrTickets  map[string]string
}

// New constructs the auth service. In non-builtin modes the service exists but
// is disabled and only reports its mode.
func New(st *store.Store, cfg config.Config, log *slog.Logger) (*Service, error) {
	if log == nil {
		log = slog.Default()
	}
	mode := cfg.EffectiveAuthMode()
	secret := cfg.SessionSecret
	if strings.TrimSpace(secret) == "" {
		secret = cfg.TokenKey
	}
	sum := sha256.Sum256([]byte("mingyu-authn-session-key-v1\x00" + secret))
	s := &Service{
		st:         st,
		cfg:        cfg,
		log:        log,
		mode:       mode,
		signKey:    sum[:],
		tokenKey:   cfg.TokenBytes(),
		ceremonies: map[string]*ceremony{},
		limits:     map[string]*rateBucket{},
	}
	if mode == "builtin" {
		if strings.TrimSpace(cfg.Auth.RPID) != "" && len(cfg.Auth.Origins) > 0 {
			wa, err := newWebAuthnRP(cfg.Auth.RPID, cfg.Auth.RPName, cfg.Auth.Origins)
			if err != nil {
				return nil, err
			}
			s.wa = wa
		} else {
			log.Warn("WebAuthn is disabled until Auth.RPID and Auth.Origins are configured; TOTP and recovery codes remain available")
		}
	}
	return s, nil
}

func (s *Service) Enabled() bool         { return s.mode == "builtin" }
func (s *Service) Mode() string          { return s.mode }
func (s *Service) WebAuthnEnabled() bool { return s.wa != nil }
func (s *Service) RPID() string {
	if s.cfg.Auth.RPID != "" {
		return s.cfg.Auth.RPID
	}
	return ""
}
func (s *Service) RPName() string { return s.cfg.Auth.RPName }

func (s *Service) sessionTTL() time.Duration {
	h := s.cfg.Auth.SessionTTLHours
	if h <= 0 {
		h = 720
	}
	return time.Duration(h) * time.Hour
}

func (s *Service) cookieSecure() bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.cfg.BaseURL)), "https://") {
		return true
	}
	for _, o := range s.cfg.Auth.Origins {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(o)), "https://") {
			return true
		}
	}
	return false
}

func (s *Service) signSession(raw string) string {
	mac := hmac.New(sha256.New, s.signKey)
	mac.Write([]byte("mingyu-session-v1\x00" + raw))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) verifySignedSession(value string) (string, bool) {
	raw, sig, ok := strings.Cut(value, ".")
	if !ok || raw == "" || sig == "" {
		return "", false
	}
	expected := s.signSession(raw)
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return "", false
	}
	return raw, true
}

// CreateSession stores a new server-side session and returns the signed cookie
// payload and expiry.
func (s *Service) CreateSession(ctx context.Context, userID, userAgent, ip string, needsRebind bool) (string, time.Time, error) {
	raw, hash, err := NewOpaqueToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now()
	expires := now.Add(s.sessionTTL())
	sess := &store.UserSession{
		ID:          store.NewID(),
		UserID:      userID,
		TokenHash:   hash,
		UserAgent:   userAgent,
		IP:          ip,
		CreatedAt:   store.Now(),
		LastSeenAt:  store.Now(),
		ExpiresAt:   expires.Unix(),
		NeedsRebind: needsRebind,
	}
	if err := s.st.CreateSession(ctx, sess); err != nil {
		return "", time.Time{}, err
	}
	return raw, expires, nil
}

// SetSessionCookie writes the signed HttpOnly session cookie.
func (s *Service) SetSessionCookie(w http.ResponseWriter, raw string, expiresAt time.Time) {
	value := raw + "." + s.signSession(raw)
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure(),
		Expires:  expiresAt,
		MaxAge:   maxAge,
	})
}

// ClearSessionCookie expires the session cookie.
func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure(),
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

// AuthenticateRequest resolves the built-in session cookie into a user and
// session row. It never trusts proxy headers. Active sessions slide forward
// their expiry, but without a ResponseWriter the browser cookie expiry is not
// refreshed; HTTP handlers should use AuthenticateRequestWithWriter.
func (s *Service) AuthenticateRequest(ctx context.Context, r *http.Request) (*store.User, *store.UserSession, error) {
	user, sess, _, _, err := s.authenticateRequest(ctx, r)
	return user, sess, err
}

// AuthenticateRequestWithWriter resolves the built-in session cookie and
// refreshes the browser cookie when the sliding session expiry is extended.
func (s *Service) AuthenticateRequestWithWriter(ctx context.Context, r *http.Request, w http.ResponseWriter) (*store.User, *store.UserSession, error) {
	user, sess, raw, renewed, err := s.authenticateRequest(ctx, r)
	if err == nil && renewed && w != nil {
		s.SetSessionCookie(w, raw, time.Unix(sess.ExpiresAt, 0))
	}
	return user, sess, err
}

func (s *Service) authenticateRequest(ctx context.Context, r *http.Request) (*store.User, *store.UserSession, string, bool, error) {
	if !s.Enabled() || s.st == nil {
		return nil, nil, "", false, ErrNoSession
	}
	c, err := r.Cookie(SessionCookieName)
	if err != nil {
		return nil, nil, "", false, ErrNoSession
	}
	raw, ok := s.verifySignedSession(c.Value)
	if !ok {
		return nil, nil, "", false, ErrNoSession
	}
	sess, err := s.st.SessionByTokenHash(ctx, HashToken(raw))
	if err != nil {
		return nil, nil, "", false, ErrNoSession
	}
	now := time.Now()
	if sess.RevokedAt != "" || sess.ExpiresAt <= now.Unix() {
		return nil, nil, "", false, ErrNoSession
	}
	user, err := s.st.UserByID(ctx, sess.UserID)
	if err != nil {
		return nil, nil, "", false, ErrNoSession
	}
	renewed := false
	if last, err := time.Parse(time.RFC3339, sess.LastSeenAt); err != nil || now.Sub(last) >= sessionTouchInterval {
		newLastSeen := store.Now()
		newExpires := now.Add(s.sessionTTL()).Unix()
		if err := s.st.TouchSession(ctx, sess.ID, newLastSeen, newExpires); err != nil {
			if s.log != nil {
				s.log.Warn("touch session", "err", err)
			}
		} else {
			sess.LastSeenAt = newLastSeen
			sess.ExpiresAt = newExpires
			renewed = true
		}
	}
	return user, sess, raw, renewed, nil
}

// CurrentSession returns the validated session for r, or nil.
func (s *Service) CurrentSession(ctx context.Context, r *http.Request) *store.UserSession {
	_, sess, err := s.AuthenticateRequest(ctx, r)
	if err != nil {
		return nil
	}
	return sess
}

// RevokeCurrentSession revokes the cookie's session and clears the cookie.
func (s *Service) RevokeCurrentSession(ctx context.Context, r *http.Request, userID string, w http.ResponseWriter) error {
	s.ClearSessionCookie(w)
	if sess := s.CurrentSession(ctx, r); sess != nil {
		if userID == "" || sess.UserID == userID {
			_ = s.st.RevokeSession(ctx, sess.UserID, sess.ID)
		}
	}
	return nil
}

func (s *Service) RevokeSessionByID(ctx context.Context, userID, id string) error {
	return s.st.RevokeSession(ctx, userID, id)
}

func (s *Service) RevokeOtherSessions(ctx context.Context, r *http.Request, userID string) error {
	keep := ""
	if sess := s.CurrentSession(ctx, r); sess != nil {
		keep = sess.ID
	}
	return s.st.RevokeOtherSessions(ctx, userID, keep, store.Now())
}

func (s *Service) RevokeAllSessions(ctx context.Context, userID string) error {
	return s.st.RevokeAllSessions(ctx, userID, store.Now())
}

func (s *Service) Sessions(ctx context.Context, userID string) ([]store.UserSession, error) {
	return s.st.SessionsByUser(ctx, userID)
}

// ---------------------------------------------------------------------------
// Audit and rate limiting
// ---------------------------------------------------------------------------

func (s *Service) audit(ctx context.Context, userID, username, event, ip, ua, detail string) {
	_ = s.st.CreateAuthAudit(ctx, &store.AuthAudit{
		ID:        store.NewID(),
		UserID:    userID,
		Username:  username,
		Event:     event,
		IP:        ip,
		UserAgent: ua,
		Detail:    detail,
		CreatedAt: store.Now(),
	})
}

type rateBucket struct {
	tokens float64
	at     time.Time
}

const (
	rateBurst  = 10.0
	rateRefill = 3 * time.Second
)

// Allow atomically consumes one token if the caller is allowed to attempt.
func (s *Service) Allow(ip string) (bool, time.Duration) {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	now := time.Now()
	if len(s.limits) > 2048 {
		for key, old := range s.limits {
			if now.Sub(old.at) > 30*time.Minute {
				delete(s.limits, key)
			}
		}
		if len(s.limits) > 8192 {
			s.limits = map[string]*rateBucket{}
		}
	}
	b, ok := s.limits[ip]
	if !ok || now.Sub(b.at) > 30*time.Minute {
		b = &rateBucket{tokens: rateBurst, at: now}
		s.limits[ip] = b
	}
	b.tokens += now.Sub(b.at).Seconds() / rateRefill.Seconds()
	if b.tokens > rateBurst {
		b.tokens = rateBurst
	}
	b.at = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) * rateRefill.Seconds() * float64(time.Second))
	if wait < time.Second {
		wait = time.Second
	}
	return false, wait
}

// Fail records a failed attempt. Allow already consumed one token for this
// attempt; Reset refunds it on success.
func (s *Service) Fail(ip string) {
	_ = ip
}

// Reset refunds the token consumed by a successful attempt. It deliberately
// does not clear failures belonging to other accounts/requests.
func (s *Service) Reset(ip string) {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	if b, ok := s.limits[ip]; ok && b.tokens < rateBurst {
		b.tokens++
		if b.tokens > rateBurst {
			b.tokens = rateBurst
		}
	}
}

// recoveryHash is the keyed lookup hash stored for one-time recovery codes.
func (s *Service) recoveryHash(code string) string {
	mac := hmac.New(sha256.New, s.tokenKey)
	mac.Write([]byte("mingyu-recovery-v1\x00" + NormalizeRecoveryCode(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

// ---------------------------------------------------------------------------
// Invites
// ---------------------------------------------------------------------------

// CreateInvite mints a new invite token. The plaintext token is returned once.
func (s *Service) CreateInvite(ctx context.Context, createdBy, purpose string, isAdmin bool, maxUses int, expiresAt int64, ip, ua string) (*store.AuthInvite, string, error) {
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	if purpose == "" {
		purpose = "register"
	}
	if purpose != "register" && purpose != "admin" {
		return nil, "", ErrBadRequest
	}
	if maxUses < 0 {
		return nil, "", ErrBadRequest
	}
	if expiresAt > 0 && expiresAt <= time.Now().UnixMilli() {
		return nil, "", ErrBadRequest
	}
	token, hash, err := NewOpaqueToken(24)
	if err != nil {
		return nil, "", err
	}
	inv := &store.AuthInvite{
		ID:        store.NewID(),
		TokenHash: hash,
		CreatedBy: createdBy,
		Purpose:   purpose,
		IsAdmin:   isAdmin || purpose == "admin",
		ExpiresAt: expiresAt,
		MaxUses:   maxUses,
		CreatedAt: store.Now(),
	}
	if err := s.st.CreateInvite(ctx, inv); err != nil {
		return nil, "", err
	}
	s.audit(ctx, createdBy, "", "invite_create", ip, ua, purpose)
	return inv, token, nil
}

func (s *Service) ListInvites(ctx context.Context) ([]store.AuthInvite, error) {
	return s.st.ListInvites(ctx)
}

func (s *Service) RevokeInvite(ctx context.Context, id, actorID, ip, ua string) error {
	if err := s.st.RevokeInvite(ctx, id); err != nil {
		return err
	}
	s.audit(ctx, actorID, "", "invite_revoke", ip, ua, id)
	return nil
}

// CheckInvite validates an invite token without consuming it.
func (s *Service) CheckInvite(ctx context.Context, token string) (*store.AuthInvite, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrInvalidInvite
	}
	inv, err := s.st.InviteByHash(ctx, HashToken(token))
	if err != nil {
		return nil, ErrInvalidInvite
	}
	now := time.Now().UnixMilli()
	if inv.RevokedAt != "" || (inv.ExpiresAt > 0 && inv.ExpiresAt <= now) || (inv.MaxUses > 0 && inv.Uses >= inv.MaxUses) {
		return nil, ErrInvalidInvite
	}
	return inv, nil
}

// ---------------------------------------------------------------------------
// Registration
// ---------------------------------------------------------------------------

func validateUsername(username string) bool {
	if username == "" || utf8.RuneCountInString(username) > 32 {
		return false
	}
	for _, r := range username {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

func displayNameFor(username, display string) string {
	display = strings.TrimSpace(display)
	if display == "" {
		return username
	}
	if utf8.RuneCountInString(display) > 64 {
		r := []rune(display)
		display = string(r[:64])
	}
	return display
}

// RegistrationStart is the payload for the second step of registration.
type RegistrationStart struct {
	ChallengeID string      `json:"challengeId"`
	Method      string      `json:"method"`
	PublicKey   interface{} `json:"publicKey,omitempty"`
	TOTP        *TOTPSetup  `json:"totp,omitempty"`
}

// TOTPSetup is returned when enrolling a TOTP authenticator.
type TOTPSetup struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauthUri"`
}

// StartRegistration validates the invite and starts Passkey or TOTP setup.
func (s *Service) StartRegistration(ctx context.Context, inviteToken, username, displayName, method string) (*RegistrationStart, error) {
	if !s.Enabled() {
		return nil, ErrBadRequest
	}
	inv, err := s.CheckInvite(ctx, inviteToken)
	if err != nil {
		return nil, err
	}
	username = strings.TrimSpace(username)
	if !validateUsername(username) {
		return nil, ErrBadUsername
	}
	if _, err := s.st.UserByUsername(ctx, username); err == nil {
		return nil, ErrUsernameTaken
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	displayName = displayNameFor(username, displayName)
	method = strings.ToLower(strings.TrimSpace(method))
	isAdmin := inv.IsAdmin || inv.Purpose == "admin"
	switch method {
	case "passkey":
		if s.wa == nil {
			return nil, ErrPasskeyUnavailable
		}
		user := &webUser{id: stableUserHandle(username), name: username, displayName: displayName}
		creation, session, err := s.wa.wa.BeginRegistration(user)
		if err != nil {
			return nil, err
		}
		id, err := s.storeCeremony(&ceremony{
			kind:          "register-passkey",
			session:       *session,
			inviteIDValue: inv.ID,
			inviteHash:    inv.TokenHash,
			username:      username,
			displayName:   displayName,
			isAdmin:       isAdmin,
			expires:       time.Now().Add(5 * time.Minute),
		})
		if err != nil {
			return nil, err
		}
		return &RegistrationStart{ChallengeID: id, Method: method, PublicKey: creation.Response}, nil
	case "totp":
		secret, err := GenerateTOTPSecret()
		if err != nil {
			return nil, err
		}
		id, err := s.storeCeremony(&ceremony{
			kind:          "register-totp",
			inviteIDValue: inv.ID,
			inviteHash:    inv.TokenHash,
			username:      username,
			displayName:   displayName,
			isAdmin:       isAdmin,
			totpSecret:    secret,
			expires:       time.Now().Add(10 * time.Minute),
		})
		if err != nil {
			return nil, err
		}
		return &RegistrationStart{
			ChallengeID: id,
			Method:      method,
			TOTP: &TOTPSetup{
				Secret:     secret,
				OTPAuthURI: TOTPURI(s.cfg.Auth.RPName, username, secret),
			},
		}, nil
	default:
		return nil, ErrBadRequest
	}
}

// FinishRegistration validates the Passkey attestation or TOTP code, creates
// the user, binds the credential, consumes the invite and returns recovery
// codes. A session cookie is not set here; handlers create the session.
func (s *Service) FinishRegistration(ctx context.Context, challengeID string, credential []byte, code string) (*store.User, []string, error) {
	cer, ok := s.takeCeremony(challengeID, "register-passkey", "register-totp")
	if !ok {
		return nil, nil, ErrInvalidChallenge
	}
	// Re-check the invite still exists and is usable; ConsumeInvite below is
	// atomic and enforces use limits.
	inv, err := s.st.InviteByHash(ctx, cer.inviteHash)
	if err != nil || inv.ID != cer.inviteIDValue {
		return nil, nil, ErrInvalidInvite
	}
	nowMillis := time.Now().UnixMilli()
	if inv.RevokedAt != "" || (inv.ExpiresAt > 0 && inv.ExpiresAt <= nowMillis) || (inv.MaxUses > 0 && inv.Uses >= inv.MaxUses) {
		return nil, nil, ErrInvalidInvite
	}
	switch cer.kind {
	case "register-passkey":
		if s.wa == nil {
			return nil, nil, ErrPasskeyUnavailable
		}
		if len(credential) == 0 {
			return nil, nil, ErrBadRequest
		}
		user := &webUser{id: stableUserHandle(cer.username), name: cer.username, displayName: cer.displayName}
		cred, err := s.wa.wa.FinishRegistration(user, cer.session, credentialHTTPRequest(credential))
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrInvalidCode, err)
		}
		u, recovery, err := s.createInvitedUser(ctx, cer, func(uid string) error {
			return s.st.CreatePasskey(ctx, passkeyFromCredential(uid, cred, "Passkey"))
		})
		if err != nil {
			return nil, nil, err
		}
		s.audit(ctx, u.ID, u.Username, "register_passkey", "", "", "")
		return u, recovery, nil
	case "register-totp":
		step, ok := ValidateTOTP(cer.totpSecret, code, time.Now())
		if !ok {
			return nil, nil, ErrInvalidCode
		}
		enc, err := auth.Encrypt(s.tokenKey, cer.totpSecret)
		if err != nil {
			return nil, nil, err
		}
		u, recovery, err := s.createInvitedUser(ctx, cer, func(newID string) error {
			if err := s.st.UpsertTOTP(ctx, newID, enc, true); err != nil {
				return err
			}
			return s.st.SetTOTPEnabled(ctx, newID, true, step)
		})
		if err != nil {
			return nil, nil, err
		}
		s.audit(ctx, u.ID, u.Username, "register_totp", "", "", "")
		return u, recovery, nil
	default:
		return nil, nil, ErrInvalidChallenge
	}
}

func (s *Service) createInvitedUser(ctx context.Context, cer *ceremony, bind func(userID string) error) (*store.User, []string, error) {
	codes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil {
		return nil, nil, err
	}
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		hashes = append(hashes, s.recoveryHash(c))
	}
	u, err := s.st.CreateLocalUser(ctx, cer.username, cer.displayName, cer.isAdmin)
	if err != nil {
		if errors.Is(err, store.ErrUsernameTaken) {
			return nil, nil, ErrUsernameTaken
		}
		return nil, nil, err
	}
	rollback := func() { _ = s.st.DeleteUser(ctx, u.ID) }
	if err := bind(u.ID); err != nil {
		rollback()
		return nil, nil, err
	}
	if err := s.st.ReplaceRecoveryCodes(ctx, u.ID, hashes); err != nil {
		rollback()
		return nil, nil, err
	}
	// Consume the invite last so a failure before this point never burns it.
	if err := s.st.ConsumeInvite(ctx, cer.inviteID(), u.ID); err != nil {
		rollback()
		return nil, nil, ErrInvalidInvite
	}
	// Reload to include last_login_at if the store fills it.
	if fresh, err := s.st.UserByID(ctx, u.ID); err == nil {
		u = fresh
	}
	return u, codes, nil
}

// ceremony stores invite hash and ID separately. inviteID is derived lazily
// from the hash via lookup to keep the struct simple.
func (c *ceremony) inviteID() string { return c.inviteIDValue }

// ---------------------------------------------------------------------------
// Recovery, security settings, sessions
// ---------------------------------------------------------------------------

// SecuritySummary is the response body for GET /api/v1/me/security.
type SecuritySummary struct {
	Passkeys          []PasskeyInfo `json:"passkeys"`
	TOTPEnabled       bool          `json:"totpEnabled"`
	RecoveryRemaining int           `json:"recoveryRemaining"`
	NeedsRebind       bool          `json:"needsRebind"`
	Sessions          []SessionInfo `json:"sessions"`
}

type PasskeyInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CreatedAt      string `json:"createdAt"`
	LastUsedAt     string `json:"lastUsedAt"`
	BackupEligible bool   `json:"backupEligible"`
}

type SessionInfo struct {
	ID         string `json:"id"`
	Current    bool   `json:"current"`
	CreatedAt  string `json:"createdAt"`
	LastSeenAt string `json:"lastSeenAt"`
	ExpiresAt  int64  `json:"expiresAt"`
	UserAgent  string `json:"userAgent"`
	IP         string `json:"ip"`
	Revoked    bool   `json:"revoked"`
}

func (s *Service) Security(ctx context.Context, userID, currentSessionID string, needsRebind bool) (*SecuritySummary, error) {
	passkeys, err := s.st.PasskeysByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := &SecuritySummary{Passkeys: make([]PasskeyInfo, 0, len(passkeys)), NeedsRebind: needsRebind}
	for _, p := range passkeys {
		out.Passkeys = append(out.Passkeys, PasskeyInfo{
			ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt,
			BackupEligible: p.BackupEligible,
		})
	}
	if totp, err := s.st.TOTPByUser(ctx, userID); err == nil && totp.Enabled {
		out.TOTPEnabled = true
	}
	if codes, err := s.st.RecoveryCodesByUser(ctx, userID); err == nil {
		for _, c := range codes {
			if c.UsedAt == "" {
				out.RecoveryRemaining++
			}
		}
	}
	sessions, err := s.st.SessionsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out.Sessions = make([]SessionInfo, 0, len(sessions))
	for _, sess := range sessions {
		out.Sessions = append(out.Sessions, SessionInfo{
			ID: sess.ID, Current: sess.ID == currentSessionID,
			CreatedAt: sess.CreatedAt, LastSeenAt: sess.LastSeenAt, ExpiresAt: sess.ExpiresAt,
			UserAgent: sess.UserAgent, IP: sess.IP, Revoked: sess.RevokedAt != "",
		})
	}
	return out, nil
}

func (s *Service) recoveryRemaining(ctx context.Context, userID string) int {
	codes, err := s.st.RecoveryCodesByUser(ctx, userID)
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range codes {
		if c.UsedAt == "" {
			n++
		}
	}
	return n
}

func (s *Service) hasCredential(ctx context.Context, userID string) (bool, error) {
	passkeys, err := s.st.PasskeysByUser(ctx, userID)
	if err != nil {
		return false, err
	}
	if len(passkeys) > 0 {
		return true, nil
	}
	if totp, err := s.st.TOTPByUser(ctx, userID); err == nil && totp.Enabled {
		return true, nil
	}
	return false, nil
}

// RegenerateRecoveryCodes replaces all recovery codes and returns new ones.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID, ip, ua string) ([]string, error) {
	codes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		hashes = append(hashes, s.recoveryHash(c))
	}
	if err := s.st.ReplaceRecoveryCodes(ctx, userID, hashes); err != nil {
		return nil, err
	}
	s.audit(ctx, userID, "", "recovery_regenerate", ip, ua, "")
	return codes, nil
}

// CompleteRebind finishes the forced recovery flow: a fresh credential must
// exist, recovery codes are re-issued and the session's needs_rebind flag is
// cleared.
func (s *Service) CompleteRebind(ctx context.Context, userID string, sess *store.UserSession, ip, ua string) ([]string, error) {
	if sess == nil || sess.UserID != userID || !sess.NeedsRebind {
		return nil, ErrBadRequest
	}
	ok, err := s.credentialBoundSince(ctx, userID, sess.CreatedAt)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoCredentials
	}
	if err := s.st.SetSessionNeedsRebind(ctx, sess.ID, false); err != nil {
		return nil, err
	}
	sess.NeedsRebind = false
	codes, err := s.RegenerateRecoveryCodes(ctx, userID, ip, ua)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, userID, "", "rebind_complete", ip, ua, "")
	return codes, nil
}

// credentialBoundSince reports whether a Passkey was added or TOTP was
// enabled/replaced at or after the given timestamp.
func (s *Service) credentialBoundSince(ctx context.Context, userID, since string) (bool, error) {
	sinceTime, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return false, nil
	}
	passkeys, err := s.st.PasskeysByUser(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, p := range passkeys {
		if t, err := time.Parse(time.RFC3339, p.CreatedAt); err == nil && !t.Before(sinceTime) {
			return true, nil
		}
	}
	if totp, err := s.st.TOTPByUser(ctx, userID); err == nil && totp.Enabled {
		if t, err := time.Parse(time.RFC3339, totp.UpdatedAt); err == nil && !t.Before(sinceTime) {
			return true, nil
		}
	}
	return false, nil
}

// ---------------------------------------------------------------------------
// Releases for handlers (used by CLI/main)
// ---------------------------------------------------------------------------

// ReleaseRecoveryCodes issues a fresh batch of recovery codes for a user,
// used by the offline CLI reset path.
func (s *Service) ReleaseRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	return s.RegenerateRecoveryCodes(ctx, userID, "cli", "")
}

// UserIDByUsername resolves a user id for CLI helpers.
func (s *Service) UserIDByUsername(ctx context.Context, username string) (string, error) {
	u, err := s.st.UserByUsername(ctx, username)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}

// NewUserForCLI creates a user without a credential (intended for bootstrap
// followed by recovery-code issuing or direct DB credential binding).
func (s *Service) NewUserForCLI(ctx context.Context, username string, isAdmin bool) (*store.User, error) {
	return s.st.CreateLocalUser(ctx, username, displayNameFor(username, ""), isAdmin)
}

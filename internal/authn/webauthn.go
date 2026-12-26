package authn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/store"
)

type webauthnRP struct {
	wa *webauthn.WebAuthn
}

func newWebAuthnRP(rpID, rpName string, origins []string) (*webauthnRP, error) {
	if strings.TrimSpace(rpID) == "" {
		return nil, errors.New("WebAuthn RPID is required")
	}
	if len(origins) == 0 {
		return nil, errors.New("WebAuthn RPOrigins is required")
	}
	cfg := &webauthn.Config{
		RPID:          rpID,
		RPDisplayName: rpName,
		RPOrigins:     origins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: 5 * time.Minute, TimeoutUVD: 5 * time.Minute},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: 5 * time.Minute, TimeoutUVD: 5 * time.Minute},
		},
	}
	wa, err := webauthn.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("initializing WebAuthn: %w", err)
	}
	return &webauthnRP{wa: wa}, nil
}

type webUser struct {
	id          []byte
	name        string
	displayName string
	creds       []webauthn.Credential
}

func (u *webUser) WebAuthnID() []byte                         { return u.id }
func (u *webUser) WebAuthnName() string                       { return u.name }
func (u *webUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *webUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// stableUserHandle derives a stable WebAuthn user handle from the immutable
// username, so registration and later logins agree on user.id.
func stableUserHandle(username string) []byte {
	sum := sha256.Sum256([]byte("mingyu-webauthn-user-v1\x00" + strings.ToLower(strings.TrimSpace(username))))
	return sum[:]
}

func buildWebUser(u *store.User, passkeys []store.Passkey) *webUser {
	wu := &webUser{
		id:          stableUserHandle(u.Username),
		name:        u.Username,
		displayName: u.DisplayName,
		creds:       make([]webauthn.Credential, 0, len(passkeys)),
	}
	if wu.displayName == "" {
		wu.displayName = u.Username
	}
	for _, p := range passkeys {
		wu.creds = append(wu.creds, credentialFromPasskey(p))
	}
	return wu
}

func credentialFromPasskey(p store.Passkey) webauthn.Credential {
	id, _ := base64.RawURLEncoding.DecodeString(p.CredentialID)
	aaguid, _ := hex.DecodeString(p.AAGUID)
	cred := webauthn.Credential{
		ID:        id,
		PublicKey: p.PublicKey,
		Flags: webauthn.CredentialFlags{
			UserPresent:    true,
			UserVerified:   true,
			BackupEligible: p.BackupEligible,
			BackupState:    p.BackupState,
		},
		Authenticator: webauthn.Authenticator{
			AAGUID:    aaguid,
			SignCount: uint32(p.SignCount),
		},
	}
	if p.Transports != "" {
		for _, t := range strings.Split(p.Transports, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				cred.Transport = append(cred.Transport, protocol.AuthenticatorTransport(t))
			}
		}
	}
	return cred
}

func passkeyFromCredential(userID string, cred *webauthn.Credential, name string) *store.Passkey {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Passkey"
	}
	if r := []rune(name); len(r) > 64 {
		name = string(r[:64])
	}
	transports := make([]string, 0, len(cred.Transport))
	for _, t := range cred.Transport {
		transports = append(transports, string(t))
	}
	now := store.Now()
	return &store.Passkey{
		ID:             store.NewID(),
		UserID:         userID,
		CredentialID:   base64.RawURLEncoding.EncodeToString(cred.ID),
		PublicKey:      cred.PublicKey,
		SignCount:      int64(cred.Authenticator.SignCount),
		AAGUID:         hex.EncodeToString(cred.Authenticator.AAGUID),
		Transports:     strings.Join(transports, ","),
		Name:           name,
		BackupEligible: cred.Flags.BackupEligible,
		BackupState:    cred.Flags.BackupState,
		CreatedAt:      now,
		LastUsedAt:     now,
	}
}

type ceremony struct {
	kind          string
	session       webauthn.SessionData
	inviteIDValue string
	inviteHash    string
	username      string
	displayName   string
	isAdmin       bool
	totpSecret    string
	userID        string
	expires       time.Time
}

func (s *Service) storeCeremony(c *ceremony) (string, error) {
	id, _, err := NewOpaqueToken(18)
	if err != nil {
		return "", err
	}
	s.ceremonyMu.Lock()
	defer s.ceremonyMu.Unlock()
	now := time.Now()
	for k, v := range s.ceremonies {
		if now.After(v.expires) {
			delete(s.ceremonies, k)
		}
	}
	for len(s.ceremonies) >= 4096 {
		for k := range s.ceremonies {
			delete(s.ceremonies, k)
			break
		}
	}
	s.ceremonies[id] = c
	return id, nil
}

func (s *Service) takeCeremony(id string, kinds ...string) (*ceremony, bool) {
	s.ceremonyMu.Lock()
	defer s.ceremonyMu.Unlock()
	c, ok := s.ceremonies[id]
	if !ok {
		return nil, false
	}
	delete(s.ceremonies, id)
	if time.Now().After(c.expires) {
		return nil, false
	}
	for _, k := range kinds {
		if c.kind == k {
			return c, true
		}
	}
	return nil, false
}

func credentialHTTPRequest(raw []byte) *http.Request {
	req, _ := http.NewRequest(http.MethodPost, "http://localhost/", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// PasskeyLoginStart is returned by POST /api/v1/auth/passkey/login/start.
type PasskeyLoginStart struct {
	ChallengeID string      `json:"challengeId"`
	PublicKey   interface{} `json:"publicKey"`
}

// StartPasskeyLogin begins a WebAuthn assertion. An empty username starts a
// client-side discoverable (usernameless) login so the authenticator can pick
// any Passkey bound to this RP ID.
func (s *Service) StartPasskeyLogin(ctx context.Context, username string) (*PasskeyLoginStart, error) {
	if s.wa == nil {
		return nil, ErrPasskeyUnavailable
	}
	username = strings.TrimSpace(username)
	if username == "" {
		assertion, session, err := s.wa.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
		if err != nil {
			return nil, err
		}
		id, err := s.storeCeremony(&ceremony{
			kind:    "login-passkey-discoverable",
			session: *session,
			expires: time.Now().Add(5 * time.Minute),
		})
		if err != nil {
			return nil, err
		}
		return &PasskeyLoginStart{ChallengeID: id, PublicKey: assertion.Response}, nil
	}
	u, err := s.st.UserByUsername(ctx, username)
	if err != nil {
		return nil, ErrInvalidCode
	}
	passkeys, err := s.st.PasskeysByUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if len(passkeys) == 0 {
		return nil, ErrInvalidCode
	}
	wu := buildWebUser(u, passkeys)
	assertion, session, err := s.wa.wa.BeginLogin(wu, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	id, err := s.storeCeremony(&ceremony{
		kind:    "login-passkey",
		session: *session,
		userID:  u.ID,
		expires: time.Now().Add(5 * time.Minute),
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyLoginStart{ChallengeID: id, PublicKey: assertion.Response}, nil
}

// FinishPasskeyLogin validates the assertion and returns the user. Both
// username-scoped and usernameless discoverable challenges are supported.
func (s *Service) FinishPasskeyLogin(ctx context.Context, challengeID string, credential []byte, ip, ua string) (*store.User, error) {
	cer, ok := s.takeCeremony(challengeID, "login-passkey", "login-passkey-discoverable")
	if !ok || len(credential) == 0 {
		return nil, ErrInvalidChallenge
	}
	var (
		u          *store.User
		cred       *webauthn.Credential
		err        error
		passkeyRow *store.Passkey
	)
	if cer.kind == "login-passkey-discoverable" {
		var matchedUser *store.User
		var matchedPasskey *store.Passkey
		handler := func(rawID, userHandle []byte) (webauthn.User, error) {
			credID := base64.RawURLEncoding.EncodeToString(rawID)
			pk, err := s.st.PasskeyByCredentialID(ctx, credID)
			if err != nil {
				return nil, ErrInvalidCode
			}
			user, err := s.st.UserByID(ctx, pk.UserID)
			if err != nil {
				return nil, ErrInvalidCode
			}
			if len(userHandle) == 0 || !bytes.Equal(userHandle, stableUserHandle(user.Username)) {
				return nil, ErrInvalidCode
			}
			passkeys, err := s.st.PasskeysByUser(ctx, user.ID)
			if err != nil {
				return nil, err
			}
			matchedUser = user
			matchedPasskey = pk
			return buildWebUser(user, passkeys), nil
		}
		_, cred, err = s.wa.wa.FinishPasskeyLogin(handler, cer.session, credentialHTTPRequest(credential))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidCode, err)
		}
		if matchedUser == nil {
			return nil, ErrInvalidCode
		}
		u = matchedUser
		passkeyRow = matchedPasskey
	} else {
		u, err = s.st.UserByID(ctx, cer.userID)
		if err != nil {
			return nil, ErrInvalidCode
		}
		passkeys, err := s.st.PasskeysByUser(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		wu := buildWebUser(u, passkeys)
		cred, err = s.wa.wa.FinishLogin(wu, cer.session, credentialHTTPRequest(credential))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidCode, err)
		}
		credID := base64.RawURLEncoding.EncodeToString(cred.ID)
		for i := range passkeys {
			if passkeys[i].CredentialID == credID {
				passkeyRow = &passkeys[i]
				break
			}
		}
	}
	if cred == nil || u == nil {
		return nil, ErrInvalidCode
	}
	if passkeyRow != nil {
		if cred.Authenticator.CloneWarning && s.log != nil {
			s.log.Warn("passkey signature counter did not advance", "user", u.Username, "passkey", passkeyRow.ID)
		}
		if err := s.st.UpdatePasskeyUsage(ctx, passkeyRow.ID, int64(cred.Authenticator.SignCount), store.Now()); err != nil && s.log != nil {
			s.log.Warn("update passkey usage", "passkey", passkeyRow.ID, "err", err)
		}
	}
	s.audit(ctx, u.ID, u.Username, "login_passkey", ip, ua, "")
	return u, nil
}

// StartAddPasskey begins adding a Passkey to an authenticated user.
func (s *Service) StartAddPasskey(ctx context.Context, user *store.User) (string, interface{}, error) {
	if s.wa == nil {
		return "", nil, ErrPasskeyUnavailable
	}
	passkeys, err := s.st.PasskeysByUser(ctx, user.ID)
	if err != nil {
		return "", nil, err
	}
	wu := buildWebUser(user, passkeys)
	creation, session, err := s.wa.wa.BeginRegistration(wu)
	if err != nil {
		return "", nil, err
	}
	id, err := s.storeCeremony(&ceremony{
		kind:    "add-passkey",
		session: *session,
		userID:  user.ID,
		expires: time.Now().Add(5 * time.Minute),
	})
	if err != nil {
		return "", nil, err
	}
	return id, creation.Response, nil
}

// FinishAddPasskey verifies the attestation and stores the new Passkey.
func (s *Service) FinishAddPasskey(ctx context.Context, user *store.User, challengeID string, credential []byte, name, ip, ua string) (*store.Passkey, error) {
	cer, ok := s.takeCeremony(challengeID, "add-passkey")
	if !ok || len(credential) == 0 || cer.userID != user.ID {
		return nil, ErrInvalidChallenge
	}
	passkeys, err := s.st.PasskeysByUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	wu := buildWebUser(user, passkeys)
	cred, err := s.wa.wa.FinishRegistration(wu, cer.session, credentialHTTPRequest(credential))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCode, err)
	}
	p := passkeyFromCredential(user.ID, cred, name)
	if err := s.st.CreatePasskey(ctx, p); err != nil {
		return nil, err
	}
	s.audit(ctx, user.ID, user.Username, "passkey_add", ip, ua, p.ID)
	return p, nil
}

// DeletePasskey removes a Passkey unless it would leave the account with no
// credential and no recovery codes.
func (s *Service) DeletePasskey(ctx context.Context, user *store.User, id, ip, ua string) error {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	passkeys, err := s.st.PasskeysByUser(ctx, user.ID)
	if err != nil {
		return err
	}
	found := false
	for _, p := range passkeys {
		if p.ID == id {
			found = true
			break
		}
	}
	if !found {
		return store.ErrNotFound
	}
	totpEnabled := false
	if t, err := s.st.TOTPByUser(ctx, user.ID); err == nil && t.Enabled {
		totpEnabled = true
	}
	if len(passkeys) <= 1 && !totpEnabled && s.recoveryRemaining(ctx, user.ID) == 0 {
		return ErrLastCredential
	}
	if err := s.st.DeletePasskey(ctx, user.ID, id); err != nil {
		return err
	}
	s.audit(ctx, user.ID, user.Username, "passkey_delete", ip, ua, id)
	return nil
}

// StartTOTPSetup generates a pending TOTP secret (encrypted at rest).
func (s *Service) StartTOTPSetup(ctx context.Context, user *store.User) (*TOTPSetup, error) {
	if t, err := s.st.TOTPByUser(ctx, user.ID); err == nil && t.Enabled {
		return nil, ErrAlreadyEnabled
	}
	secret, err := GenerateTOTPSecret()
	if err != nil {
		return nil, err
	}
	enc, err := auth.Encrypt(s.tokenKey, secret)
	if err != nil {
		return nil, err
	}
	if err := s.st.UpsertTOTP(ctx, user.ID, enc, false); err != nil {
		return nil, err
	}
	return &TOTPSetup{Secret: secret, OTPAuthURI: TOTPURI(s.cfg.Auth.RPName, user.Username, secret)}, nil
}

// EnableTOTP verifies the first code and activates TOTP.
func (s *Service) EnableTOTP(ctx context.Context, user *store.User, code, ip, ua string) error {
	totp, err := s.st.TOTPByUser(ctx, user.ID)
	if err != nil {
		return ErrInvalidCode
	}
	if totp.Enabled {
		return ErrAlreadyEnabled
	}
	secret, err := auth.Decrypt(s.tokenKey, totp.SecretEnc)
	if err != nil {
		return err
	}
	step, ok := ValidateTOTP(secret, code, time.Now())
	if !ok {
		return ErrInvalidCode
	}
	if err := s.st.SetTOTPEnabled(ctx, user.ID, true, step); err != nil {
		return err
	}
	s.audit(ctx, user.ID, user.Username, "totp_enable", ip, ua, "")
	return nil
}

// DisableTOTP removes TOTP unless it is the last credential with no recovery codes.
func (s *Service) DisableTOTP(ctx context.Context, user *store.User, ip, ua string) error {
	return s.disableTOTP(ctx, user, false, ip, ua)
}

// DisableTOTPForRebind removes TOTP during the forced rebind flow, where the
// user already authenticated with a recovery code and will enroll a fresh
// credential before the session is released.
func (s *Service) DisableTOTPForRebind(ctx context.Context, user *store.User, ip, ua string) error {
	return s.disableTOTP(ctx, user, true, ip, ua)
}

func (s *Service) disableTOTP(ctx context.Context, user *store.User, forRebind bool, ip, ua string) error {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	totp, err := s.st.TOTPByUser(ctx, user.ID)
	if err != nil {
		return store.ErrNotFound
	}
	if !totp.Enabled {
		return nil
	}
	if !forRebind {
		passkeys, err := s.st.PasskeysByUser(ctx, user.ID)
		if err != nil {
			return err
		}
		if len(passkeys) == 0 && s.recoveryRemaining(ctx, user.ID) == 0 {
			return ErrLastCredential
		}
	}
	if err := s.st.DeleteTOTP(ctx, user.ID); err != nil {
		return err
	}
	s.audit(ctx, user.ID, user.Username, "totp_disable", ip, ua, "")
	return nil
}

// LoginTOTP validates username and a TOTP code and returns the user.
func (s *Service) LoginTOTP(ctx context.Context, username, code, ip, ua string) (*store.User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, ErrBadRequest
	}
	u, err := s.st.UserByUsername(ctx, username)
	if err != nil {
		return nil, ErrInvalidCode
	}
	totp, err := s.st.TOTPByUser(ctx, u.ID)
	if err != nil || !totp.Enabled {
		return nil, ErrInvalidCode
	}
	secret, err := auth.Decrypt(s.tokenKey, totp.SecretEnc)
	if err != nil {
		return nil, ErrInvalidCode
	}
	step, ok := ValidateTOTP(secret, code, time.Now())
	if !ok {
		return nil, ErrInvalidCode
	}
	consumed, err := s.st.ConsumeTOTPStep(ctx, u.ID, step)
	if err != nil {
		return nil, err
	}
	if !consumed {
		return nil, ErrInvalidCode
	}
	s.audit(ctx, u.ID, u.Username, "login_totp", ip, ua, "")
	return u, nil
}

// LoginRecovery consumes a one-time recovery code and returns the user.
func (s *Service) LoginRecovery(ctx context.Context, username, code, ip, ua string) (*store.User, error) {
	username = strings.TrimSpace(username)
	code = strings.TrimSpace(code)
	if username == "" || code == "" {
		return nil, ErrBadRequest
	}
	u, err := s.st.UserByUsername(ctx, username)
	if err != nil {
		return nil, ErrInvalidCode
	}
	ok, err := s.st.ConsumeRecoveryCode(ctx, u.ID, s.recoveryHash(code))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrInvalidCode
	}
	s.audit(ctx, u.ID, u.Username, "login_recovery", ip, ua, "")
	return u, nil
}

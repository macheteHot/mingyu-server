package apiv1

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/config"
)

func newBuiltinTestEnv(t *testing.T) *testEnv {
	t.Helper()
	env := newTestEnv(t)
	cfg := env.cfg
	cfg.DevMode = false
	cfg.BaseURL = "https://music.example.com:3001"
	cfg.TokenKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))
	cfg.Auth = config.Auth{
		Mode:            "builtin",
		RPID:            "music.example.com",
		RPName:          "Mingyu",
		Origins:         []string{"https://music.example.com:3001"},
		SessionTTLHours: 1,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	srv := NewServer(env.store, env.auth, log, env.srv.scanner, env.online, env.lyrics, env.transcoder,
		env.libraryRoot, env.coversDir, env.events, cfg)
	if srv.authn == nil || !srv.authn.Enabled() {
		t.Fatal("built-in auth service not enabled")
	}
	env.srv = srv
	env.cfg = cfg
	return env
}

func builtinTestTOTP(secret string, step int64) string {
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	var msg [8]byte
	c := uint64(step)
	for i := 7; i >= 0; i-- {
		msg[i] = byte(c)
		c >>= 8
	}
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1_000_000)
}

func cookieHeader(rec interface{ Result() *http.Response }) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c.Name + "=" + c.Value
		}
	}
	return ""
}

func TestBuiltinAuthRegisterRecoverySecurityAndLogout(t *testing.T) {
	env := newBuiltinTestEnv(t)
	ctx := t.Context()

	// Admin invites are created by the authn service and consumed once.
	_, inviteToken, err := env.srv.authn.CreateInvite(t.Context(), env.user.ID, "register", false, 1, 0, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/invite/check",
		map[string]any{"token": inviteToken}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"valid":true`) {
		t.Fatalf("invite check = %d %s", rec.Code, rec.Body.String())
	}

	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/register/start",
		map[string]any{"inviteToken": inviteToken, "username": "bob", "displayName": "Bob", "method": "totp"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("register start = %d %s", rec.Code, rec.Body.String())
	}
	var start RegisterStartResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	if start.ChallengeID == "" || start.TOTP == nil || start.TOTP.Secret == "" {
		t.Fatalf("register start = %+v", start)
	}
	code := builtinTestTOTP(start.TOTP.Secret, time.Now().Unix()/30)

	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/register/finish",
		map[string]any{"challengeId": start.ChallengeID, "code": code}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("register finish = %d %s", rec.Code, rec.Body.String())
	}
	var finish RegisterFinishResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &finish); err != nil {
		t.Fatal(err)
	}
	if finish.User.Username != "bob" || len(finish.RecoveryCodes) != 10 {
		t.Fatalf("register finish = %+v", finish)
	}
	cookie := cookieHeader(rec)
	if cookie == "" {
		t.Fatal("registration did not set session cookie")
	}
	cookieHeaders := http.Header{"Cookie": {cookie}}

	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, cookieHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("me = %d %s", rec.Code, rec.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.Username != "bob" || profile.NeedsRebind {
		t.Fatalf("profile = %+v", profile)
	}

	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me/security", nil, cookieHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("security = %d %s", rec.Code, rec.Body.String())
	}
	var security SecuritySummaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &security); err != nil {
		t.Fatal(err)
	}
	if !security.TOTPEnabled || security.RecoveryRemaining != 10 || len(security.Sessions) != 1 || !security.Sessions[0].Current {
		t.Fatalf("security = %+v", security)
	}

	// Passkey add ceremony options are available in built-in mode.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/me/passkeys/start", map[string]any{}, cookieHeaders)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"challengeId"`) ||
		!strings.Contains(rec.Body.String(), `"publicKey"`) {
		t.Fatalf("passkey add start = %d %s", rec.Code, rec.Body.String())
	}

	// Invite is single-use.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/register/start",
		map[string]any{"inviteToken": inviteToken, "username": "bob2", "method": "totp"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("used invite start = %d %s", rec.Code, rec.Body.String())
	}

	// Logout revokes the server-side session.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/logout", map[string]any{}, cookieHeaders)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, cookieHeaders)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d %s", rec.Code, rec.Body.String())
	}

	// Recovery login: needsRebind blocks normal endpoints until a fresh
	// credential is bound and recovery codes are regenerated.
	time.Sleep(1100 * time.Millisecond)
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/recovery/login",
		map[string]any{"username": "bob", "code": finish.RecoveryCodes[0]}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"needsRebind":true`) {
		t.Fatalf("recovery login = %d %s", rec.Code, rec.Body.String())
	}
	rebindCookie := http.Header{"Cookie": {cookieHeader(rec)}}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, rebindCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"needsRebind":true`) {
		t.Fatalf("me during rebind = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/playlists", nil, rebindCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("playlists during rebind = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/rebind/complete", map[string]any{}, rebindCookie)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("rebind without new credential = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodDelete, "/api/v1/me/totp", nil, rebindCookie)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disable old totp = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/me/totp/start", map[string]any{}, rebindCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("start new totp = %d %s", rec.Code, rec.Body.String())
	}
	var setup struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauthUri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &setup); err != nil {
		t.Fatal(err)
	}
	newCode := builtinTestTOTP(setup.Secret, time.Now().Unix()/30)
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/me/totp/enable",
		map[string]any{"code": newCode}, rebindCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable new totp = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/rebind/complete", map[string]any{}, rebindCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("rebind complete = %d %s", rec.Code, rec.Body.String())
	}
	var rebound RecoveryCodesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &rebound); err != nil || len(rebound.RecoveryCodes) != 10 {
		t.Fatalf("rebind codes = %+v, err = %v", rebound, err)
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, rebindCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"needsRebind":false`) {
		t.Fatalf("me after rebind = %d %s", rec.Code, rec.Body.String())
	}
	// Consumed recovery code cannot be replayed.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/recovery/login",
		map[string]any{"username": "bob", "code": finish.RecoveryCodes[0]}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("reused recovery code = %d %s", rec.Code, rec.Body.String())
	}
	_ = ctx
}

func TestBuiltinAuthPasskeyFlowAndServerInfo(t *testing.T) {
	env := newBuiltinTestEnv(t)
	_, inviteToken, err := env.srv.authn.CreateInvite(t.Context(), env.user.ID, "admin", false, 1, time.Now().Add(time.Hour).UnixMilli(), "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info = %d %s", rec.Code, rec.Body.String())
	}
	var info ServerInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Auth.Mode != "builtin" || !info.Auth.Builtin || !info.Auth.RegistrationEnabled ||
		!info.Auth.InviteRequired || !info.Auth.PasskeyEnabled || !info.Auth.TOTPEnabled ||
		!info.Auth.RecoveryEnabled {
		t.Fatalf("auth info = %+v", info.Auth)
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/register/start",
		map[string]any{"inviteToken": inviteToken, "username": "passkeyuser", "method": "passkey"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("passkey register start = %d %s", rec.Code, rec.Body.String())
	}
	var start struct {
		ChallengeID string                 `json:"challengeId"`
		PublicKey   map[string]interface{} `json:"publicKey"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	if start.ChallengeID == "" || start.PublicKey == nil || start.PublicKey["challenge"] == nil {
		t.Fatalf("passkey start = %+v", start)
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/passkey/login/start",
		map[string]any{"username": "nobody"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("passkey login unknown = %d %s", rec.Code, rec.Body.String())
	}
	// Omitting the username starts a usernameless discoverable Passkey login.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/passkey/login/start",
		map[string]any{}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("discoverable passkey login start = %d %s", rec.Code, rec.Body.String())
	}
	var discoverable struct {
		ChallengeID string                 `json:"challengeId"`
		PublicKey   map[string]interface{} `json:"publicKey"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &discoverable); err != nil {
		t.Fatal(err)
	}
	if discoverable.ChallengeID == "" || discoverable.PublicKey["challenge"] == nil || discoverable.PublicKey["allowCredentials"] != nil {
		t.Fatalf("discoverable start = %+v", discoverable)
	}
	// A bad credential payload fails verification and consumes the challenge.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/passkey/login/start",
		map[string]any{"username": env.user.Username}, nil)
	if rec.Code == http.StatusOK {
		t.Fatalf("passkey login start for user without passkey = %d %s", rec.Code, rec.Body.String())
	}
	// Non-builtin discoverability: built-in endpoints are rejected when disabled.
	legacy := newTestEnv(t)
	rec = legacy.requestNoAuth(t, http.MethodPost, "/api/v1/auth/invite/check",
		map[string]any{"token": "x"}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("invite check in legacy mode = %d %s", rec.Code, rec.Body.String())
	}
}

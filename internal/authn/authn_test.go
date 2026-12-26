package authn

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/macheteHot/mingyu-server/internal/auth"
	"github.com/macheteHot/mingyu-server/internal/config"
	"github.com/macheteHot/mingyu-server/internal/store"
)

func testConfig() config.Config {
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	return config.Config{
		TokenKey:      key,
		SessionSecret: "test-session-secret-for-authn",
		BaseURL:       "http://localhost:4533",
		Auth: config.Auth{
			Mode:            "builtin",
			RPID:            "localhost",
			RPName:          "Mingyu Test",
			Origins:         []string{"http://localhost:4533"},
			SessionTTLHours: 1,
		},
	}
}

func newTestService(t *testing.T) (*Service, *store.Store, *store.User) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := testConfig()
	svc, err := New(st, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateLocalUser(t.Context(), "admin", "Admin", true)
	if err != nil {
		t.Fatal(err)
	}
	return svc, st, admin
}

func totpForTest(secret string, step int64) string {
	key, _ := b32.DecodeString(secret)
	return totpCode(key, uint64(step))
}

func TestTOTPAndRecoveryCodeHelpers(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	step := now.Unix() / totpPeriod
	code := totpForTest(secret, step)
	matched, ok := ValidateTOTP(secret, code, now)
	if !ok || matched != step {
		t.Fatalf("ValidateTOTP = %d, %v; want %d, true", matched, ok, step)
	}
	if _, ok := ValidateTOTP(secret, "000000", now); ok && code != "000000" {
		t.Fatal("wrong TOTP code accepted")
	}
	codes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil || len(codes) != RecoveryCodeCount {
		t.Fatalf("codes = %v, err = %v", codes, err)
	}
	if codes[0] == codes[1] {
		t.Fatal("duplicate recovery codes")
	}
	if NormalizeRecoveryCode(" abcd-efgh ") != "ABCDEFGH" {
		t.Fatalf("normalized = %q", NormalizeRecoveryCode(" abcd-efgh "))
	}
	if HashRecoveryCode("ABCD-EFGH") != HashRecoveryCode("abcdefgh") {
		t.Fatal("recovery hash is not normalized")
	}
}

func TestRegisterWithTOTPLoginRecoveryAndRebind(t *testing.T) {
	svc, st, admin := newTestService(t)
	ctx := context.Background()

	inv, inviteToken, err := svc.CreateInvite(ctx, admin.ID, "register", false, 1, 0, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if inv == nil || inviteToken == "" {
		t.Fatal("invite not created")
	}
	start, err := svc.StartRegistration(ctx, inviteToken, "alice", "Alice", "totp")
	if err != nil {
		t.Fatal(err)
	}
	if start.TOTP == nil || start.TOTP.Secret == "" || start.TOTP.OTPAuthURI == "" {
		t.Fatalf("registration start = %+v", start)
	}
	code := totpForTest(start.TOTP.Secret, time.Now().Unix()/totpPeriod)
	u, codes, err := svc.FinishRegistration(ctx, start.ChallengeID, nil, code)
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "alice" || len(codes) != RecoveryCodeCount {
		t.Fatalf("user=%+v codes=%d", u, len(codes))
	}
	if _, err := svc.CheckInvite(ctx, inviteToken); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("used invite check err = %v, want ErrInvalidInvite", err)
	}
	if _, err := svc.StartRegistration(ctx, inviteToken, "bob", "Bob", "totp"); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("used invite start err = %v, want ErrInvalidInvite", err)
	}

	// Reuse of the registration TOTP code is rejected by last_used_step.
	if _, err := svc.LoginTOTP(ctx, "alice", code, "127.0.0.1", "test"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("replayed TOTP login err = %v, want ErrInvalidCode", err)
	}
	nextCode := totpForTest(start.TOTP.Secret, time.Now().Unix()/totpPeriod+1)
	if _, err := svc.LoginTOTP(ctx, "alice", nextCode, "127.0.0.1", "test"); err != nil {
		t.Fatalf("next TOTP login err = %v", err)
	}

	// Session cookie roundtrip and revocation.
	raw, expires, err := svc.CreateSession(ctx, u.ID, "ua", "127.0.0.1", false)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	svc.SetSessionCookie(rec, raw, expires)
	cookie := rec.Result().Cookies()[0]
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.AddCookie(cookie)
	got, sess, err := svc.AuthenticateRequest(ctx, req)
	if err != nil || got.ID != u.ID || sess.NeedsRebind {
		t.Fatalf("AuthenticateRequest = %v, %+v, %v", got, sess, err)
	}
	if err := svc.RevokeCurrentSession(ctx, req, u.ID, httptest.NewRecorder()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.AuthenticateRequest(ctx, req); !errors.Is(err, ErrNoSession) {
		t.Fatalf("after revoke err = %v, want ErrNoSession", err)
	}

	// Recovery login forces rebind and cannot finish until a new credential is bound.
	time.Sleep(1100 * time.Millisecond)
	ru, err := svc.LoginRecovery(ctx, "alice", codes[0], "127.0.0.1", "test")
	if err != nil || ru.ID != u.ID {
		t.Fatalf("LoginRecovery = %v, %v", ru, err)
	}
	raw2, expires2, err := svc.CreateSession(ctx, u.ID, "ua", "127.0.0.1", true)
	if err != nil {
		t.Fatal(err)
	}
	rec2 := httptest.NewRecorder()
	svc.SetSessionCookie(rec2, raw2, expires2)
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/me/security", nil)
	req2.AddCookie(rec2.Result().Cookies()[0])
	_, sess2, err := svc.AuthenticateRequest(ctx, req2)
	if err != nil || !sess2.NeedsRebind {
		t.Fatalf("session after recovery = %+v, err = %v", sess2, err)
	}
	if _, err := svc.CompleteRebind(ctx, u.ID, sess2, "127.0.0.1", "test"); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("CompleteRebind without new credential err = %v, want ErrNoCredentials", err)
	}
	if err := svc.DisableTOTP(ctx, u, "127.0.0.1", "test"); err != nil {
		t.Fatalf("DisableTOTP: %v", err)
	}
	setup, err := svc.StartTOTPSetup(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	setupCode := totpForTest(setup.Secret, time.Now().Unix()/totpPeriod)
	if err := svc.EnableTOTP(ctx, u, setupCode, "127.0.0.1", "test"); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	newCodes, err := svc.CompleteRebind(ctx, u.ID, sess2, "127.0.0.1", "test")
	if err != nil || len(newCodes) != RecoveryCodeCount {
		t.Fatalf("CompleteRebind = %v, %v", newCodes, err)
	}
	_, sess2Again, err := svc.AuthenticateRequest(ctx, req2)
	if err != nil || sess2Again.NeedsRebind {
		t.Fatalf("session after rebind = %+v, err = %v", sess2Again, err)
	}
	// Consumed recovery code stays invalid; unused old codes were replaced.
	if _, err := svc.LoginRecovery(ctx, "alice", codes[0], "127.0.0.1", "test"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("consumed recovery code err = %v", err)
	}
	if _, err := svc.LoginRecovery(ctx, "alice", codes[1], "127.0.0.1", "test"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("old regen recovery code err = %v", err)
	}
	// All sessions create audit rows.
	audits, err := st.SessionsByUser(ctx, u.ID)
	if err != nil || len(audits) == 0 {
		t.Fatalf("sessions = %v, err = %v", audits, err)
	}
}

func TestPasskeyStartAndLastCredentialProtection(t *testing.T) {
	svc, st, admin := newTestService(t)
	ctx := context.Background()
	_, inviteToken, err := svc.CreateInvite(ctx, admin.ID, "register", false, 1, 0, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	start, err := svc.StartRegistration(ctx, inviteToken, "carol", "Carol", "passkey")
	if err != nil {
		t.Fatal(err)
	}
	if start.PublicKey == nil {
		t.Fatal("passkey registration options missing")
	}
	if _, err := svc.StartPasskeyLogin(ctx, "carol"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("passkey login before registration err = %v", err)
	}
	// Empty username starts a discoverable/usernameless assertion (no allow list).
	discoverable, err := svc.StartPasskeyLogin(ctx, "   ")
	if err != nil {
		t.Fatalf("discoverable passkey start: %v", err)
	}
	options, ok := discoverable.PublicKey.(protocol.PublicKeyCredentialRequestOptions)
	if !ok || len(options.Challenge) == 0 || len(options.AllowedCredentials) != 0 {
		t.Fatalf("discoverable options = %#v", discoverable.PublicKey)
	}
	if _, err := svc.FinishPasskeyLogin(ctx, discoverable.ChallengeID, []byte(`{}`), "127.0.0.1", "test"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("discoverable finish with bad credential err = %v, want ErrInvalidCode", err)
	}
	// A still-valid invite cannot be used with a taken username.
	_, inviteToken2, err := svc.CreateInvite(ctx, admin.ID, "admin", true, 1, time.Now().Add(time.Hour).UnixMilli(), "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartRegistration(ctx, inviteToken2, "admin", "", "totp"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("taken username err = %v", err)
	}
	// Deleting the last Passkey with no other credential or recovery is refused.
	u, err := st.CreateLocalUser(ctx, "dave", "Dave", false)
	if err != nil {
		t.Fatal(err)
	}
	p := &store.Passkey{
		ID: store.NewID(), UserID: u.ID, CredentialID: "cred-1",
		PublicKey: []byte{1, 2, 3}, CreatedAt: store.Now(), LastUsedAt: store.Now(),
	}
	if err := st.CreatePasskey(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeletePasskey(ctx, u, p.ID, "127.0.0.1", "test"); !errors.Is(err, ErrLastCredential) {
		t.Fatalf("delete last passkey err = %v, want ErrLastCredential", err)
	}
	if _, err := svc.RegenerateRecoveryCodes(ctx, u.ID, "127.0.0.1", "test"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeletePasskey(ctx, u, p.ID, "127.0.0.1", "test"); err != nil {
		t.Fatalf("delete passkey with recovery codes: %v", err)
	}
}

func TestDisableTOTPForRebindWithNoRecoveryLeft(t *testing.T) {
	svc, st, admin := newTestService(t)
	ctx := context.Background()
	u, err := st.CreateLocalUser(ctx, "solo", "Solo", false)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	enc, err := auth.Encrypt(testConfig().TokenBytes(), secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTOTP(ctx, u.ID, enc, true); err != nil {
		t.Fatal(err)
	}
	if err := svc.DisableTOTP(ctx, u, "127.0.0.1", "test"); !errors.Is(err, ErrLastCredential) {
		t.Fatalf("normal DisableTOTP err = %v, want ErrLastCredential", err)
	}
	if err := svc.DisableTOTPForRebind(ctx, u, "127.0.0.1", "test"); err != nil {
		t.Fatalf("DisableTOTPForRebind: %v", err)
	}
	_ = admin
}

func TestInviteAdminPurposeAndSessionListing(t *testing.T) {
	svc, st, admin := newTestService(t)
	ctx := context.Background()
	inv, token, err := svc.CreateInvite(ctx, admin.ID, "admin", false, 2, 0, "127.0.0.1", "test")
	if err != nil || inv == nil || token == "" {
		t.Fatalf("CreateInvite = %v, %v", inv, err)
	}
	if !inv.IsAdmin || inv.Purpose != "admin" {
		t.Fatalf("invite = %+v", inv)
	}
	checked, err := svc.CheckInvite(ctx, token)
	if err != nil || checked.ID != inv.ID {
		t.Fatalf("CheckInvite = %v, %v", checked, err)
	}
	list, err := svc.ListInvites(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListInvites = %v, %v", list, err)
	}
	if err := svc.RevokeInvite(ctx, inv.ID, admin.ID, "127.0.0.1", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckInvite(ctx, token); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("revoked invite err = %v", err)
	}
	// Session list flags current session.
	u, err := st.CreateLocalUser(ctx, "erin", "Erin", false)
	if err != nil {
		t.Fatal(err)
	}
	raw, expires, err := svc.CreateSession(ctx, u.ID, "ua", "1.2.3.4", false)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	svc.SetSessionCookie(rec, raw, expires)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/security", nil)
	req.AddCookie(rec.Result().Cookies()[0])
	_, sess, err := svc.AuthenticateRequest(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := svc.Security(ctx, u.ID, sess.ID, false)
	if err != nil || len(summary.Sessions) != 1 || !summary.Sessions[0].Current {
		t.Fatalf("security = %+v, err = %v", summary, err)
	}
	if err := svc.RevokeOtherSessions(ctx, req, u.ID); err != nil {
		t.Fatal(err)
	}
	if len(summary.Passkeys) != 0 {
		t.Fatalf("unexpected passkeys: %+v", summary.Passkeys)
	}
}

func TestSessionSlidesOnActivityAndRefreshesCookie(t *testing.T) {
	svc, st, user := newTestService(t)
	ctx := context.Background()

	raw, expires, err := svc.CreateSession(ctx, user.ID, "ua", "127.0.0.1", false)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.SessionByTokenHash(ctx, HashToken(raw))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	svc.SetSessionCookie(rec, raw, expires)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.AddCookie(rec.Result().Cookies()[0])

	// A fresh session within the touch interval does not rewrite the cookie.
	out := httptest.NewRecorder()
	if _, got, err := svc.AuthenticateRequestWithWriter(ctx, req, out); err != nil || got.ExpiresAt != sess.ExpiresAt {
		t.Fatalf("fresh session = %+v, %v", got, err)
	}
	if len(out.Result().Cookies()) != 0 {
		t.Fatalf("fresh session unexpectedly refreshed cookie: %v", out.Result().Cookies())
	}

	// Simulate a near-expiry session last seen more than five minutes ago.
	oldSeen := time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	oldExpires := time.Now().Add(time.Minute).Unix()
	if err := st.TouchSession(ctx, sess.ID, oldSeen, oldExpires); err != nil {
		t.Fatal(err)
	}
	out = httptest.NewRecorder()
	gotUser, gotSess, err := svc.AuthenticateRequestWithWriter(ctx, req, out)
	if err != nil || gotUser.ID != user.ID {
		t.Fatalf("sliding auth = %+v, %v", gotUser, err)
	}
	wantMin := time.Now().Add(59 * time.Minute).Unix()
	if gotSess.ExpiresAt < wantMin || gotSess.ExpiresAt > time.Now().Add(61*time.Minute).Unix() {
		t.Fatalf("renewed expiry = %d, want ~1h from now", gotSess.ExpiresAt)
	}
	if gotSess.LastSeenAt == oldSeen {
		t.Fatal("lastSeenAt was not updated")
	}
	refreshed := false
	for _, c := range out.Result().Cookies() {
		if c.Name == SessionCookieName && c.Value != "" && time.Until(c.Expires) > 30*time.Minute {
			refreshed = true
		}
	}
	if !refreshed {
		t.Fatalf("sliding auth did not refresh cookie: %v", out.Header().Values("Set-Cookie"))
	}
	stored, err := st.SessionByTokenHash(ctx, HashToken(raw))
	if err != nil || stored.ExpiresAt != gotSess.ExpiresAt {
		t.Fatalf("stored session = %+v, %v", stored, err)
	}

	// A session past its expiry is still rejected.
	if err := st.TouchSession(ctx, sess.ID, oldSeen, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.AuthenticateRequestWithWriter(ctx, req, httptest.NewRecorder()); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expired session err = %v, want ErrNoSession", err)
	}
}

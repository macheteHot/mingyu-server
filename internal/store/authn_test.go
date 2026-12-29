package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestCreateLocalUser(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)

	alice, err := st.CreateLocalUser(ctx, "alice", "Alice", true)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if alice.ID == "" || alice.Username != "alice" || alice.DisplayName != "Alice" ||
		!alice.IsAdmin || alice.CreatedAt == "" || alice.LastLoginAt == "" {
		t.Fatalf("unexpected user: %+v", alice)
	}
	if _, err := st.CreateLocalUser(ctx, "ALICE", "Other", false); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate username error = %v, want ErrUsernameTaken", err)
	}
	bob, err := st.CreateLocalUser(ctx, "bob", "Bob", false)
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	if bob.IsAdmin {
		t.Fatalf("bob should not be admin: %+v", bob)
	}
}

func TestAuthInvites(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	owner, err := st.CreateLocalUser(ctx, "owner", "Owner", true)
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateLocalUser(ctx, "user", "User", false)
	if err != nil {
		t.Fatal(err)
	}

	future := nowMillis() + 3600*1000
	invs := []*AuthInvite{
		{TokenHash: "h1", CreatedBy: owner.ID, Purpose: "register", IsAdmin: true, ExpiresAt: future, MaxUses: 2, CreatedAt: "2026-01-01T00:00:00Z"},
		{TokenHash: "h2", CreatedBy: owner.ID, ExpiresAt: future, MaxUses: 0, CreatedAt: "2026-01-02T00:00:00Z"},
		{TokenHash: "h3", CreatedBy: owner.ID, ExpiresAt: nowMillis() - 3600*1000, MaxUses: 1, CreatedAt: "2026-01-03T00:00:00Z"},
	}
	for _, inv := range invs {
		if err := st.CreateInvite(ctx, inv); err != nil {
			t.Fatalf("create invite %s: %v", inv.TokenHash, err)
		}
		if inv.ID == "" {
			t.Fatalf("invite id not filled")
		}
	}
	if invs[1].Purpose != "register" {
		t.Fatalf("default purpose = %q", invs[1].Purpose)
	}

	listed, err := st.ListInvites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 3 || listed[0].TokenHash != "h3" || listed[1].TokenHash != "h2" || listed[2].TokenHash != "h1" {
		t.Fatalf("list invites order = %+v", listed)
	}
	if !listed[2].IsAdmin || listed[2].MaxUses != 2 {
		t.Fatalf("listed invite fields = %+v", listed[2])
	}

	got, err := st.InviteByHash(ctx, "h1")
	if err != nil {
		t.Fatalf("invite by hash: %v", err)
	}
	if got.ID != invs[0].ID || !got.IsAdmin || got.Purpose != "register" {
		t.Fatalf("invite by hash = %+v", got)
	}
	if _, err := st.InviteByHash(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing invite err = %v", err)
	}

	// Two allowed uses, then exhausted.
	if err := st.ConsumeInvite(ctx, invs[0].ID, user.ID); err != nil {
		t.Fatalf("consume 1: %v", err)
	}
	if err := st.ConsumeInvite(ctx, invs[0].ID, user.ID); err != nil {
		t.Fatalf("consume 2: %v", err)
	}
	if err := st.ConsumeInvite(ctx, invs[0].ID, user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("consume exhausted err = %v", err)
	}
	got, err = st.InviteByHash(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Uses != 2 || got.UsedBy != user.ID || got.UsedAt == "" {
		t.Fatalf("consumed invite = %+v", got)
	}
	listed, err = st.ListInvites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var consumed *AuthInvite
	for i := range listed {
		if listed[i].TokenHash == "h1" {
			consumed = &listed[i]
			break
		}
	}
	if consumed == nil || consumed.UsedBy != user.ID || consumed.UsedByName != user.Username {
		t.Fatalf("listed consumed invite = %+v", consumed)
	}

	// Unlimited uses.
	for i := 0; i < 3; i++ {
		if err := st.ConsumeInvite(ctx, invs[1].ID, user.ID); err != nil {
			t.Fatalf("unlimited consume %d: %v", i, err)
		}
	}
	// Expired invite.
	if err := st.ConsumeInvite(ctx, invs[2].ID, user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired invite err = %v", err)
	}
	// Revoked invite.
	if err := st.RevokeInvite(ctx, invs[1].ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := st.ConsumeInvite(ctx, invs[1].ID, user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked invite err = %v", err)
	}
	got, err = st.InviteByHash(ctx, "h2")
	if err != nil {
		t.Fatal(err)
	}
	if got.RevokedAt == "" {
		t.Fatalf("revoked invite has empty RevokedAt")
	}
}

func TestPasskeys(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	alice, err := st.CreateLocalUser(ctx, "alice", "Alice", false)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateLocalUser(ctx, "bob", "Bob", false)
	if err != nil {
		t.Fatal(err)
	}

	first := &Passkey{
		UserID: alice.ID, CredentialID: "cred-1", PublicKey: []byte{0x00, 0x01, 0xff},
		SignCount: 3, AAGUID: "aaguid-1", Transports: "usb,nfc", Name: "Key 1",
		BackupEligible: true, BackupState: true, CreatedAt: "2026-01-01T00:00:00Z",
	}
	second := &Passkey{
		UserID: alice.ID, CredentialID: "cred-2", PublicKey: []byte("pub2"),
		Name: "Key 2", CreatedAt: "2026-01-02T00:00:00Z",
	}
	for _, pk := range []*Passkey{first, second} {
		if err := st.CreatePasskey(ctx, pk); err != nil {
			t.Fatalf("create passkey: %v", err)
		}
		if pk.ID == "" {
			t.Fatal("passkey id not filled")
		}
	}

	list, err := st.PasskeysByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].CredentialID != "cred-1" || list[1].CredentialID != "cred-2" {
		t.Fatalf("passkeys by user = %+v", list)
	}
	if !bytes.Equal(list[0].PublicKey, first.PublicKey) || !list[0].BackupEligible || !list[0].BackupState ||
		list[0].SignCount != 3 || list[0].AAGUID != "aaguid-1" || list[0].Transports != "usb,nfc" {
		t.Fatalf("passkey roundtrip = %+v", list[0])
	}

	byCred, err := st.PasskeyByCredentialID(ctx, "cred-2")
	if err != nil {
		t.Fatal(err)
	}
	if byCred.ID != second.ID || byCred.UserID != alice.ID {
		t.Fatalf("by credential = %+v", byCred)
	}
	if _, err := st.PasskeyByCredentialID(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing credential err = %v", err)
	}
	if _, err := st.PasskeyByID(ctx, bob.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign passkey err = %v", err)
	}
	if _, err := st.PasskeyByID(ctx, alice.ID, first.ID); err != nil {
		t.Fatalf("own passkey: %v", err)
	}

	if err := st.UpdatePasskeyUsage(ctx, first.ID, 9, "2026-02-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	got, err := st.PasskeyByCredentialID(ctx, "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.SignCount != 9 || got.LastUsedAt != "2026-02-01T00:00:00Z" {
		t.Fatalf("updated passkey usage = %+v", got)
	}

	if err := st.DeletePasskey(ctx, bob.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete err = %v", err)
	}
	if err := st.DeletePasskey(ctx, alice.ID, first.ID); err != nil {
		t.Fatalf("delete passkey: %v", err)
	}
	if err := st.DeletePasskey(ctx, alice.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
}

func TestTOTP(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	alice, err := st.CreateLocalUser(ctx, "alice", "Alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.TOTPByUser(ctx, alice.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("absent totp err = %v", err)
	}
	secret := []byte{0x01, 0x02, 0xfe, 0xff}
	if err := st.UpsertTOTP(ctx, alice.ID, secret, false); err != nil {
		t.Fatal(err)
	}
	got, err := st.TOTPByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.SecretEnc, secret) || got.Enabled || got.LastUsedStep != 0 ||
		got.CreatedAt == "" || got.UpdatedAt == "" {
		t.Fatalf("totp after upsert = %+v", got)
	}
	if err := st.SetTOTPEnabled(ctx, alice.ID, true, 42); err != nil {
		t.Fatal(err)
	}
	got, err = st.TOTPByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.LastUsedStep != 42 {
		t.Fatalf("totp after enable = %+v", got)
	}
	if err := st.UpdateTOTPLastStep(ctx, alice.ID, 77); err != nil {
		t.Fatal(err)
	}
	got, err = st.TOTPByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastUsedStep != 77 || !got.Enabled {
		t.Fatalf("totp after step update = %+v", got)
	}
	newSecret := []byte{0xaa, 0xbb}
	if err := st.UpsertTOTP(ctx, alice.ID, newSecret, false); err != nil {
		t.Fatalf("replace totp: %v", err)
	}
	got, err = st.TOTPByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.SecretEnc, newSecret) || got.Enabled || got.LastUsedStep != 0 {
		t.Fatalf("totp after replace = %+v", got)
	}
	if err := st.DeleteTOTP(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TOTPByUser(ctx, alice.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted totp err = %v", err)
	}
}

func TestRecoveryCodes(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	alice, err := st.CreateLocalUser(ctx, "alice", "Alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceRecoveryCodes(ctx, alice.ID, []string{"h1", "h2", "h3"}); err != nil {
		t.Fatal(err)
	}
	codes, err := st.RecoveryCodesByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 3 {
		t.Fatalf("recovery codes count = %d", len(codes))
	}
	for _, c := range codes {
		if c.ID == "" || c.UserID != alice.ID || c.CreatedAt == "" || c.UsedAt != "" {
			t.Fatalf("unexpected recovery code = %+v", c)
		}
	}
	ok, err := st.ConsumeRecoveryCode(ctx, alice.ID, "h2")
	if err != nil || !ok {
		t.Fatalf("consume h2 = %v, %v", ok, err)
	}
	ok, err = st.ConsumeRecoveryCode(ctx, alice.ID, "h2")
	if err != nil || ok {
		t.Fatalf("second consume h2 = %v, %v", ok, err)
	}
	ok, err = st.ConsumeRecoveryCode(ctx, alice.ID, "unknown")
	if err != nil || ok {
		t.Fatalf("unknown consume = %v, %v", ok, err)
	}
	if err := st.ReplaceRecoveryCodes(ctx, alice.ID, []string{"h4"}); err != nil {
		t.Fatal(err)
	}
	codes, err = st.RecoveryCodesByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 1 || codes[0].CodeHash != "h4" {
		t.Fatalf("replaced recovery codes = %+v", codes)
	}
}

func TestUserSessions(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	alice, err := st.CreateLocalUser(ctx, "alice", "Alice", false)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateLocalUser(ctx, "bob", "Bob", false)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(userID, tokenHash, created string) *UserSession {
		sess := &UserSession{
			UserID: userID, TokenHash: tokenHash, UserAgent: "UA", IP: "127.0.0.1",
			CreatedAt: created, LastSeenAt: created, ExpiresAt: nowMillis() + 3600*1000,
			NeedsRebind: true,
		}
		if err := st.CreateSession(ctx, sess); err != nil {
			t.Fatalf("create session: %v", err)
		}
		return sess
	}
	s1 := mk(alice.ID, "th1", "2026-01-01T00:00:00Z")
	s2 := mk(alice.ID, "th2", "2026-01-02T00:00:00Z")
	s3 := mk(alice.ID, "th3", "2026-01-03T00:00:00Z")
	_ = mk(bob.ID, "thb", "2026-01-04T00:00:00Z")

	if s1.ID == "" {
		t.Fatal("session id not filled")
	}
	got, err := st.SessionByTokenHash(ctx, "th2")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != s2.ID || got.UserID != alice.ID || got.UserAgent != "UA" || got.IP != "127.0.0.1" ||
		!got.NeedsRebind || got.RevokedAt != "" {
		t.Fatalf("session by hash = %+v", got)
	}
	if _, err := st.SessionByTokenHash(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session err = %v", err)
	}

	if err := st.TouchSession(ctx, s2.ID, "2026-02-01T00:00:00Z", s2.ExpiresAt+1000); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionNeedsRebind(ctx, s2.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err = st.SessionByTokenHash(ctx, "th2")
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSeenAt != "2026-02-01T00:00:00Z" || got.ExpiresAt != s2.ExpiresAt+1000 || got.NeedsRebind {
		t.Fatalf("touched session = %+v", got)
	}

	list, err := st.SessionsByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != s3.ID || list[1].ID != s2.ID || list[2].ID != s1.ID {
		t.Fatalf("sessions by user order = %+v", list)
	}

	if err := st.RevokeSession(ctx, bob.ID, s1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign revoke err = %v", err)
	}
	if err := st.RevokeSession(ctx, alice.ID, s1.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeSession(ctx, alice.ID, s1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second revoke err = %v", err)
	}
	if err := st.RevokeOtherSessions(ctx, alice.ID, s3.ID, "2026-03-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	list, err = st.SessionsByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, sess := range list {
		if sess.ID == s2.ID && sess.RevokedAt != "2026-03-01T00:00:00Z" {
			t.Fatalf("s2 not revoked: %+v", sess)
		}
		if sess.ID == s3.ID && sess.RevokedAt != "" {
			t.Fatalf("kept session s3 revoked: %+v", sess)
		}
		if len(sess.RevokedAt) == 0 && sess.ID != s3.ID {
			t.Fatalf("session should be revoked: %+v", sess)
		}
	}
	if err := st.RevokeAllSessions(ctx, alice.ID, "2026-04-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	list, err = st.SessionsByUser(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("sessions should include revoked rows: %+v", list)
	}
	for _, sess := range list {
		if sess.RevokedAt == "" {
			t.Fatalf("session not revoked after revoke all: %+v", sess)
		}
	}
	bobSess, err := st.SessionByTokenHash(ctx, "thb")
	if err != nil {
		t.Fatal(err)
	}
	if bobSess.RevokedAt != "" {
		t.Fatalf("bob session revoked by alice: %+v", bobSess)
	}
}

func TestAuthAuditAndCascade(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	alice, err := st.CreateLocalUser(ctx, "alice", "Alice", false)
	if err != nil {
		t.Fatal(err)
	}
	audit := &AuthAudit{UserID: alice.ID, Username: "alice", Event: "login", IP: "127.0.0.1", UserAgent: "UA", Detail: "ok"}
	if err := st.CreateAuthAudit(ctx, audit); err != nil {
		t.Fatal(err)
	}
	if audit.ID == "" || audit.CreatedAt == "" {
		t.Fatalf("audit fields not filled: %+v", audit)
	}
	var username, event string
	if err := st.DB().QueryRowContext(ctx,
		`select username, event from auth_audit where id = ?`, audit.ID).Scan(&username, &event); err != nil {
		t.Fatal(err)
	}
	if username != "alice" || event != "login" {
		t.Fatalf("audit row = %q %q", username, event)
	}

	// Deleting a user cascades auth state.
	if err := st.CreatePasskey(ctx, &Passkey{UserID: alice.ID, CredentialID: "c1", PublicKey: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTOTP(ctx, alice.ID, []byte{2}, true); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceRecoveryCodes(ctx, alice.ID, []string{"h1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(ctx, &UserSession{UserID: alice.ID, TokenHash: "th", ExpiresAt: nowMillis() + 1000}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateInvite(ctx, &AuthInvite{TokenHash: "ih", CreatedBy: alice.ID, ExpiresAt: 0}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUser(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"auth_invite", "user_passkey", "user_totp", "user_recovery_code", "user_session"} {
		var n int
		if err := st.DB().QueryRowContext(ctx, `select count(*) from `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s still has %d rows after user delete", table, n)
		}
	}
	// Audit rows are intentionally not tied to the user row.
	var audits int
	if err := st.DB().QueryRowContext(ctx, `select count(*) from auth_audit where id = ?`, audit.ID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("audit row removed with user")
	}
}

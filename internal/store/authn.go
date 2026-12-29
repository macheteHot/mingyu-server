package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type AuthInvite struct {
	ID        string
	TokenHash string
	CreatedBy string
	Purpose   string
	IsAdmin   bool
	ExpiresAt int64
	MaxUses   int
	Uses      int
	RevokedAt string
	CreatedAt string
	UsedBy    string
	UsedAt    string
	// UsedByName is the username of UsedBy, populated by ListInvites for display.
	UsedByName string
}

type Passkey struct {
	ID             string
	UserID         string
	CredentialID   string
	PublicKey      []byte
	SignCount      int64
	AAGUID         string
	Transports     string
	Name           string
	BackupEligible bool
	BackupState    bool
	CreatedAt      string
	LastUsedAt     string
}

type TOTP struct {
	UserID       string
	SecretEnc    []byte
	Enabled      bool
	LastUsedStep int64
	CreatedAt    string
	UpdatedAt    string
}

type RecoveryCode struct {
	ID        string
	UserID    string
	CodeHash  string
	UsedAt    string
	CreatedAt string
}

type UserSession struct {
	ID          string
	UserID      string
	TokenHash   string
	UserAgent   string
	IP          string
	CreatedAt   string
	LastSeenAt  string
	ExpiresAt   int64
	RevokedAt   string
	NeedsRebind bool
}

type AuthAudit struct {
	ID        string
	UserID    string
	Username  string
	Event     string
	IP        string
	UserAgent string
	Detail    string
	CreatedAt string
}

func isAuthUniqueError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "unique") || strings.Contains(lower, "duplicate key")
}

// CreateLocalUser creates a local built-in-auth account. Usernames are
// case-insensitively unique; an existing username returns ErrUsernameTaken.
func (s *Store) CreateLocalUser(ctx context.Context, username, displayName string, isAdmin bool) (*User, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`select count(*) from user where username = ? collate nocase`, username).Scan(&exists); err != nil {
		return nil, err
	}
	if exists > 0 {
		return nil, ErrUsernameTaken
	}
	id := NewID()
	now := Now()
	_, err := s.db.ExecContext(ctx,
		`insert into user (id, issuer, subject, username, display_name, is_admin, created_at, last_login_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, "builtin", username, username, displayName, boolInt(isAdmin), now, now)
	if err != nil {
		if isAuthUniqueError(err) {
			return nil, ErrUsernameTaken
		}
		return nil, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) CreateInvite(ctx context.Context, inv *AuthInvite) error {
	if inv.ID == "" {
		inv.ID = NewID()
	}
	if inv.Purpose == "" {
		inv.Purpose = "register"
	}
	if inv.CreatedAt == "" {
		inv.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx,
		`insert into auth_invite (id, token_hash, created_by, purpose, is_admin, expires_at,
		   max_uses, uses, revoked_at, created_at, used_by, used_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inv.ID, inv.TokenHash, inv.CreatedBy, inv.Purpose, boolInt(inv.IsAdmin), inv.ExpiresAt,
		inv.MaxUses, inv.Uses, inv.RevokedAt, inv.CreatedAt, inv.UsedBy, inv.UsedAt)
	return err
}

func scanAuthInvite(scanner interface{ Scan(...any) error }) (*AuthInvite, error) {
	var inv AuthInvite
	var isAdmin int
	err := scanner.Scan(&inv.ID, &inv.TokenHash, &inv.CreatedBy, &inv.Purpose, &isAdmin,
		&inv.ExpiresAt, &inv.MaxUses, &inv.Uses, &inv.RevokedAt, &inv.CreatedAt, &inv.UsedBy, &inv.UsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	inv.IsAdmin = isAdmin != 0
	return &inv, nil
}

func (s *Store) ListInvites(ctx context.Context) ([]AuthInvite, error) {
	rows, err := s.db.QueryContext(ctx,
		`select a.id, a.token_hash, a.created_by, a.purpose, a.is_admin, a.expires_at,
		        a.max_uses, a.uses, a.revoked_at, a.created_at, a.used_by, a.used_at,
		        coalesce(u.username, '')
		   from auth_invite a
		   left join user u on u.id = a.used_by
		  order by a.created_at desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuthInvite
	for rows.Next() {
		var inv AuthInvite
		var isAdmin int
		if err := rows.Scan(&inv.ID, &inv.TokenHash, &inv.CreatedBy, &inv.Purpose, &isAdmin,
			&inv.ExpiresAt, &inv.MaxUses, &inv.Uses, &inv.RevokedAt, &inv.CreatedAt,
			&inv.UsedBy, &inv.UsedAt, &inv.UsedByName); err != nil {
			return nil, err
		}
		inv.IsAdmin = isAdmin != 0
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *Store) InviteByHash(ctx context.Context, tokenHash string) (*AuthInvite, error) {
	return scanAuthInvite(s.db.QueryRowContext(ctx,
		`select id, token_hash, created_by, purpose, is_admin, expires_at,
		        max_uses, uses, revoked_at, created_at, used_by, used_at
		   from auth_invite where token_hash = ?`, tokenHash))
}

func (s *Store) RevokeInvite(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx,
		`update auth_invite set revoked_at = ? where id = ?`, Now(), id)
	return err
}

// ConsumeInvite atomically records one use of a valid invite. max_uses = 0
// means unlimited uses and expires_at = 0 means never expires.
func (s *Store) ConsumeInvite(ctx context.Context, id, userID string) error {
	now := Now()
	res, err := s.db.ExecContext(ctx,
		`update auth_invite set uses = uses + 1, used_by = ?, used_at = ?
		  where id = ? and revoked_at = ''
		    and (expires_at = 0 or expires_at > ?)
		    and (max_uses = 0 or uses < max_uses)`,
		userID, now, id, nowMillis())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreatePasskey(ctx context.Context, pk *Passkey) error {
	if pk.ID == "" {
		pk.ID = NewID()
	}
	if pk.CreatedAt == "" {
		pk.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx,
		`insert into user_passkey (id, user_id, credential_id, public_key, sign_count,
		   aaguid, transports, name, backup_eligible, backup_state, created_at, last_used_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		pk.ID, pk.UserID, pk.CredentialID, pk.PublicKey, pk.SignCount,
		pk.AAGUID, pk.Transports, pk.Name, boolInt(pk.BackupEligible), boolInt(pk.BackupState),
		pk.CreatedAt, pk.LastUsedAt)
	return err
}

func scanPasskey(scanner interface{ Scan(...any) error }) (*Passkey, error) {
	var pk Passkey
	var backupEligible, backupState int
	err := scanner.Scan(&pk.ID, &pk.UserID, &pk.CredentialID, &pk.PublicKey, &pk.SignCount,
		&pk.AAGUID, &pk.Transports, &pk.Name, &backupEligible, &backupState,
		&pk.CreatedAt, &pk.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	pk.BackupEligible = backupEligible != 0
	pk.BackupState = backupState != 0
	return &pk, nil
}

func (s *Store) PasskeysByUser(ctx context.Context, userID string) ([]Passkey, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, user_id, credential_id, public_key, sign_count,
		        aaguid, transports, name, backup_eligible, backup_state, created_at, last_used_at
		   from user_passkey where user_id = ? order by created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passkey
	for rows.Next() {
		pk, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *pk)
	}
	return out, rows.Err()
}

func (s *Store) PasskeyByCredentialID(ctx context.Context, credentialID string) (*Passkey, error) {
	return scanPasskey(s.db.QueryRowContext(ctx,
		`select id, user_id, credential_id, public_key, sign_count,
		        aaguid, transports, name, backup_eligible, backup_state, created_at, last_used_at
		   from user_passkey where credential_id = ?`, credentialID))
}

func (s *Store) PasskeyByID(ctx context.Context, userID, id string) (*Passkey, error) {
	return scanPasskey(s.db.QueryRowContext(ctx,
		`select id, user_id, credential_id, public_key, sign_count,
		        aaguid, transports, name, backup_eligible, backup_state, created_at, last_used_at
		   from user_passkey where user_id = ? and id = ?`, userID, id))
}

func (s *Store) UpdatePasskeyUsage(ctx context.Context, id string, signCount int64, lastUsedAt string) error {
	_, err := s.db.ExecContext(ctx,
		`update user_passkey set sign_count = ?, last_used_at = ? where id = ?`,
		signCount, lastUsedAt, id)
	return err
}

func (s *Store) DeletePasskey(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx,
		`delete from user_passkey where user_id = ? and id = ?`, userID, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TOTPByUser(ctx context.Context, userID string) (*TOTP, error) {
	var t TOTP
	var enabled int
	err := s.db.QueryRowContext(ctx,
		`select user_id, secret_enc, enabled, last_used_step, created_at, updated_at
		   from user_totp where user_id = ?`, userID).
		Scan(&t.UserID, &t.SecretEnc, &enabled, &t.LastUsedStep, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled != 0
	return &t, nil
}

func (s *Store) UpsertTOTP(ctx context.Context, userID string, secretEnc []byte, enabled bool) error {
	now := Now()
	_, err := s.db.ExecContext(ctx,
		`insert into user_totp (user_id, secret_enc, enabled, last_used_step, created_at, updated_at)
		 values (?, ?, ?, 0, ?, ?)
		 on conflict(user_id) do update set
		   secret_enc = excluded.secret_enc,
		   enabled = excluded.enabled,
		   last_used_step = 0,
		   created_at = excluded.created_at,
		   updated_at = excluded.updated_at`,
		userID, secretEnc, boolInt(enabled), now, now)
	return err
}

func (s *Store) SetTOTPEnabled(ctx context.Context, userID string, enabled bool, lastUsedStep int64) error {
	_, err := s.db.ExecContext(ctx,
		`update user_totp set enabled = ?, last_used_step = ?, updated_at = ? where user_id = ?`,
		boolInt(enabled), lastUsedStep, Now(), userID)
	return err
}

func (s *Store) UpdateTOTPLastStep(ctx context.Context, userID string, step int64) error {
	_, err := s.db.ExecContext(ctx,
		`update user_totp set last_used_step = ? where user_id = ?`,
		step, userID)
	return err
}

// ConsumeTOTPStep atomically advances last_used_step only when step is newer
// than the stored one, preventing replay and concurrent double-use.
func (s *Store) ConsumeTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`update user_totp set last_used_step = ?
		  where user_id = ? and enabled = 1 and last_used_step < ?`,
		step, userID, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) DeleteTOTP(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `delete from user_totp where user_id = ?`, userID)
	return err
}

func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `delete from user_recovery_code where user_id = ?`, userID); err != nil {
		return err
	}
	now := Now()
	for _, hash := range codeHashes {
		if _, err := tx.ExecContext(ctx,
			`insert into user_recovery_code (id, user_id, code_hash, used_at, created_at)
			 values (?, ?, ?, '', ?)`, NewID(), userID, hash, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) RecoveryCodesByUser(ctx context.Context, userID string) ([]RecoveryCode, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, user_id, code_hash, used_at, created_at
		   from user_recovery_code where user_id = ? order by created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecoveryCode
	for rows.Next() {
		var c RecoveryCode
		if err := rows.Scan(&c.ID, &c.UserID, &c.CodeHash, &c.UsedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`update user_recovery_code set used_at = ?
		  where user_id = ? and code_hash = ? and used_at = ''`,
		Now(), userID, codeHash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) CreateSession(ctx context.Context, sess *UserSession) error {
	if sess.ID == "" {
		sess.ID = NewID()
	}
	if sess.CreatedAt == "" {
		sess.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx,
		`insert into user_session (id, user_id, token_hash, user_agent, ip, created_at,
		   last_seen_at, expires_at, revoked_at, needs_rebind)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.UserID, sess.TokenHash, sess.UserAgent, sess.IP, sess.CreatedAt,
		sess.LastSeenAt, sess.ExpiresAt, sess.RevokedAt, boolInt(sess.NeedsRebind))
	return err
}

func scanUserSession(scanner interface{ Scan(...any) error }) (*UserSession, error) {
	var sess UserSession
	var needsRebind int
	err := scanner.Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &sess.UserAgent, &sess.IP,
		&sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &sess.RevokedAt, &needsRebind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sess.NeedsRebind = needsRebind != 0
	return &sess, nil
}

func (s *Store) SessionByTokenHash(ctx context.Context, tokenHash string) (*UserSession, error) {
	return scanUserSession(s.db.QueryRowContext(ctx,
		`select id, user_id, token_hash, user_agent, ip, created_at,
		        last_seen_at, expires_at, revoked_at, needs_rebind
		   from user_session where token_hash = ?`, tokenHash))
}

func (s *Store) TouchSession(ctx context.Context, id, lastSeenAt string, expiresAt int64) error {
	_, err := s.db.ExecContext(ctx,
		`update user_session set last_seen_at = ?, expires_at = ? where id = ?`,
		lastSeenAt, expiresAt, id)
	return err
}

func (s *Store) SetSessionNeedsRebind(ctx context.Context, id string, needs bool) error {
	_, err := s.db.ExecContext(ctx,
		`update user_session set needs_rebind = ? where id = ?`, boolInt(needs), id)
	return err
}

func (s *Store) RevokeSession(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx,
		`update user_session set revoked_at = ?
		  where user_id = ? and id = ? and revoked_at = ''`,
		Now(), userID, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RevokeOtherSessions(ctx context.Context, userID, keepID, at string) error {
	_, err := s.db.ExecContext(ctx,
		`update user_session set revoked_at = ?
		  where user_id = ? and id <> ? and revoked_at = ''`,
		at, userID, keepID)
	return err
}

func (s *Store) RevokeAllSessions(ctx context.Context, userID, at string) error {
	_, err := s.db.ExecContext(ctx,
		`update user_session set revoked_at = ?
		  where user_id = ? and revoked_at = ''`, at, userID)
	return err
}

func (s *Store) SessionsByUser(ctx context.Context, userID string) ([]UserSession, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, user_id, token_hash, user_agent, ip, created_at,
		        last_seen_at, expires_at, revoked_at, needs_rebind
		   from user_session where user_id = ? order by created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserSession
	for rows.Next() {
		sess, err := scanUserSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sess)
	}
	return out, rows.Err()
}

// CreateAuthAudit appends an audit event, filling ID and CreatedAt when empty.
func (s *Store) CreateAuthAudit(ctx context.Context, audit *AuthAudit) error {
	if audit.ID == "" {
		audit.ID = NewID()
	}
	if audit.CreatedAt == "" {
		audit.CreatedAt = Now()
	}
	_, err := s.db.ExecContext(ctx,
		`insert into auth_audit (id, user_id, username, event, ip, user_agent, detail, created_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?)`,
		audit.ID, audit.UserID, audit.Username, audit.Event, audit.IP,
		audit.UserAgent, audit.Detail, audit.CreatedAt)
	return err
}

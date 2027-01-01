package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

type User struct {
	ID                      string
	Issuer                  string
	Subject                 string
	Username                string
	DisplayName             string
	Email                   string
	IsAdmin                 bool
	LyricApprovalRequired   bool
	AIRecommendationEnabled bool
	CacheSongs              bool
	CreatedAt               string
	LastLoginAt             string
}

// ErrNotFound is returned instead of sql.ErrNoRows so callers do not import database/sql.
var ErrNotFound = errors.New("not found")

var ErrUsernameTaken = errors.New("username already exists")

// ProvisionUser reserves a local username without simulating a login or
// granting any roles. Never attach an existing account.
func (s *Store) ProvisionUser(ctx context.Context, username, issuer string) error {
	subject := ""
	if issuer != "" {
		subject = username
	}
	res, err := s.db.ExecContext(ctx, `insert into user(id,issuer,subject,username,display_name,created_at)
 select ?,?,?,?,?,? where not exists(select 1 from user where username=? collate nocase or (issuer=? and issuer<>'' and subject=? collate nocase))`, NewID(), issuer, subject, username, username, Now(), username, issuer, subject)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrUsernameTaken
	}
	return nil
}

func NewID() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`select id, issuer, subject, username, display_name, email, is_admin, lyric_approval_required, ai_recommendation_enabled, cache_songs, created_at, last_login_at
		   from user where username = ? collate nocase`, username))
}

func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`select id, issuer, subject, username, display_name, email, is_admin, lyric_approval_required, ai_recommendation_enabled, cache_songs, created_at, last_login_at
		   from user where id = ?`, id))
}

func (s *Store) scanUser(row *sql.Row) (*User, error) {
	var u User
	var isAdmin, approval, aiEnabled, cacheSongs int
	err := row.Scan(&u.ID, &u.Issuer, &u.Subject, &u.Username, &u.DisplayName, &u.Email, &isAdmin, &approval, &aiEnabled, &cacheSongs, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.IsAdmin = isAdmin != 0
	u.LyricApprovalRequired = approval != 0
	u.AIRecommendationEnabled = aiEnabled != 0
	u.CacheSongs = cacheSongs != 0
	return &u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from user`).Scan(&n)
	return n, err
}

// UpsertExternalUser maps an external (issuer, subject) identity to a local
// user, creating it on first login. Username collisions get a numeric suffix
// instead of overwriting.
func (s *Store) UpsertExternalUser(ctx context.Context, issuer, subject, username, display, email string, isAdmin bool) (*User, error) {
	if username == "" {
		username = "user"
	}
	var (
		existingID      string
		existingDisplay string
		existingEmail   string
		lastLogin       string
		existingAdmin   int
	)
	err := s.db.QueryRowContext(ctx,
		`select id, display_name, email, is_admin, last_login_at
		   from user where issuer = ? and subject = ?`, issuer, subject).
		Scan(&existingID, &existingDisplay, &existingEmail, &existingAdmin, &lastLogin)
	switch {
	case err == nil:
		// External providers may call this on every request. Writing the row each
		// time makes requests queue behind the scanner's SQLite writes, so only
		// touch it when the profile changed or the login timestamp is stale.
		changed := existingDisplay != display || existingEmail != email ||
			(existingAdmin != 0) != isAdmin
		stale := true
		if t, parseErr := time.Parse(time.RFC3339, lastLogin); parseErr == nil {
			stale = time.Since(t) >= time.Hour
		}
		if !changed && !stale {
			return s.UserByID(ctx, existingID)
		}
		if changed {
			_, err = s.db.ExecContext(ctx,
				`update user set display_name = ?, email = ?, is_admin = ?, last_login_at = ?
				   where id = ?`, display, email, boolInt(isAdmin), Now(), existingID)
		} else {
			_, err = s.db.ExecContext(ctx,
				`update user set last_login_at = ? where id = ?`, Now(), existingID)
		}
		if err != nil {
			return nil, err
		}
		return s.UserByID(ctx, existingID)
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}

	unique, err := s.uniqueUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	id := NewID()
	_, err = s.db.ExecContext(ctx,
		`insert into user (id, issuer, subject, username, display_name, email, is_admin, created_at, last_login_at)
		 values (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, issuer, subject, unique, display, email, boolInt(isAdmin), Now(), Now())
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// ErrDemoAdminForbidden is returned when the demo account resolves to an
// administrator. Demo mode never allows administrator logins.
var ErrDemoAdminForbidden = errors.New("admin login is disabled in demo mode")

// EnsureDemoUser creates or returns the non-admin account used by demo mode.
// Unlike EnsureDevUser it never grants admin to the first user.
func (s *Store) EnsureDemoUser(ctx context.Context, username string) (*User, error) {
	u, err := s.UserByUsername(ctx, username)
	if err == nil {
		if u.IsAdmin {
			return nil, ErrDemoAdminForbidden
		}
		_, _ = s.db.ExecContext(ctx, `update user set last_login_at = ? where id = ?`, Now(), u.ID)
		return s.UserByID(ctx, u.ID)
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	id := NewID()
	_, err = s.db.ExecContext(ctx,
		`insert into user (id, username, display_name, is_admin, created_at, last_login_at)
		 values (?, ?, ?, 0, ?, ?)`,
		id, username, username, Now(), Now())
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// EnsureDevUser creates or returns a user for DevMode logins.
func (s *Store) EnsureDevUser(ctx context.Context, username string) (*User, error) {
	u, err := s.UserByUsername(ctx, username)
	if err == nil {
		_, _ = s.db.ExecContext(ctx, `update user set last_login_at = ? where id = ?`, Now(), u.ID)
		return u, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	n, err := s.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	id := NewID()
	_, err = s.db.ExecContext(ctx,
		`insert into user (id, username, display_name, is_admin, created_at, last_login_at)
		 values (?, ?, ?, ?, ?, ?)`,
		id, username, username, boolInt(n == 0), Now(), Now())
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) uniqueUsername(ctx context.Context, want string) (string, error) {
	candidate := want
	for i := 2; i < 100; i++ {
		var exists int
		err := s.db.QueryRowContext(ctx, `select count(*) from user where username = ? collate nocase`, candidate).Scan(&exists)
		if err != nil {
			return "", err
		}
		if exists == 0 {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", want, i)
	}
	return "", fmt.Errorf("cannot find a free username for %q", want)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Users lists every local account, administrators first.
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, issuer, subject, username, display_name, email, is_admin, lyric_approval_required, ai_recommendation_enabled, cache_songs, created_at, last_login_at
		   from user order by is_admin desc, username collate nocase`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		var admin, approval, aiEnabled, cacheSongs int
		if err := rows.Scan(&u.ID, &u.Issuer, &u.Subject, &u.Username, &u.DisplayName,
			&u.Email, &admin, &approval, &aiEnabled, &cacheSongs, &u.CreatedAt, &u.LastLoginAt); err != nil {
			return nil, err
		}
		u.IsAdmin = admin != 0
		u.LyricApprovalRequired = approval != 0
		u.AIRecommendationEnabled = aiEnabled != 0
		u.CacheSongs = cacheSongs != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountAdmins reports how many administrators remain.
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `select count(*) from user where is_admin = 1`).Scan(&n)
	return n, err
}

// SetUserAdmin promotes or demotes one account.
func (s *Store) SetUserAdmin(ctx context.Context, id string, admin bool) error {
	res, err := s.db.ExecContext(ctx, `update user set is_admin = ? where id = ?`, boolInt(admin), id)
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

// SetUserLyricApproval configures whether a regular user's high-precision
// lyric requests need administrator approval.
func (s *Store) SetUserLyricApproval(ctx context.Context, id string, required bool) error {
	res, err := s.db.ExecContext(ctx, `update user set lyric_approval_required = ? where id = ?`, boolInt(required), id)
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

// SetUserAIRecommendation configures whether one account may use AI
// recommendation features. When false, FM only builds local library mixes.
func (s *Store) SetUserAIRecommendation(ctx context.Context, id string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `update user set ai_recommendation_enabled = ? where id = ?`, boolInt(enabled), id)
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

// SetUserCacheSongs configures whether the user's played temporary songs are
// automatically cached into the shared library.
func (s *Store) SetUserCacheSongs(ctx context.Context, id string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `update user set cache_songs = ? where id = ?`, boolInt(enabled), id)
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

// DeleteUser removes an account; tokens, annotations, playlists and the play
// queue cascade through their foreign keys.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `delete from user where id = ?`, id)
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
	// The standalone event store has no user foreign key. Keep anonymous
	// dashboard totals, but remove the account's individual listening history.
	if _, err := tx.ExecContext(ctx, `delete from playback_events where user_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

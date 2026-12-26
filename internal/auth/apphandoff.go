package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	// AppHandoffDefaultName is used when the Web request does not supply a
	// token name for the created App credential.
	AppHandoffDefaultName = "empty"
	// AppHandoffCodeTTL is how long a one-time Web-to-App login code stays
	// valid after creation.
	AppHandoffCodeTTL = 120 * time.Second
)

var ErrInvalidAppHandoffCode = errors.New("invalid or expired app handoff code")

type AppHandoffCredential struct {
	APIKey   string
	Username string
	TokenID  string
}

// IssueAppHandoffCode creates a high-entropy one-time code bound to userID.
// Only the SHA-256 hash is stored; the plaintext code is returned once.
func (s *Service) IssueAppHandoffCode(ctx context.Context, userID, name string) (string, time.Time, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = AppHandoffDefaultName
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(buf)
	expiresAt := time.Now().Add(AppHandoffCodeTTL)
	if err := s.store.CreateAppHandoffCode(ctx, Hash(code), userID, name, expiresAt.UnixMilli()); err != nil {
		return "", time.Time{}, err
	}
	return code, expiresAt, nil
}

// ExchangeAppHandoffCode consumes a one-time handoff code and issues a new
// long-lived API token for the bound user. An optional nameOverride replaces
// the name stored when the code was created.
func (s *Service) ExchangeAppHandoffCode(ctx context.Context, code, nameOverride string) (*AppHandoffCredential, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrInvalidAppHandoffCode
	}
	row, err := s.store.ConsumeAppHandoffCode(ctx, Hash(code), time.Now().UnixMilli())
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrInvalidAppHandoffCode
	}
	if err != nil {
		return nil, err
	}
	user, err := s.store.UserByID(ctx, row.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrInvalidAppHandoffCode
	}
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(nameOverride)
	if name == "" {
		name = strings.TrimSpace(row.Name)
	}
	if name == "" {
		name = AppHandoffDefaultName
	}
	plain, tokenID, err := s.CreateTokenWithSource(ctx, user.ID, name, store.TokenSourceAppHandoff)
	if err != nil {
		return nil, err
	}
	return &AppHandoffCredential{APIKey: plain, Username: user.Username, TokenID: tokenID}, nil
}

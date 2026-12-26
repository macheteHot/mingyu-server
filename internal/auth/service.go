package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"

	"github.com/macheteHot/mingyu-server/internal/store"
)

var (
	ErrInvalidAPIKey = errors.New("invalid API key")
)

type Service struct {
	store *store.Store
	key   []byte
}

func New(st *store.Store, key []byte) *Service {
	return &Service{store: st, key: key}
}

// MediaSigningKey derives the HMAC key used for short-lived signed media URLs.
func (s *Service) MediaSigningKey() []byte {
	h := sha256.New()
	h.Write([]byte("mingyu-media-url-v1\x00"))
	h.Write(s.key)
	return h.Sum(nil)
}

// CreateToken stores a new manually-created token and returns its plaintext once.
func (s *Service) CreateToken(ctx context.Context, userID, name string) (plain, id string, err error) {
	return s.CreateTokenWithSource(ctx, userID, name, store.TokenSourceManual)
}

// CreateTokenWithSource stores a new token with an origin label and returns its
// plaintext once.
func (s *Service) CreateTokenWithSource(ctx context.Context, userID, name, source string) (plain, id string, err error) {
	plain, enc, prefix, err := NewToken(s.key)
	if err != nil {
		return "", "", err
	}
	id, err = s.store.CreateTokenWithSource(ctx, userID, name, prefix, enc, Hash(plain), source)
	if err != nil {
		return "", "", err
	}
	return plain, id, nil
}

func (s *Service) ListTokens(ctx context.Context, userID string) ([]store.Token, error) {
	return s.store.TokensByUser(ctx, userID)
}

func (s *Service) RenameToken(ctx context.Context, userID, tokenID, name string) error {
	return s.store.RenameToken(ctx, userID, tokenID, name)
}

func (s *Service) DeleteToken(ctx context.Context, userID, tokenID string) error {
	return s.store.DeleteToken(ctx, userID, tokenID)
}

// AuthenticateAPIKey validates a client token used as a bearer token or
// X-API-Key and returns the matching user plus the token row that was used.
func (s *Service) AuthenticateAPIKey(ctx context.Context, key, remoteIP string) (*store.User, error) {
	t, err := s.store.TokenByHash(ctx, Hash(key))
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrInvalidAPIKey
	}
	if err != nil {
		return nil, err
	}
	// The hash lookup is already exact; decrypt once to reject a hash collision.
	plain, err := Decrypt(s.key, t.Enc)
	if err != nil || !constantTimeEqual(plain, key) {
		return nil, ErrInvalidAPIKey
	}
	s.store.TouchToken(ctx, t.ID, remoteIP)
	return s.store.UserByID(ctx, t.UserID)
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Hash is the sha256 lookup key for a token. It is not a substitute for
// encryption: token auth still needs the plaintext.
func Hash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// ClientIP strips the port from RemoteAddr.
func ClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

// Package auth handles client tokens and API-key authentication.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

const tokenPrefix = "nd_"

// NewToken returns a fresh plaintext token plus its encrypted form and a short
// prefix suitable for display.
func NewToken(key []byte) (plain string, enc []byte, prefix string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, "", err
	}
	plain = tokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	enc, err = Encrypt(key, plain)
	if err != nil {
		return "", nil, "", err
	}
	return plain, enc, DisplayPrefix(plain), nil
}

// DisplayPrefix keeps enough of the token to identify it in a list without
// revealing anything usable.
func DisplayPrefix(plain string) string {
	if len(plain) <= len(tokenPrefix)+4 {
		return plain
	}
	return plain[:len(tokenPrefix)+4] + "…"
}

// Encrypt seals plaintext with AES-256-GCM. It is used for client tokens,
// TOTP secrets and provider API keys at rest.
func Encrypt(key []byte, plain string) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(plain), nil), nil
}

func Decrypt(key, blob []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(blob) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce, ciphertext := blob[:gcm.NonceSize()], blob[gcm.NonceSize():]
	out, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypting token: %w", err)
	}
	return string(out), nil
}

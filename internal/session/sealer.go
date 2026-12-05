// Package session holds the server-side sign-in sessions of the API (GIT-11, ADR-2): a
// bbolt file store whose records are encrypted with a key derived from SESSION_SECRET.
package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// MinSecretBytes is the minimum decoded length of SESSION_SECRET.
const MinSecretBytes = 32

// ErrOpen means a sealed value could not be authenticated (wrong key, tampered or truncated).
var ErrOpen = errors.New("session: cannot open sealed value")

// DecodeSecret decodes a base64 SESSION_SECRET (standard or URL alphabet, padded or not)
// and rejects secrets shorter than MinSecretBytes.
func DecodeSecret(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) < MinSecretBytes {
				return nil, fmt.Errorf("SESSION_SECRET decodes to %d bytes, need at least %d", len(b), MinSecretBytes)
			}
			return b, nil
		}
	}
	return nil, errors.New("SESSION_SECRET is not valid base64 (generate one with `openssl rand -base64 32`)")
}

// Sealer encrypts and authenticates small values with AES-256-GCM.
type Sealer struct{ aead cipher.AEAD }

// NewSealer derives a purpose-specific AES-256 key from secret (HMAC-SHA256(secret, purpose)),
// so the session store and the OAuth state cookie never share a key.
func NewSealer(secret []byte, purpose string) (*Sealer, error) {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(purpose))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal returns nonce || ciphertext. aad binds the value to its context (e.g. its record key).
func (s *Sealer) Seal(plaintext, aad []byte) []byte {
	nonce := make([]byte, s.aead.NonceSize(), s.aead.NonceSize()+len(plaintext)+s.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return s.aead.Seal(nonce, nonce, plaintext, aad)
}

// Open reverses Seal.
func (s *Sealer) Open(sealed, aad []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n+s.aead.Overhead() {
		return nil, ErrOpen
	}
	out, err := s.aead.Open(nil, sealed[:n], sealed[n:], aad)
	if err != nil {
		return nil, ErrOpen
	}
	return out, nil
}

// RandomToken returns n random bytes, base64url without padding.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

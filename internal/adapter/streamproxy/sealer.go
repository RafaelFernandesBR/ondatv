// Package streamproxy relays provider streams to the browser. The browser only
// ever sees opaque sealed tokens, never provider URLs or credentials.
package streamproxy

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// PathPrefix is where the proxy handler is mounted.
const PathPrefix = "/stream/"

// ErrBadToken is returned for malformed, tampered or expired tokens.
var ErrBadToken = errors.New("invalid stream token")

// Sealer turns an upstream URL into an authenticated, expiring token (AES-GCM).
type Sealer struct {
	aead cipher.AEAD
	ttl  time.Duration
	now  func() time.Time
}

// NewSealer needs a 32-byte key.
func NewSealer(key []byte, ttl time.Duration) (*Sealer, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Sealer{aead: aead, ttl: ttl, now: time.Now}, nil
}

type payload struct {
	URL     string `json:"u"`
	Expires int64  `json:"e"`
}

// SealURL returns the proxy path (PathPrefix + token) for an upstream URL.
func (s *Sealer) SealURL(target string) string {
	return PathPrefix + s.seal(target)
}

// SealLiveURL returns the continuous live relay path (LivePathPrefix + token).
func (s *Sealer) SealLiveURL(target string) string {
	return LivePathPrefix + s.seal(target)
}

func (s *Sealer) seal(target string) string {
	plain, _ := json.Marshal(payload{URL: target, Expires: s.now().Add(s.ttl).Unix()})
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("crypto/rand unavailable: " + err.Error()) // cannot recover safely
	}
	sealed := s.aead.Seal(nonce, nonce, plain, nil)
	return base64.RawURLEncoding.EncodeToString(sealed)
}

// Open validates a token and returns the upstream URL.
func (s *Sealer) Open(token string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) <= s.aead.NonceSize() {
		return "", ErrBadToken
	}
	nonce, data := raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():]
	plain, err := s.aead.Open(nil, nonce, data, nil)
	if err != nil {
		return "", ErrBadToken
	}
	var p payload
	if err := json.Unmarshal(plain, &p); err != nil || p.URL == "" || s.now().Unix() > p.Expires {
		return "", ErrBadToken
	}
	return p.URL, nil
}

// LoadOrCreateKey reads a 32-byte key from path, creating it (mode 0600) when missing.
func LoadOrCreateKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path) //nolint:gosec // path comes from server configuration, not from requests
	if err == nil {
		if len(key) != 32 {
			return nil, fmt.Errorf("key file %s must be exactly 32 bytes", path)
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read key: %w", err)
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("write key: %w", err)
	}
	return key, nil
}

// Package playback hands out short-lived signed HLS URLs and serves the
// files behind them.
package playback

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvalidToken = errors.New("invalid media token")
	ErrExpired      = errors.New("media url expired")
)

// MinSecretBytes matches the HMAC-SHA256 output size; a shorter key weakens
// the signature.
const MinSecretBytes = 32

// Signer signs media URLs: token = base64url(HMAC-SHA256(secret, item_id|exp)).
// The token is bound to one item and one expiry, so changing either in the URL
// breaks it.
type Signer struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time // replaced in tests
}

func NewSigner(secret []byte, ttl time.Duration) (*Signer, error) {
	if len(secret) < MinSecretBytes {
		return nil, fmt.Errorf("playback: secret must be at least %d bytes, got %d", MinSecretBytes, len(secret))
	}
	if ttl <= 0 {
		return nil, fmt.Errorf("playback: TTL must be positive, got %v", ttl)
	}
	return &Signer{secret: bytes.Clone(secret), ttl: ttl, now: time.Now}, nil
}

// Sign returns the token for itemID and the moment it stops working.
func (s *Signer) Sign(itemID uuid.UUID) (token string, exp time.Time) {
	exp = s.now().Add(s.ttl).Truncate(time.Second).UTC()
	return base64.RawURLEncoding.EncodeToString(s.mac(itemID, exp.Unix())), exp
}

// Verify checks the three URL parts and returns the expiry. The signature is
// checked before the expiry, so a forged exp is reported as invalid, not as
// expired.
func (s *Signer) Verify(token, rawExp string, itemID uuid.UUID) (time.Time, error) {
	exp, err := strconv.ParseInt(rawExp, 10, 64)
	if err != nil {
		return time.Time{}, ErrInvalidToken
	}
	got, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return time.Time{}, ErrInvalidToken
	}
	// hmac.Equal takes the same time whatever the input, so response times
	// don't reveal how many leading bytes of a guess were right.
	if !hmac.Equal(got, s.mac(itemID, exp)) {
		return time.Time{}, ErrInvalidToken
	}

	expiresAt := time.Unix(exp, 0).UTC()
	if !s.now().Before(expiresAt) {
		return time.Time{}, ErrExpired
	}
	return expiresAt, nil
}

func (s *Signer) mac(itemID uuid.UUID, exp int64) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(itemID.String() + "|" + strconv.FormatInt(exp, 10)))
	return m.Sum(nil)
}

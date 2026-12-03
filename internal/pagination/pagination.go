// Package pagination encodes opaque keyset cursors and parses page limits.
//
// A cursor is base64url(JSON). The JSON shape belongs to each caller; this
// package only guarantees that clients cannot read or build it by accident.
package pagination

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

const (
	DefaultLimit = 20
	MaxLimit     = 100
)

var (
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrInvalidLimit  = errors.New("invalid limit")
)

// Encode serializes v into an opaque cursor.
func Encode(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("pagination: encode cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Decode parses a cursor produced by Encode into dst.
// Any malformed input returns ErrInvalidCursor.
func Decode(cursor string, dst any) error {
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return ErrInvalidCursor
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return ErrInvalidCursor
	}
	// Decode reads only the first JSON value; anything after it (other than
	// whitespace) makes the cursor invalid.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return ErrInvalidCursor
	}
	return nil
}

// ParseLimit returns DefaultLimit for an empty value and caps it at MaxLimit.
func ParseLimit(raw string) (int, error) {
	if raw == "" {
		return DefaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, ErrInvalidLimit
	}
	return min(n, MaxLimit), nil
}

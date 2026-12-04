package playback

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var t0 = time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)

func testSigner(t *testing.T, now time.Time) *Signer {
	t.Helper()
	s, err := NewSigner([]byte(strings.Repeat("k", MinSecretBytes)), time.Hour)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	s.now = func() time.Time { return now }
	return s
}

func TestSignThenVerify(t *testing.T) {
	s := testSigner(t, t0)
	item := uuid.New()

	token, exp := s.Sign(item)
	if want := t0.Add(time.Hour); !exp.Equal(want) {
		t.Fatalf("exp = %v, want %v", exp, want)
	}
	if _, err := s.Verify(token, strconv.FormatInt(exp.Unix(), 10), item); err != nil {
		t.Fatalf("Verify of a fresh token: %v", err)
	}
}

func TestVerifyRejectsTamperedURLs(t *testing.T) {
	s := testSigner(t, t0)
	item := uuid.New()
	token, exp := s.Sign(item)
	rawExp := strconv.FormatInt(exp.Unix(), 10)

	cases := map[string]struct {
		token, exp string
		item       uuid.UUID
	}{
		"token of another item": {token, rawExp, uuid.New()},
		"later exp":             {token, strconv.FormatInt(exp.Unix()+3600, 10), item},
		"changed token":         {flipFirst(token), rawExp, item},
		"token not base64url":   {"not*base64", rawExp, item},
		"empty token":           {"", rawExp, item},
		"exp not a number":      {token, "soon", item},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := s.Verify(c.token, c.exp, c.item); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("err = %v, want ErrInvalidToken", err)
			}
		})
	}
}

// flipFirst changes the first character, so the token decodes but differs.
func flipFirst(s string) string {
	if s[0] == 'A' {
		return "B" + s[1:]
	}
	return "A" + s[1:]
}

func TestVerifyRejectsExpiredURL(t *testing.T) {
	s := testSigner(t, t0)
	item := uuid.New()
	token, exp := s.Sign(item)

	s.now = func() time.Time { return exp } // the exp second itself is already expired
	if _, err := s.Verify(token, strconv.FormatInt(exp.Unix(), 10), item); !errors.Is(err, ErrExpired) {
		t.Fatalf("err = %v, want ErrExpired", err)
	}
}

func TestNewSignerValidatesInput(t *testing.T) {
	if _, err := NewSigner([]byte(strings.Repeat("k", MinSecretBytes-1)), time.Hour); err == nil {
		t.Error("short secret: expected an error")
	}
	if _, err := NewSigner([]byte(strings.Repeat("k", MinSecretBytes)), 0); err == nil {
		t.Error("zero TTL: expected an error")
	}
}

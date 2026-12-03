// Package auth is a v1 placeholder: it trusts the X-User-ID header.
//
// Handlers only depend on UserID(ctx), so swapping this for JWT validation
// later does not touch any domain package.
package auth

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
)

type ctxKey struct{}

// Middleware rejects requests without a valid X-User-ID and stores the user
// ID in the request context.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.Header.Get("X-User-ID"))
		if err != nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid X-User-ID header")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	})
}

// UserID returns the authenticated user. ok is false outside Middleware.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(ctxKey{}).(uuid.UUID)
	return id, ok
}

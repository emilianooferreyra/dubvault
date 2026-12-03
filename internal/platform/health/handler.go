// Package health exposes the /healthz endpoint.
package health

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
)

// Pinger is the only thing the health check needs from the database.
// Defined here (the consumer) so tests can pass a fake instead of a real pool.
type Pinger interface {
	Ping(ctx context.Context) error
}

const pingTimeout = 2 * time.Second

// Handler returns 200 when the database answers a ping, 503 otherwise.
func Handler(db Pinger, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
		defer cancel()

		if err := db.Ping(ctx); err != nil {
			logger.WarnContext(ctx, "healthz: database ping failed", "err", err)
			httpx.WriteError(w, http.StatusServiceUnavailable, "database_unavailable", "database is not reachable")
			return
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

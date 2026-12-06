package catalog

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/emilianooferreyra/dubvault/internal/pagination"
)

// The from_position errors happen before any store call, so the in-memory
// fixture is enough to exercise the HTTP mapping.
func TestCollectionFromPositionErrors(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(NewService(fixture(), apiBase), slog.New(slog.NewTextHandler(io.Discard, nil))).
		Register(mux, func(h http.Handler) http.Handler { return h })
	cursor, _ := pagination.Encode(map[string]any{"v": 0})
	const coll = "/collections/00000000-0000-0000-0000-000000000001"

	for name, tc := range map[string]struct{ query, code string }{
		"negative":    {"?from_position=-1", "invalid_from_position"},
		"not integer": {"?from_position=abc", "invalid_from_position"},
		"with cursor": {"?from_position=5&cursor=" + cursor, "cursor_with_from_position"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, coll+tc.query, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			var body struct {
				Error struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error.Code != tc.code {
				t.Errorf("error.code = %q, want %q", body.Error.Code, tc.code)
			}
		})
	}
}

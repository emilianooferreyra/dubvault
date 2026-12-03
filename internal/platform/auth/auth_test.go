package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestMiddleware(t *testing.T) {
	valid := uuid.MustParse("00000000-0000-0000-0000-000000000001")

	cases := []struct {
		name       string
		header     string
		wantStatus int
	}{
		{"missing header", "", http.StatusUnauthorized},
		{"not a uuid", "bob", http.StatusUnauthorized},
		{"valid uuid", valid.String(), http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got uuid.UUID
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ = UserID(r.Context())
			})

			req := httptest.NewRequest(http.MethodGet, "/me/library", nil)
			if tc.header != "" {
				req.Header.Set("X-User-ID", tc.header)
			}
			rec := httptest.NewRecorder()
			Middleware(next).ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK && got != valid {
				t.Errorf("UserID = %v, want %v", got, valid)
			}
		})
	}
}

package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const webOrigin = "http://localhost:8081"

func corsHandler() http.Handler {
	return CORS([]string{webOrigin}, RouterErrors(testMux()))
}

func request(method, target, origin string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func preflight(origin string) *http.Request {
	return request(http.MethodOptions, "/items/1", origin, map[string]string{
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "x-user-id",
	})
}

func TestCORSPreflightFromAllowedOrigin(t *testing.T) {
	rec := httptest.NewRecorder()
	corsHandler().ServeHTTP(rec, preflight(webOrigin))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s; want 204", rec.Code, rec.Body)
	}
	want := map[string]string{
		"Access-Control-Allow-Origin":  webOrigin,
		"Access-Control-Allow-Methods": "GET, POST, PUT",
		"Access-Control-Allow-Headers": "Content-Type, X-User-ID",
		"Access-Control-Max-Age":       "600",
		"Vary":                         "Origin",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if rec.Body.Len() != 0 {
		t.Errorf("preflight body = %q, want empty", rec.Body)
	}
}

func TestCORSPreflightFromUnknownOrigin(t *testing.T) {
	rec := httptest.NewRecorder()
	corsHandler().ServeHTTP(rec, preflight("https://evil.example"))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want none", got)
	}
	// The message names the setting, so a developer on a new port knows what to change.
	if code, msg := errorOf(t, rec); code != "origin_not_allowed" ||
		msg != "origin https://evil.example is not allowed; add it to CORS_ALLOWED_ORIGINS" {
		t.Errorf("error = %q %q", code, msg)
	}
}

func TestCORSRequestFromAllowedOrigin(t *testing.T) {
	rec := httptest.NewRecorder()
	corsHandler().ServeHTTP(rec, request(http.MethodGet, "/items/1", webOrigin, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != webOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, webOrigin)
	}
	if got := rec.Header().Get("Vary"); got != "Origin" {
		t.Errorf("Vary = %q, want Origin", got)
	}
}

// Errors carry the header too, or the browser hides the JSON error from the app.
func TestCORSErrorFromAllowedOriginIsReadable(t *testing.T) {
	rec := httptest.NewRecorder()
	corsHandler().ServeHTTP(rec, request(http.MethodGet, "/nope", webOrigin, nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != webOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, webOrigin)
	}
}

// Requests from other origins, or with no Origin (mobile apps, curl), are
// served as before: only the browser enforces CORS.
func TestCORSLeavesOtherRequestsUnchanged(t *testing.T) {
	for name, origin := range map[string]string{"unknown origin": "https://evil.example", "no origin": ""} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			corsHandler().ServeHTTP(rec, request(http.MethodGet, "/items/1", origin, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("Access-Control-Allow-Origin = %q, want none", got)
			}
			// A cache that stored this answer must not hand it to an allowed
			// origin, which needs the header.
			if got := rec.Header().Get("Vary"); got != "Origin" {
				t.Errorf("Vary = %q, want Origin", got)
			}
		})
	}
}

// An OPTIONS request that is not a preflight still reaches the router.
func TestCORSPlainOptionsReachesTheRouter(t *testing.T) {
	rec := httptest.NewRecorder()
	corsHandler().ServeHTTP(rec, request(http.MethodOptions, "/items/1", webOrigin, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

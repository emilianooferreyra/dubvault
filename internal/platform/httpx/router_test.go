package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	})
	// A handler's own 404 must pass through untouched.
	mux.HandleFunc("GET /missing", func(w http.ResponseWriter, _ *http.Request) {
		WriteError(w, http.StatusNotFound, "not_found", "item not found")
	})
	return mux
}

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func errorOf(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %q (%v)", rec.Body.String(), err)
	}
	return body.Error.Code, body.Error.Message
}

func TestRouterErrorsUnknownRoute(t *testing.T) {
	rec := serve(RouterErrors(testMux()), http.MethodGet, "/nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if code, msg := errorOf(t, rec); code != "route_not_found" || msg != "no route for GET /nope" {
		t.Errorf("error = %q %q", code, msg)
	}
}

func TestRouterErrorsWrongMethod(t *testing.T) {
	rec := serve(RouterErrors(testMux()), http.MethodDelete, "/items/1")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", allow)
	}
	if code, msg := errorOf(t, rec); code != "method_not_allowed" || msg != "DELETE is not allowed on /items/1 (allowed: GET, HEAD)" {
		t.Errorf("error = %q %q", code, msg)
	}
}

// Matched routes keep their own responses, including their own 404s.
func TestRouterErrorsLeavesRoutesAlone(t *testing.T) {
	h := RouterErrors(testMux())

	if rec := serve(h, http.MethodGet, "/items/1"); rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":\"yes\"}\n" {
		t.Errorf("matched route = %d %q", rec.Code, rec.Body.String())
	}
	rec := serve(h, http.MethodGet, "/missing")
	if code, msg := errorOf(t, rec); rec.Code != http.StatusNotFound || code != "not_found" || msg != "item not found" {
		t.Errorf("handler 404 = %d %q %q", rec.Code, code, msg)
	}
}

package httpx

import (
	"fmt"
	"net/http"
)

// RouterErrors gives the mux's own 404 (no route) and 405 (wrong method)
// responses the API's JSON error shape; net/http writes them as plain text.
// Requests that match a route are served as they are, so a handler's own 404
// keeps its code and message.
func RouterErrors(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An empty pattern means no route matched: the mux answers 404 or 405
		// itself (or redirects, which passes through).
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(&routerErrorWriter{ResponseWriter: w, r: r}, r)
	})
}

// routerErrorWriter replaces the mux's plain-text 404 and 405 bodies. The mux
// still decides the status and sets Allow, so the 404/405 choice stays its own.
type routerErrorWriter struct {
	http.ResponseWriter
	r        *http.Request
	replaced bool
}

func (w *routerErrorWriter) WriteHeader(status int) {
	var code, message string
	switch status {
	case http.StatusNotFound:
		code, message = "route_not_found", fmt.Sprintf("no route for %s %s", w.r.Method, w.r.URL.Path)
	case http.StatusMethodNotAllowed:
		code, message = "method_not_allowed", fmt.Sprintf("%s is not allowed on %s (allowed: %s)",
			w.r.Method, w.r.URL.Path, w.Header().Get("Allow"))
	default:
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.replaced = true
	// http.Error already set these for its text body.
	w.Header().Del("X-Content-Type-Options")
	WriteError(w.ResponseWriter, status, code, message)
}

// Write drops the mux's text body once the JSON one is written.
func (w *routerErrorWriter) Write(b []byte) (int, error) {
	if w.replaced {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

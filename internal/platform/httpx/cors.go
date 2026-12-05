package httpx

import (
	"net/http"
	"strconv"
)

// corsMaxAge is how long, in seconds, a browser reuses a preflight answer.
const corsMaxAge = 10 * 60

// CORS lets browser clients on the allowed origins call the API. Each origin
// is scheme://host[:port], exactly as browsers send it in the Origin header.
//
// A preflight (OPTIONS with Access-Control-Request-Method) from an allowed
// origin is answered here, before the mux, whose routes only declare GET, POST
// and PUT. From any other origin it gets a 403. Other requests are always
// served; an allowed origin also gets Access-Control-Allow-Origin, so the
// browser lets the app read the response, errors included.
//
// Only browsers enforce CORS: mobile apps and curl send no Origin and are not
// affected. /media sets its own header, open to any origin.
func CORS(allowedOrigins []string, next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The answer depends on the origin, even with none: a cache must not
		// hand a response without the header to an allowed origin.
		w.Header().Add("Vary", "Origin")
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""

		switch {
		case !allowed[origin] && preflight:
			WriteError(w, http.StatusForbidden, "origin_not_allowed",
				"origin "+origin+" is not allowed; add it to CORS_ALLOWED_ORIGINS")
		case !allowed[origin]:
			next.ServeHTTP(w, r)
		case preflight:
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT")
			h.Set("Access-Control-Allow-Headers", "Content-Type, X-User-ID")
			h.Set("Access-Control-Max-Age", strconv.Itoa(corsMaxAge))
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Access-Control-Allow-Origin", origin)
			next.ServeHTTP(w, r)
		}
	})
}

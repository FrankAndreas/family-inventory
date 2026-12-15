package api

// CORS as the Python backend's Starlette CORSMiddleware is set up in main.py: the listed origins, every method and
// header, X-Hub-Renew exposed, no credentials (the browser tests log in with a Bearer token).

import (
	"net/http"
	"slices"
	"strings"
)

// allMethods is Starlette's ALL_METHODS (allow_methods=["*"]).
var allMethods = []string{"DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT", "QUERY"}

func cors(next http.Handler, origins []string) http.Handler {
	allowAll := slices.Contains(origins, "*")
	allowed := func(origin string) bool { return allowAll || slices.Contains(origins, origin) }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin, hasOrigin := r.Header["Origin"]
		_, preflight := r.Header["Access-Control-Request-Method"]
		h := w.Header()
		if hasOrigin && r.Method == http.MethodOptions && preflight {
			h.Set("Vary", "Origin, Access-Control-Request-Method, Access-Control-Request-Headers, Access-Control-Request-Private-Network")
			if allowAll {
				h.Set("Access-Control-Allow-Origin", "*")
			}
			h.Set("Access-Control-Allow-Methods", strings.Join(allMethods, ", "))
			h.Set("Access-Control-Max-Age", "600")
			var failures []string
			if allowed(origin[0]) {
				if !allowAll {
					h.Set("Access-Control-Allow-Origin", origin[0])
				}
			} else {
				failures = append(failures, "origin")
			}
			if !slices.Contains(allMethods, r.Header.Get("Access-Control-Request-Method")) {
				failures = append(failures, "method")
			}
			if requested, ok := r.Header["Access-Control-Request-Headers"]; ok {
				h.Set("Access-Control-Allow-Headers", requested[0])
			}
			if _, ok := r.Header["Access-Control-Request-Private-Network"]; ok {
				failures = append(failures, "private-network")
			}
			h.Set("Content-Type", "text/plain; charset=utf-8")
			if failures != nil {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte("Disallowed CORS " + strings.Join(failures, ", ")))
				return
			}
			_, _ = w.Write([]byte("OK"))
			return
		}
		if hasOrigin {
			if allowAll {
				h.Set("Access-Control-Allow-Origin", "*")
			}
			h.Set("Access-Control-Expose-Headers", "X-Hub-Renew")
		}
		if hasOrigin && !allowAll && allowed(origin[0]) {
			h.Set("Access-Control-Allow-Origin", origin[0])
		}
		h.Add("Vary", "Origin")
		next.ServeHTTP(w, r)
	})
}

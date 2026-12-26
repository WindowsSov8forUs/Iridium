package server

import (
	"net/http"
	"strings"
)

// legacy answers every 0.1 /api path with no route: 404, not the web app's page (docs/api.md "请求").
// The last three kept (/api/exec, /api/cli, /api/pair) served executors, ir join and the dsh plugin
// from before v0.2.1; none is left.
func legacy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; p == "/api" || strings.HasPrefix(p, "/api/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

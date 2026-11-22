package httpapi

import "net/http"

// cors sets the CORS and Private Network Access headers the TV app (a web
// page on another origin) needs. Every OPTIONS request is a preflight and
// gets 204 right away, before routing and authentication; every other
// response (errors, playlists, segments, subtitles and images too) gets
// Access-Control-Allow-Origin: *. The TV API never uses cookies, so * is
// safe.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "authorization, content-type")
			h.Set("Access-Control-Allow-Private-Network", "true")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

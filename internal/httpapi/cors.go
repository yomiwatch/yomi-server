package httpapi

import "net/http"

// cors sets the CORS and Private Network Access headers the TV app (a web
// page on another origin) needs. Every OPTIONS request is a preflight and
// gets 204 right away, before routing and authentication; every other
// response (errors, playlists, segments, subtitles and images too) gets
// Access-Control-Allow-Origin: *.
//
// The user cookie (yomi_user, see web_auth.go) stays safe under *:
//   - CORS with credentials needs the exact origin and
//     Access-Control-Allow-Credentials: true; with * (and no
//     Allow-Credentials) a credentialed preflight fails, so a non-simple
//     request (JSON, PUT, DELETE) with the cookie is never sent, and the
//     answer to a simple one cannot be read by the other site;
//   - the cookie is SameSite=Strict, so a request started by another site
//     (a form, a link, an image) does not carry it at all;
//   - a cookie request with a method other than GET/HEAD must be JSON (415
//     json_required otherwise), which a cross-site form cannot send without
//     a preflight.
//
// The headers are never changed to echo the Origin or to allow
// credentials; the TVs (on another origin) only use bearer tokens.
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

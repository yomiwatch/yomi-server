package httpapi

import (
	"net"
	"net/http"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/auth"
)

// browserRequest reports whether r is one the Host check protects
// against DNS rebinding: a browser path (browserPath) or any request with
// a user cookie (either name). Other requests need a bearer token, which a
// rebinding site does not have.
func browserRequest(r *http.Request) bool {
	if browserPath(r.URL.Path) {
		return true
	}
	for _, c := range r.Cookies() {
		if c.Name == auth.SecureUserCookie || c.Name == auth.PlainUserCookie {
			return true
		}
	}
	return false
}

// securityHeaders sets the headers every response of the port gets:
// nosniff and no referrer, HSTS over TLS (without includeSubDomains or
// preload: the other names under yomi.direct are not ours to pin), and on
// the pages (everything outside /api/: the web app and the admin
// screen) no framing, its own
// browsing context group, and of the powerful features only the camera.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("X-Frame-Options", "DENY")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=()")
		}
		next.ServeHTTP(w, r)
	})
}

// hostName is the host of a Host header or URL host, lower case, without
// the port, brackets or a trailing dot.
func hostName(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

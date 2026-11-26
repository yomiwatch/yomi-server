package httpapi

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// allowedTVHost: the TV port accepts the same names as the admin port
// (allowedAdminHost: IP addresses, names without a dot, .local, the
// custom URL's host, the Connect name, its LAN name and AdminHosts). Any
// other name means a site is sending the user's browser here (DNS
// rebinding).
func (a *API) allowedTVHost(hostport string) bool { return a.knownHost(hostport) }

// tvHosts refuses unknown Host names (403 host_not_allowed) for browser
// requests (browserRequest); the bearer-token TV API answers on any name,
// so a TV paired with a manually entered address works without that name
// being known. With
// Yomi Connect, keeps the web app on one address: WebURL(). On any other
// name (the LAN name lan.<id>.s.yomi.watch, an IP address) only the TV
// API is served: a page (GET/HEAD outside /api/) redirects 308 to the
// same path on WebURL(), and /api/v1/web/ answers 403 wrong_address, so
// the user cookie and the web app's origin are always those of WebURL().
// Hostnames are compared without the port, so a request on the internal
// port for a web address with another external port (or none, for 443)
// is served, never redirected.
func (a *API) tvHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if browserRequest(r) && !a.allowedTVHost(r.Host) {
			writeError(w, http.StatusForbidden, apierr.CodeHostNotAllowed, "unknown address for this server; use the server's own address")
			return
		}
		if a.address().mode != AddressConnect || strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/v1/web/") {
			next.ServeHTTP(w, r)
			return
		}
		web := ""
		if a.cfg.WebURL != nil {
			web = strings.TrimRight(a.cfg.WebURL(), "/")
		}
		u, err := url.Parse(web)
		if web == "" || err != nil || hostName(u.Host) == hostName(r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/"):
			writeError(w, http.StatusForbidden, apierr.CodeWrongAddress, "the web app and its API are only on "+web)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			http.Redirect(w, r, web+r.URL.RequestURI(), http.StatusPermanentRedirect)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// internetGate answers 403 internet_off to clients that are not local
// (tvClientIP) while the address is Yomi Connect and internet access is
// off (no internet port set), so a port forwarding rule left in the router
// exposes nothing. It answers after the TLS handshake rather than closing
// the connection: Connect's reachability check, made before turning it
// on, only does the handshake, and a TV outside the home gets a clear
// error instead of a network failure. With an own address the user's
// proxy decides who gets in.
func (a *API) internetGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.address().mode == AddressConnect && a.cfg.Connect != nil && a.cfg.Connect.Internet().Port == 0 &&
			!localClient(a.tvClientIP(r)) {
			writeError(w, http.StatusForbidden, apierr.CodeInternetOff, "internet access to this server is off; it only answers on the home network")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// browserRequest reports whether r is one the Host check protects
// against DNS rebinding: a web app page (outside /api/), the web API
// (/api/v1/web/) or any request with the user cookie. Other requests need
// a bearer token, which a rebinding site does not have.
func browserRequest(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/api/v1/web/") {
		return true
	}
	_, err := r.Cookie(userCookie)
	return err == nil
}

// securityHeaders sets the headers every response of the TV port gets:
// nosniff and no referrer, HSTS over TLS (without includeSubDomains or
// preload: the other names under yomi.watch are not ours to pin), and on
// the web app's pages (everything outside /api/) no framing, its own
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

package httpapi

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
)

// requestOrigin is the origin the browser of r is on, and whether it is
// secure (https): https://<Host> over TLS; the custom URL's origin on its
// host in custom-URL mode (the user's proxy terminated TLS, or not, as
// the URL says); else http://<Host>. X-Forwarded-Proto is never read: any
// client can send it.
func (a *API) requestOrigin(r *http.Request) (origin string, secure bool) {
	if r.TLS != nil {
		return "https://" + r.Host, true
	}
	if a.customHost(r) {
		if u, err := url.Parse(a.address().customURL); err == nil {
			return u.Scheme + "://" + u.Host, u.Scheme == "https"
		}
	}
	return "http://" + r.Host, false
}

// userCookieName is the name of the user cookie for r: the __Host- one on
// a secure origin, the plain one on plain http (a browser refuses a
// Secure cookie there). A request only counts the name of its own origin,
// so a cookie of the other scheme means signed out.
func (a *API) userCookieName(r *http.Request) string {
	if _, secure := a.requestOrigin(r); secure {
		return auth.SecureUserCookie
	}
	return auth.PlainUserCookie
}

// originCheck answers 403 origin_mismatch to a change (any method but
// GET, HEAD and OPTIONS) whose Origin header is missing or is not the
// request's own (requestOrigin): every change under /admin/api and
// /api/v1/web, bearer or not; elsewhere a change that carries a user
// cookie. A browser shares
// cookies across the ports of one name and counts the other ports as the
// same site, so SameSite=Strict does not stop a page of another service
// on this name (Unraid on 443 of the Connect name, say); its Origin
// differs. Outside /admin/api and /api/v1/web, bearer-token requests
// without cookies (the TVs, the iOS app) are exempt.
func (a *API) originCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if originChecked(r) {
			own, _ := a.requestOrigin(r)
			o, ok := normalOrigin(r.Header.Get("Origin"))
			if want, _ := normalOrigin(own); !ok || o != want {
				writeError(w, http.StatusForbidden, apierr.CodeOriginMismatch, "this request came from another site or address and was refused")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// originChecked reports whether originCheck looks at r.
func originChecked(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return under(r.URL.Path, "/admin/api") || under(r.URL.Path, "/api/v1/web") || hasSessionCookie(r)
}

// hasSessionCookie reports whether r carries a user cookie (either name).
func hasSessionCookie(r *http.Request) bool {
	for _, c := range r.Cookies() {
		switch c.Name {
		case auth.SecureUserCookie, auth.PlainUserCookie:
			return true
		}
	}
	return false
}

// normalOrigin returns origin (scheme://host[:port]) with scheme and host
// in lower case and the default port (:80 for http, :443 for https) left
// out; false for anything else ("null", a path, another scheme).
func normalOrigin(origin string) (string, bool) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), true
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host, true
}

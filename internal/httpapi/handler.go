package httpapi

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/webapp"
)

// Handler returns the handler of the server's one port (YOMI_PORT), which
// takes plain http and https on the same socket (listen.Sniff). It serves
// the admin screen and its API under /admin/ (adminHandler), the TV and
// web API under /api/ (apiHandler) and the web app everywhere else.
//
// The rules, in this order:
//  1. securityHeaders on every response, refused ones too.
//  2. The Host check against DNS rebinding for browser requests, and the
//     Connect LAN name for the TVs only (hostCheck).
//  3. Plain http only from the home network (httpsGate).
//  4. Nothing from outside while internet access is off (internetGate).
//  5. The admin screen only from the home network (adminGate).
//  6. A change from a browser must come from the request's own origin
//     (originCheck).
//
// "From outside" is one rule for 3 to 5: outside.
func (a *API) Handler() http.Handler {
	root := http.NewServeMux()
	admin := a.adminHandler()
	root.Handle("/admin/", admin)
	root.Handle("/admin", admin)
	root.Handle("/api/", a.apiHandler())
	root.Handle("/web/", webapp.Handler())
	root.Handle("GET /{$}", http.RedirectHandler("/web/", http.StatusPermanentRedirect))
	return securityHeaders(a.apiCORS(a.hostCheck(a.httpsGate(a.internetGate(a.adminGate(a.originCheck(root)))))))
}

// apiCORS gives the gates' refusals on /api/ the CORS headers of the TV
// API (cors), so the TV app, a page on another origin, reads the code
// instead of seeing a network error. The admin screen and the web app get
// none. cors itself stays on the API routes (it also answers preflights).
func (a *API) apiCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if under(r.URL.Path, "/api") {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		next.ServeHTTP(w, r)
	})
}

// hostCheck refuses browser requests (browserRequest: the admin screen,
// the web app, the web API and anything with the user cookie) on a name
// the server does not know (knownHost): 403 host_not_allowed. Such a name
// means a site is sending the user's browser here (DNS rebinding). The
// bearer-token TV API answers on any name, so a TV paired with a manually
// entered address works without that name being known.
//
// The Connect LAN name (lan.<id>.yomi.direct) is for the apps only: every
// browser path (browserPath: the admin screen, the web app and the web
// API) answers 403 wrong_address there, so no cookie and no browser
// origin is ever that of the LAN name. The one exception is the web API
// called by an app (appWebRequest: a bearer token, no cookie, not the
// password login), so the iPhone app plays over the home network too.
func (a *API) hostCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if browserRequest(r) && !a.knownHost(r.Host) {
			writeError(w, http.StatusForbidden, apierr.CodeHostNotAllowed, "unknown address for this server; use the server's own address")
			return
		}
		if a.lanName(r.Host) && browserPath(r.URL.Path) && !appWebRequest(r) {
			writeError(w, http.StatusForbidden, apierr.CodeWrongAddress, "this address is for the TVs only; open Yomi on the server's web address")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// httpsGate answers 403 https_required to a plain-http request from
// outside (outside), so a router forward straight to the port never
// takes passwords in the clear. The one exception is a request on the
// custom URL's host in custom-URL mode: the user's proxy terminated TLS
// and speaks plain http to the port. On the home network plain http
// stays: before an address is chosen there is no certificate, and
// http://<ip> must keep working.
func (a *API) httpsGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil && a.outside(r) && !a.customHost(r) {
			writeError(w, http.StatusForbidden, apierr.CodeHTTPSRequired, "use https to reach this server from outside the home network")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// internetGate answers 403 internet_off to requests from outside
// (outside) while internet access is off: before an address is chosen,
// and with Yomi Connect while no internet port is set, so a port
// forwarding rule left in the router exposes nothing. It answers after
// the TLS handshake rather than closing the connection: Connect's
// reachability check, made before turning it on, only does the
// handshake, and a TV outside the home gets a clear error instead of a
// network failure. With an own address the user's proxy decides who gets
// in.
func (a *API) internetGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.outside(r) && !a.internetOn() {
			writeError(w, http.StatusForbidden, apierr.CodeInternetOff, "internet access to this server is off; it only answers on the home network")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// internetOn reports whether requests from outside may reach the server
// at all: in custom-URL mode always (the proxy decides), with Yomi
// Connect only while an internet port is set (in VPS mode always: the
// server is on the internet anyway), before an address is chosen never.
func (a *API) internetOn() bool {
	switch a.address().mode {
	case AddressCustom:
		return true
	case AddressConnect:
		if a.cfg.VPS {
			return true
		}
		return a.cfg.Connect != nil && a.cfg.Connect.Internet().Port != 0
	default:
		return false
	}
}

// adminGate answers 403 admin_lan_only to the admin screen and its API
// (adminPath) from outside (outside), unless the admin switch allows it
// (adminFromOutsideAllowed) or, in VPS mode before setup, the setup token
// opens the setup page (setupTokenOpens). The setup link itself
// (?setup=<token>, setupLink) is answered here in VPS mode.
func (a *API) adminGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !adminPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if a.setupLink(w, r) {
			return
		}
		if a.outside(r) && !a.adminFromOutsideAllowed() {
			pass, handled := a.setupTokenOpens(w, r)
			if handled {
				return
			}
			if !pass {
				writeAdminLANOnly(w)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// adminFromOutsideAllowed reports whether the admin screen may be used
// from outside the home network: the admin switch (internet_admin) while
// it is available (the stored flag alone is not trusted: the mode may
// have changed while the server was down). In VPS mode always: the only
// way in is from outside, so the owner would otherwise lock themselves
// out; https, the sign-in rate limits and lockouts still apply. Except
// before setup: then only the setup token opens the setup page
// (setupTokenOpens), so nobody else creates the first administrator.
func (a *API) adminFromOutsideAllowed() bool {
	if a.cfg.VPS {
		return !a.setupPending()
	}
	return a.internetAdmin.Load() && a.adminAvailable()
}

// customHost reports whether r is on the custom URL's host while the
// address mode is custom: a request that came through the user's proxy
// (which must pass the original Host).
func (a *API) customHost(r *http.Request) bool {
	ad := a.address()
	if ad.mode != AddressCustom || ad.customURL == "" {
		return false
	}
	u, err := url.Parse(ad.customURL)
	return err == nil && u.Host != "" && hostName(u.Host) == hostName(r.Host)
}

// lanName reports whether hostport is the Connect LAN name.
func (a *API) lanName(hostport string) bool {
	if a.cfg.Connect == nil {
		return false
	}
	lan := a.cfg.Connect.LANHostname()
	return lan != "" && hostName(lan) == hostName(hostport)
}

// appWebRequest reports whether r is a call of the web API by an app (the
// iPhone app): signed in with a bearer token, without a user cookie, and
// not the password login, which a browser could use to get a cookie.
func appWebRequest(r *http.Request) bool {
	if !under(r.URL.Path, "/api/v1/web") || hasSessionCookie(r) {
		return false
	}
	if r.Method == http.MethodPost && path.Clean(r.URL.Path) == "/api/v1/web/login" {
		return false
	}
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	return ok && strings.EqualFold(scheme, "Bearer") && token != ""
}

// adminPath reports whether p is the admin screen or its API.
func adminPath(p string) bool { return under(p, "/admin") }

// browserPath reports whether p is for browsers: everything outside /api/
// (the admin screen and the web app) and the web API (/api/v1/web/).
func browserPath(p string) bool {
	return !under(p, "/api") || under(p, "/api/v1/web")
}

// under reports whether the cleaned p is dir or inside it. The gates look
// at the cleaned, decoded path, so dot segments or doubled slashes never
// sort a request differently from where it ends up. That holds only
// without encoded slashes: the mux does not split a segment at %2F, so a
// path with escapes (RawPath set) can clean to another place than the
// one it is routed to (setupAllowedPath refuses those).
func under(p, dir string) bool {
	p = path.Clean("/" + p)
	return p == dir || strings.HasPrefix(p, dir+"/")
}

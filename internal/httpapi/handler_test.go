package httpapi

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
)

// The port's handler from a LAN browser on the server's IP over plain
// http: the admin API, the TV API, the redirect to the admin UI and the
// web app all answer on one port.
func TestHandlerRoutes(t *testing.T) {
	e := newEnv(t)
	lan := []reqOpt{withRemote("192.168.1.5:1"), withHost("192.168.1.10:8098")}

	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, lan...)
	wantStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("setup: Content-Type = %q", ct)
	}

	w = e.do(e.h, "GET", "/api/v1/server", nil, lan...)
	wantStatus(t, w, http.StatusUnauthorized)

	w = e.do(e.h, "GET", "/admin", nil, lan...)
	wantStatus(t, w, http.StatusPermanentRedirect)
	if loc := w.Header().Get("Location"); loc != "/admin/" {
		t.Errorf("/admin: Location = %q", loc)
	}

	index, err := os.ReadFile("../webapp/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	w = e.do(e.h, "GET", "/web/login", nil, lan...)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != string(index) {
		t.Errorf("/web/login: body is not the web app's index.html: %q", w.Body)
	}

	// Unknown admin API paths stay a JSON 404, not a page.
	w = e.do(e.h, "GET", "/admin/api/v2/nothing", nil, lan...)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, apierr.CodeNotFound)
}

// A router forward straight to the port must never take passwords in
// the clear: plain http from outside is refused on every path, before
// the internet and admin gates.
func TestHTTPSRequiredFromOutside(t *testing.T) {
	e := newGuardEnv(t)
	e.internetOn(8098)
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098")}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/web/login"},
		{"POST", "/api/v1/web/login"},
		{"GET", "/admin/"},
	} {
		w := e.do(e.h, tc.method, tc.path, loginBody("bram", "secret-password-1"), out...)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHTTPSRequired)
	}
	w := e.do(e.h, "GET", "/web/login", nil, append(out, withTLS)...)
	if w.Code == http.StatusForbidden {
		t.Fatalf("over TLS: %d %s", w.Code, w.Body)
	}
	// A bearer request (a TV) over plain http from outside is refused too.
	tok := e.pair("Living room")
	w = e.do(e.h, "GET", "/api/v1/server", nil, append(out, withBearer(tok))...)
	wantError(t, w, apierr.CodeHTTPSRequired)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, append(out, withBearer(tok), withTLS)...), http.StatusOK)
}

// In custom-URL mode the user's proxy terminates TLS and speaks plain
// http to the port: requests on the custom URL's host pass rule 3, any
// other host from outside does not.
func TestHTTPSRequiredCustomHostExempt(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://tv.example.org", "setting"
	})
	w := e.do(e.h, "GET", "/api/v1/web/server", nil, withRemote("203.0.113.9:1"), withHost("tv.example.org"))
	wantStatus(t, w, http.StatusOK)
	// The proxy on the LAN, passing the original Host: also served.
	w = e.do(e.h, "GET", "/api/v1/web/server", nil, withRemote("192.168.1.2:1"), withHost("tv.example.org"))
	wantStatus(t, w, http.StatusOK)
	w = e.do(e.h, "GET", "/api/v1/web/server", nil, withRemote("203.0.113.9:1"), withHost("203.0.113.1:8098"))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeHTTPSRequired)
}

// Before an address is chosen the server answers only the home network.
func TestInternetGateUnsetMode(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Connect = nil })
	for _, path := range []string{"/admin/api/v1/setup", "/api/v1/web/server", "/login"} {
		w := e.do(e.h, "GET", path, nil, withRemote("203.0.113.9:1"), withHost("203.0.113.1:8098"), withTLS)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeInternetOff)
	}
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("192.168.1.5:1"), withHost("192.168.1.10:8098"))
	wantStatus(t, w, http.StatusOK)
}

// With internet access on, the web app and the TV API are reachable from
// outside; the admin screen and its API are not (the admin switch is
// off).
func TestAdminGateFromOutside(t *testing.T) {
	e := newGuardEnv(t)
	e.internetOn(8098)
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098"), withTLS}
	for _, path := range []string{"/admin/api/v1/setup", "/admin/", "/admin/assets/x.js", "/admin/api/v2/nothing"} {
		w := e.do(e.h, "GET", path, nil, out...)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeAdminLANOnly)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, out...), http.StatusUnauthorized)
}

// A proxy that is not in YOMI_TRUSTED_PROXIES: the real client is
// unknown, so it counts as outside and the admin screen is refused, also
// when the peer is on the LAN.
func TestAdminGateUntrustedProxy(t *testing.T) {
	e := newGuardEnv(t)
	e.internetOn(8098)
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("192.168.1.2:1"),
		withHeader("X-Forwarded-For", "203.0.113.9"), withHost("abc.s.yomi.watch:8098"), withTLS)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeAdminLANOnly)
}

// Custom-URL mode: the proxy is usually on the LAN, so its peer address
// looks local. A request on the custom URL's host counts as outside, so
// the admin screen is not exposed through the proxy; on the server's IP
// the admin screen still answers.
func TestAdminGateThroughCustomProxy(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://tv.example.org", "setting"
	})
	for _, host := range []string{"tv.example.org", "TV.example.org.:443"} {
		for _, path := range []string{"/admin/api/v1/setup", "/admin/", "/admin"} {
			w := e.do(e.h, "GET", path, nil, withRemote("192.168.1.2:1"), withHost(host))
			wantStatus(t, w, http.StatusForbidden)
			wantError(t, w, apierr.CodeAdminLANOnly)
		}
	}
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("192.168.1.5:1"), withHost("192.168.1.10:8098"))
	wantStatus(t, w, http.StatusOK)
}

// DNS rebinding: a browser sent here under a name the server does not
// know is refused on the admin screen and the web app; a bearer request
// (a TV paired by a manually entered address) is not refused for its
// host.
func TestUnknownHost(t *testing.T) {
	e := newEnv(t)
	evil := []reqOpt{withRemote("192.168.1.5:1"), withHost("evil.example")}
	for _, path := range []string{"/admin/", "/admin/api/v1/setup", "/web/", "/"} {
		w := e.do(e.h, "GET", path, nil, evil...)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
	// A user cookie (either name) makes any request a browser request,
	// also on the TV API.
	for _, name := range []string{auth.SecureUserCookie, auth.PlainUserCookie} {
		w := e.do(e.h, "GET", "/api/v1/server", nil, append(evil, withCookie(&http.Cookie{Name: name, Value: "x"}))...)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}

	tok := e.pair("Living room")
	w := e.do(e.h, "GET", "/api/v1/server", nil, append(evil, withBearer(tok))...)
	wantStatus(t, w, http.StatusOK)
}

// The Connect LAN name is for the TVs only: the web app and its API are
// refused there, the TV API is served.
func TestLANNameNotForBrowsers(t *testing.T) {
	e := newGuardEnv(t)
	lan := []reqOpt{withHost(guardLAN), withTLS}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/web/me"},
		{"POST", "/api/v1/web/login"},
		{"GET", "/web/login"},
		{"GET", "/"},
	} {
		w := e.do(e.h, tc.method, tc.path, loginBody("bram", "secret-password-1"), lan...)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeWrongAddress)
	}
	tok := e.pair("Living room")
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, append(lan, withBearer(tok))...), http.StatusOK)
}

// http://<ip> must keep working in Connect mode: no redirect to the
// Connect name (the first setup and a browser without the name use it).
func TestIPNotRedirected(t *testing.T) {
	e := newGuardEnv(t)
	ip := []reqOpt{withRemote("192.168.1.5:1"), withHost("192.168.1.10:8098")}
	wantStatus(t, e.do(e.h, "GET", "/web/login", nil, ip...), http.StatusOK)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/web/server", nil, ip...), http.StatusOK)
}

// Dot segments and doubled slashes must not get a request past the gates:
// the checks look at the cleaned path, as the mux does. From outside (TLS,
// internet on) such a path to the admin screen never answers 200; a 403
// or the mux's redirect to the clean path is fine.
func TestDotSegmentsToAdmin(t *testing.T) {
	e := newGuardEnv(t)
	e.internetOn(8098)
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098"), withTLS}
	for _, path := range []string{"//admin/", "/api/../admin/api/v1/setup", "/api/v1/../../admin/", "/x/..//admin/api/v1/setup"} {
		w := e.do(e.h, "GET", path, nil, out...)
		if w.Code == http.StatusOK {
			t.Errorf("%s from outside: 200 %s", path, w.Body)
		}
	}
	// The Host check uses the cleaned path too: under an unknown name a
	// path that looks like the TV API but is the admin screen or the web
	// app is refused outright.
	for _, path := range []string{"/api/../admin/", "/api/v1/../../login", "/api/../api/v1/web/me"} {
		w := e.do(e.h, "GET", path, nil, withRemote("192.168.1.5:1"), withHost("evil.example"))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
	// And so does the LAN name check.
	w := e.do(e.h, "GET", "/api/../admin/api/v1/setup", nil, withHost(guardLAN), withTLS)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeWrongAddress)
}

// The web app lives under /web/; the root sends browsers there and the
// old root paths are not the web app.
func TestRootToWeb(t *testing.T) {
	e := newEnv(t)
	lan := []reqOpt{withRemote("192.168.1.2:1")}
	w := e.do(e.h, "GET", "/", nil, lan...)
	wantStatus(t, w, http.StatusPermanentRedirect)
	if loc := w.Header().Get("Location"); loc != "/web/" {
		t.Errorf("/: Location = %q", loc)
	}
	wantStatus(t, e.do(e.h, "GET", "/login", nil, lan...), http.StatusNotFound)
	wantStatus(t, e.do(e.h, "GET", "/web/", nil, lan...), http.StatusOK)
}

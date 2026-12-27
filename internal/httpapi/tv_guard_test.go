package httpapi

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
)

const (
	guardWebURL = "https://abc.yomi.direct:8098"
	guardLANURL = "https://lan.abc.yomi.direct:8098"
	guardLAN    = "lan.abc.yomi.direct:8098"
)

// newGuardEnv is a Connect server with a LAN name and the web address
// https://abc.yomi.direct:8098.
func newGuardEnv(t *testing.T, opts ...func(*Config)) *env {
	t.Helper()
	urls := func(c *Config) {
		c.WebURL = func() string { return guardWebURL }
		c.LANURL = func() string { return guardLANURL }
	}
	e := newEnv(t, append([]func(*Config){urls}, opts...)...)
	e.connect.internet.LANSupported = true
	return e
}

func withHost(h string) reqOpt { return func(r *http.Request) { r.Host = h } }
func withTLS(r *http.Request)  { r.TLS = &tls.ConnectionState{} }

func TestTVHostUnknownRefused(t *testing.T) {
	e := newGuardEnv(t)
	for _, path := range []string{"/api/v1/web/server", "/web/", "/web/invite/x"} {
		w := e.do(e.h, "GET", path, nil, withHost("evil.example"))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
}

func TestTVHostLANNameServesTVAPI(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Living room")
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), withHost(guardLAN))
	wantStatus(t, w, http.StatusOK)
	// Pairing works on the LAN name too.
	w = e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Tv"}, withHost(guardLAN))
	wantStatus(t, w, http.StatusOK)
}

func TestWebAPIOnLANNameRefused(t *testing.T) {
	e := newGuardEnv(t)
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/v1/web/login"},
		{"GET", "/api/v1/web/server"},
	} {
		w := e.do(e.h, tc.method, tc.path, loginBody("bram", "secret-password-1"), withHost(guardLAN))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeWrongAddress)
	}
}

func TestConnectNameIgnoresPort(t *testing.T) {
	// Internet access on external port 443: the web address has no port,
	// while the request arrives on the internal port 8098 with the port in
	// the Host header. It must be served on any of these forms.
	e := newGuardEnv(t, func(c *Config) { c.WebURL = func() string { return "https://abc.yomi.direct" } })
	for _, host := range []string{"abc.yomi.direct:8098", "abc.yomi.direct", "ABC.yomi.direct.:443"} {
		w := e.do(e.h, "GET", "/web/", nil, withHost(host))
		wantStatus(t, w, http.StatusOK)
		w = e.do(e.h, "GET", "/api/v1/web/server", nil, withHost(host))
		wantStatus(t, w, http.StatusOK)
	}
}

func TestCustomModeServesIPAndCustomHost(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.CustomURL, c.CustomURLSource = "https://tv.example.com", "setting"
		c.WebURL = func() string { return "https://tv.example.com" }
	})
	for _, host := range []string{"192.168.1.5:8098", "tv.example.com"} {
		wantStatus(t, e.do(e.h, "GET", "/web/", nil, withHost(host)), http.StatusOK)
		wantStatus(t, e.do(e.h, "GET", "/api/v1/web/server", nil, withHost(host)), http.StatusOK)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newGuardEnv(t)
	host := withHost("abc.yomi.direct:8098")
	common := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
	}
	page := map[string]string{
		"X-Frame-Options":            "DENY",
		"Cross-Origin-Opener-Policy": "same-origin",
		"Permissions-Policy":         "camera=(self), microphone=(), geolocation=()",
	}
	want := func(w interface{ Header() http.Header }, name string, hs map[string]string) {
		t.Helper()
		for k, v := range hs {
			if got := w.Header().Get(k); got != v {
				t.Errorf("%s: %s = %q, want %q", name, k, got, v)
			}
		}
	}

	api := e.do(e.h, "GET", "/api/v1/web/server", nil, host, withTLS)
	wantStatus(t, api, http.StatusOK)
	want(api, "api", common)
	want(api, "api", map[string]string{"Strict-Transport-Security": "max-age=31536000"})
	for k := range page {
		if v := api.Header().Get(k); v != "" {
			t.Errorf("api: %s = %q, want none", k, v)
		}
	}
	if api.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("api: CORS header lost")
	}

	root := e.do(e.h, "GET", "/web/", nil, host, withTLS)
	wantStatus(t, root, http.StatusOK)
	want(root, "page", common)
	want(root, "page", page)
	want(root, "page", map[string]string{"Strict-Transport-Security": "max-age=31536000"})
	if root.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("page: CSP lost")
	}

	// Refused requests carry the common headers too.
	refused := e.do(e.h, "GET", "/api/v1/web/server", nil, withHost("evil.example"), withTLS)
	wantStatus(t, refused, http.StatusForbidden)
	want(refused, "refused", common)

	plain := e.do(e.h, "GET", "/", nil, host)
	want(plain, "plain", common)
	if v := plain.Header().Get("Strict-Transport-Security"); v != "" {
		t.Errorf("without TLS: Strict-Transport-Security = %q", v)
	}
}

func TestServerInfoGivesURLs(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Living room")
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), withHost(guardLAN))
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[map[string]any](t, w)
	if got["url"] != guardWebURL || got["lanUrl"] != guardLANURL {
		t.Fatalf("url %v, lanUrl %v", got["url"], got["lanUrl"])
	}

	// Without addresses both are "".
	e = newEnv(t)
	tok = e.pair("Living room")
	got = decodeBody[map[string]any](t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok)))
	if got["url"] != "" || got["lanUrl"] != "" {
		t.Fatalf("no address: url %v, lanUrl %v", got["url"], got["lanUrl"])
	}
}

// The Connect LAN name is for the TVs only: the admin screen and its API
// answer 403 wrong_address there too, also with a valid administrator's user cookie.
func TestAdminRefusedOnLANName(t *testing.T) {
	e := newGuardEnv(t)
	e.setupAdmin()
	for _, path := range []string{"/admin/", "/admin", "/admin/api/v1/setup", "/admin/api/v1/status"} {
		for _, tls := range []bool{false, true} {
			opts := []reqOpt{withCookie(e.adminCookie), withHost(guardLAN)}
			if tls {
				opts = append(opts, withTLS)
			}
			w := e.do(e.h, "GET", path, nil, opts...)
			wantStatus(t, w, http.StatusForbidden)
			wantError(t, w, apierr.CodeWrongAddress)
		}
	}
}

// The Host check is against DNS rebinding of browser sessions: a bearer
// request (a TV paired with a manually entered address) passes on any
// name, while pages, /web/... and cookie requests need a known name.
func TestTVHostCheckOnlyForBrowsers(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Living room")
	host := withHost("nas.home.lan")
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), host), http.StatusOK)
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Tv"}, host), http.StatusOK)
	for _, path := range []string{"/web/", "/web/invite/x", "/api/v1/web/me"} {
		w := e.do(e.h, "GET", path, nil, host)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
	for _, name := range []string{auth.SecureUserCookie, auth.PlainUserCookie} {
		w := e.do(e.h, "GET", "/api/v1/server", nil, host, withCookie(&http.Cookie{Name: name, Value: "x"}))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
}

// In Connect mode a TV paired by IP keeps working; so does a browser on
// the IP (TestIPNotRedirected).
func TestTVByIPInConnectMode(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Living room")
	ip := withHost("192.168.1.10:8098")
	wantStatus(t, e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), ip), http.StatusOK)
}

// With Yomi Connect and internet access off, the port answers only
// local clients: a router rule left in place exposes nothing.
func TestInternetOffRefusesPublicClients(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Living room")
	for _, path := range []string{"/api/v1/server", "/api/v1/devices/request", "/api/v1/web/server", "/", "/api/v1/images/x"} {
		w := e.do(e.h, "GET", path, nil, withBearer(tok), withRemote("203.0.113.9:4000"), withTLS)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeInternetOff)
	}
	// Local clients (LAN, VPN, hairpinned) are served as before.
	for _, remote := range []string{"192.168.1.50:4000", "100.101.102.103:4000", "[::1]:4000"} {
		w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), withRemote(remote))
		wantStatus(t, w, http.StatusOK)
	}
	// Internet access on: public clients are served.
	e.internetOn(8098)
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), withRemote("203.0.113.9:4000"), withTLS)
	wantStatus(t, w, http.StatusOK)
}

// With an own address the user's proxy decides who reaches the server.
func TestInternetOffGateOnlyInConnectMode(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://tv.example.org", "setting"
	})
	tok := e.pair("Living room")
	w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok), withRemote("203.0.113.9:4000"), withHost("tv.example.org"))
	wantStatus(t, w, http.StatusOK)
}

// Refusals of the gates on /api/ carry CORS headers, so the TV app sees
// the code; the admin screen and the web app get none.
func TestGateErrorsOnAPICarryCORS(t *testing.T) {
	e := newGuardEnv(t)
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.yomi.direct:8098"), withHeader("Origin", "https://tv-app.yomi.watch")}
	w := e.do(e.h, "GET", "/api/v1/server", nil, out...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeHTTPSRequired)
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("ACAO = %q, want *", got)
	}
	w = e.do(e.h, "GET", "/api/v1/server", nil, append(out, withTLS)...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeInternetOff)
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("internet_off: ACAO = %q, want *", got)
	}
	for _, p := range []string{"/admin/api/v1/setup", "/web/"} {
		w = e.do(e.h, "GET", p, nil, out...)
		wantStatus(t, w, http.StatusForbidden)
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s: ACAO = %q, want none", p, got)
		}
	}
	// A preflight from the home network still answers 204 with PNA.
	w = e.do(e.h, "OPTIONS", "/api/v1/server", nil, withHost("abc.yomi.direct:8098"), withHeader("Origin", "https://tv-app.yomi.watch"))
	wantStatus(t, w, http.StatusNoContent)
	if w.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Errorf("preflight lost PNA header: %v", w.Header())
	}
}

// The iPhone app calls the web API on the LAN name with its bearer token,
// so it plays over the home network; a browser still cannot: no cookie,
// no password login, no call without a token.
func TestAppWebAPIOnLANName(t *testing.T) {
	e := newGuardEnv(t)
	e.newUser("sanne", e.household("Home"), 0, false)
	tok := e.appToken("sanne", userPassword)
	lan := withHost(guardLAN)
	wantStatus(t, e.do(e.h, "GET", "/api/v1/web/me", nil, withBearer(tok), lan, withTLS), http.StatusOK)

	for name, w := range map[string]*httptest.ResponseRecorder{
		"no token": e.do(e.h, "GET", "/api/v1/web/me", nil, lan, withTLS),
		"login": e.do(e.h, "POST", "/api/v1/web/login", map[string]any{"username": "sanne", "password": userPassword, "client": "ios"},
			withBearer(tok), lan, withTLS),
		"with a cookie": e.do(e.h, "GET", "/api/v1/web/me", nil, withBearer(tok), lan, withTLS,
			withCookie(&http.Cookie{Name: auth.SecureUserCookie, Value: "x"})),
		"web app page": e.do(e.h, "GET", "/web/", nil, withBearer(tok), lan, withTLS),
	} {
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), apierr.CodeWrongAddress) {
			t.Errorf("%s: %d %s, want 403 wrong_address", name, w.Code, w.Body)
		}
	}
}

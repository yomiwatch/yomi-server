package httpapi

import (
	"crypto/tls"
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

const (
	guardWebURL = "https://abc.s.yomi.watch:8098"
	guardLANURL = "https://lan.abc.s.yomi.watch:8098"
	guardLAN    = "lan.abc.s.yomi.watch:8098"
)

// newGuardEnv is a Connect server with a LAN name and the web address
// https://abc.s.yomi.watch:8098.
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
	for _, path := range []string{"/api/v1/web/server", "/", "/uitnodiging/x"} {
		w := e.do(e.tv, "GET", path, nil, withHost("evil.example"))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
}

func TestTVHostLANNameServesTVAPI(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Woonkamer")
	w := e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), withHost(guardLAN))
	wantStatus(t, w, http.StatusOK)
	// Pairing works on the LAN name too.
	w = e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Tv"}, withHost(guardLAN))
	wantStatus(t, w, http.StatusOK)
}

func TestWebAppOnLANNameRedirects(t *testing.T) {
	e := newGuardEnv(t)
	for _, method := range []string{"GET", "HEAD"} {
		w := e.do(e.tv, method, "/uitnodiging/x?y=1", nil, withHost(guardLAN))
		wantStatus(t, w, http.StatusPermanentRedirect)
		if loc := w.Header().Get("Location"); loc != guardWebURL+"/uitnodiging/x?y=1" {
			t.Fatalf("%s: Location = %q", method, loc)
		}
	}
	// Upper case and a trailing dot are the same LAN name.
	w := e.do(e.tv, "GET", "/", nil, withHost("LAN.abc.s.yomi.watch.:8098"))
	wantStatus(t, w, http.StatusPermanentRedirect)
}

func TestWebAPIOnLANNameRefused(t *testing.T) {
	e := newGuardEnv(t)
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/v1/web/login"},
		{"GET", "/api/v1/web/server"},
	} {
		w := e.do(e.tv, tc.method, tc.path, loginBody("bram", "secret-password-1"), withHost(guardLAN))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeWrongAddress)
	}
}

func TestCanonicalHostIgnoresPort(t *testing.T) {
	// Internet access on external port 443: the web address has no port,
	// while the request arrives on the internal port 8098 with the port in
	// the Host header. It must be served, not redirected (a loop).
	e := newGuardEnv(t, func(c *Config) { c.WebURL = func() string { return "https://abc.s.yomi.watch" } })
	for _, host := range []string{"abc.s.yomi.watch:8098", "abc.s.yomi.watch", "ABC.s.yomi.watch.:443"} {
		w := e.do(e.tv, "GET", "/", nil, withHost(host))
		wantStatus(t, w, http.StatusOK)
		w = e.do(e.tv, "GET", "/api/v1/web/server", nil, withHost(host))
		wantStatus(t, w, http.StatusOK)
	}
}

func TestNoRedirectInCustomMode(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.CustomURL, c.CustomURLSource = "https://tv.example.com", "setting"
		c.WebURL = func() string { return "https://tv.example.com" }
	})
	for _, host := range []string{"192.168.1.5:8098", "tv.example.com"} {
		wantStatus(t, e.do(e.tv, "GET", "/", nil, withHost(host)), http.StatusOK)
		wantStatus(t, e.do(e.tv, "GET", "/api/v1/web/server", nil, withHost(host)), http.StatusOK)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newGuardEnv(t)
	host := withHost("abc.s.yomi.watch:8098")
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

	api := e.do(e.tv, "GET", "/api/v1/web/server", nil, host, withTLS)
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

	root := e.do(e.tv, "GET", "/", nil, host, withTLS)
	wantStatus(t, root, http.StatusOK)
	want(root, "page", common)
	want(root, "page", page)
	want(root, "page", map[string]string{"Strict-Transport-Security": "max-age=31536000"})
	if root.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("page: CSP lost")
	}

	// Refused requests carry the common headers too.
	refused := e.do(e.tv, "GET", "/api/v1/web/server", nil, withHost("evil.example"), withTLS)
	wantStatus(t, refused, http.StatusForbidden)
	want(refused, "refused", common)

	plain := e.do(e.tv, "GET", "/", nil, host)
	want(plain, "plain", common)
	if v := plain.Header().Get("Strict-Transport-Security"); v != "" {
		t.Errorf("without TLS: Strict-Transport-Security = %q", v)
	}
}

func TestServerInfoGivesURLs(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Woonkamer")
	w := e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), withHost(guardLAN))
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[map[string]any](t, w)
	if got["url"] != guardWebURL || got["lanUrl"] != guardLANURL {
		t.Fatalf("url %v, lanUrl %v", got["url"], got["lanUrl"])
	}

	// Without addresses both are "".
	e = newEnv(t)
	tok = e.pair("Woonkamer")
	got = decodeBody[map[string]any](t, e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok)))
	if got["url"] != "" || got["lanUrl"] != "" {
		t.Fatalf("no address: url %v, lanUrl %v", got["url"], got["lanUrl"])
	}
}

func TestAdminAcceptsLANName(t *testing.T) {
	e := newGuardEnv(t)
	e.setupAdmin()
	w := e.do(e.admin, "GET", "/admin/api/v1/status", nil, withCookie(e.adminCookie), withHost("lan.abc.s.yomi.watch:8097"))
	wantStatus(t, w, http.StatusOK)
}

// The Host check is against DNS rebinding of browser sessions: a bearer
// request (a TV paired with a manually entered address) passes on any
// name, while pages, /web/... and cookie requests need a known name.
func TestTVHostCheckOnlyForBrowsers(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Woonkamer")
	host := withHost("nas.thuis.lan")
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), host), http.StatusOK)
	wantStatus(t, e.do(e.tv, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "Tv"}, host), http.StatusOK)
	for _, path := range []string{"/", "/uitnodiging/x", "/api/v1/web/me"} {
		w := e.do(e.tv, "GET", path, nil, host)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeHostNotAllowed)
	}
	w := e.do(e.tv, "GET", "/api/v1/server", nil, host, withCookie(&http.Cookie{Name: userCookie, Value: "x"}))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeHostNotAllowed)
}

// In Connect mode a TV paired by IP keeps working; a browser on the IP
// is sent to the web address.
func TestTVByIPInConnectMode(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Woonkamer")
	ip := withHost("192.168.1.10:8098")
	wantStatus(t, e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), ip), http.StatusOK)
	w := e.do(e.tv, "GET", "/", nil, ip)
	wantStatus(t, w, http.StatusPermanentRedirect)
	if loc := w.Header().Get("Location"); loc != guardWebURL+"/" {
		t.Fatalf("Location = %q", loc)
	}
	wantError(t, e.do(e.tv, "GET", "/api/v1/web/server", nil, ip), apierr.CodeWrongAddress)
}

// With Yomi Connect and internet access off, the TV port answers only
// local clients: a router rule left in place exposes nothing.
func TestInternetOffRefusesPublicClients(t *testing.T) {
	e := newGuardEnv(t)
	tok := e.pair("Woonkamer")
	for _, path := range []string{"/api/v1/server", "/api/v1/devices/request", "/api/v1/web/server", "/", "/api/v1/images/x"} {
		w := e.do(e.tv, "GET", path, nil, withBearer(tok), withRemote("203.0.113.9:4000"))
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeInternetOff)
	}
	// Local clients (LAN, VPN, hairpinned) are served as before.
	for _, remote := range []string{"192.168.1.50:4000", "100.101.102.103:4000", "[::1]:4000"} {
		w := e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), withRemote(remote))
		wantStatus(t, w, http.StatusOK)
	}
	// Internet access on: public clients are served.
	e.internetOn(8098)
	w := e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), withRemote("203.0.113.9:4000"))
	wantStatus(t, w, http.StatusOK)
}

// With an own address the user's proxy decides who reaches the server.
func TestInternetOffGateOnlyInConnectMode(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://tv.example.org", "setting"
	})
	tok := e.pair("Woonkamer")
	w := e.do(e.tv, "GET", "/api/v1/server", nil, withBearer(tok), withRemote("203.0.113.9:4000"), withHost("tv.example.org"))
	wantStatus(t, w, http.StatusOK)
}

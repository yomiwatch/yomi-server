package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
)

// withOrigin sets the Origin header; withoutOrigin leaves it out (do
// otherwise adds the request's own origin, as a browser does).
func withOrigin(o string) reqOpt    { return withHeader("Origin", o) }
func withoutOrigin(r *http.Request) { r.Header["Origin"] = nil }

func TestRequestOrigin(t *testing.T) {
	e := newEnv(t)
	req := func(host string, opts ...reqOpt) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		for _, o := range opts {
			o(r)
		}
		return r
	}
	check := func(e *env, r *http.Request, want string, wantSecure bool) {
		t.Helper()
		if got, secure := e.api.requestOrigin(r); got != want || secure != wantSecure {
			t.Fatalf("requestOrigin(%s) = %q, %v; want %q, %v", r.Host, got, secure, want, wantSecure)
		}
	}
	check(e, req("abc.s.yomi.watch:8098", withTLS), "https://abc.s.yomi.watch:8098", true)
	check(e, req("192.168.1.10:8098"), "http://192.168.1.10:8098", false)

	c := newEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://yomi.example.org", "setting"
	})
	check(c, req("yomi.example.org"), "https://yomi.example.org", true)
	check(c, req("yomi.example.org", withHeader("X-Forwarded-Proto", "http")), "https://yomi.example.org", true)
	// Another host in custom mode: the request's own.
	check(c, req("192.168.1.10:8098"), "http://192.168.1.10:8098", false)
}

func TestUserCookiePerScheme(t *testing.T) {
	e := newEnv(t)
	e.newUser("anna", e.household("Home"), 0, false)
	lan := withHost("192.168.1.10:8098")

	w := e.webLogin("anna", userPassword, false, lan)
	wantStatus(t, w, http.StatusOK)
	plain := userCookieFrom(t, w)
	if plain.Name != auth.PlainUserCookie || plain.Secure || !plain.HttpOnly || plain.SameSite != http.SameSiteStrictMode || plain.Path != "/" || plain.Domain != "" {
		t.Fatalf("plain http cookie = %+v, want yomi_user, HttpOnly, SameSite=Strict, Path=/, no Secure, no Domain", plain)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, lan, withCookie(plain)), http.StatusOK)

	tlsHost := []reqOpt{withHost("abc.s.yomi.watch:8098"), withTLS}
	w = e.webLogin("anna", userPassword, false, tlsHost...)
	wantStatus(t, w, http.StatusOK)
	secure := userCookieFrom(t, w)
	if secure.Name != auth.SecureUserCookie || !secure.Secure || !secure.HttpOnly || secure.SameSite != http.SameSiteStrictMode || secure.Path != "/" || secure.Domain != "" {
		t.Fatalf("https cookie = %+v, want __Host-yomi_user, HttpOnly, Secure, SameSite=Strict, Path=/, no Domain", secure)
	}
	wantStatus(t, e.webDo("GET", "/me", nil, append(tlsHost, withCookie(secure))...), http.StatusOK)

	// The other scheme's cookie counts as signed out.
	w = e.webDo("GET", "/me", nil, lan, withCookie(secure))
	wantStatus(t, w, http.StatusUnauthorized)
	wantError(t, w, apierr.CodeUserUnauthorized)
	wantStatus(t, e.webDo("GET", "/me", nil, append(tlsHost, withCookie(&http.Cookie{Name: auth.PlainUserCookie, Value: plain.Value}))...), http.StatusUnauthorized)
}

func TestOriginCheck(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	lan := withHost("192.168.1.10:8098")
	put := func(opts ...reqOpt) *httptest.ResponseRecorder {
		return e.adminDo("PUT", "/settings", map[string]any{"serverName": "Yomi"}, append([]reqOpt{lan}, opts...)...)
	}
	wantStatus(t, put(withOrigin("http://192.168.1.10:8098")), http.StatusOK)
	wantStatus(t, put(withOrigin("HTTP://192.168.1.10:8098")), http.StatusOK)
	for name, o := range map[string]reqOpt{
		"another port of the same name": withOrigin("https://abc.s.yomi.watch"),
		"another port":                  withOrigin("http://192.168.1.10:8080"),
		"https":                         withOrigin("https://192.168.1.10:8098"),
		"null":                          withOrigin("null"),
		"no Origin":                     withoutOrigin,
	} {
		w := put(o)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: status %d, want 403 (%s)", name, w.Code, w.Body)
		}
		wantError(t, w, apierr.CodeOriginMismatch)
	}
	// The Unraid case: a page on 443 of the Connect name, the request on 8098.
	w := e.adminDo("PUT", "/settings", map[string]any{"serverName": "Yomi"},
		withHost("abc.s.yomi.watch:8098"), withTLS, withOrigin("https://abc.s.yomi.watch"))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeOriginMismatch)
	// Default ports are normalised.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"serverName": "Yomi"},
		withHost("abc.s.yomi.watch"), withTLS, withOrigin("https://abc.s.yomi.watch:443")), http.StatusOK)

	// GET is never checked.
	wantStatus(t, e.adminDo("GET", "/settings", nil, lan, withoutOrigin), http.StatusOK)

	// The web API without a cookie (sign-in) is checked too.
	w = e.webDo("POST", "/login", loginBody("nobody", "wrong-password"), lan, withoutOrigin)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeOriginMismatch)

	// The TV API with the user cookie is checked; a bearer request is not.
	hh := e.household("Home")
	e.newUser("anna", hh, 0, false)
	c := e.webCookie("anna")
	p := e.profileIn("Kids", hh)
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withCookie(c), withoutOrigin)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeOriginMismatch)
	tok := e.pairIn("Living room", hh)
	w = e.do(e.h, "POST", "/api/v1/profiles/"+itoa(p)+"/select", map[string]string{}, withBearer(tok), withoutOrigin)
	wantStatus(t, w, http.StatusOK)
}

// The setup signs in with the user cookie: yomi_user on plain http,
// __Host-yomi_user (Secure) on a secure origin.
func TestAdminCookieSecurePerScheme(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	if c := e.adminCookie; c.Name != auth.PlainUserCookie || c.Secure || c.Path != "/" {
		t.Fatalf("plain http setup cookie = %+v, want %s with Path=/ without Secure", c, auth.PlainUserCookie)
	}
	c := e.loginCookie("admin", "secret-password", false, withTLS)
	if c.Name != auth.SecureUserCookie || !c.Secure || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("https cookie = %+v, want %s: Secure, HttpOnly, SameSite=Strict, Path=/", c, auth.SecureUserCookie)
	}
	wantStatus(t, e.as(c, "GET", "/status", nil, withTLS), http.StatusOK)
}

func TestNormalOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"http://[::1]:8098":        "http://[::1]:8098",
		"http://[::1]":             "http://[::1]",
		"http://[::1]:80":          "http://[::1]",
		"HTTPS://Example.ORG":      "https://example.org",
		"http://host:80":           "http://host",
		"https://host:443":         "https://host",
		"https://host:80":          "https://host:80",
		"http://host:443":          "http://host:443",
		"http://192.168.1.10:8098": "http://192.168.1.10:8098",
	} {
		if got, ok := normalOrigin(in); !ok || got != want {
			t.Errorf("normalOrigin(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"http://host/", "http://user@host", "http://user:pw@host:8098", "ftp://host", "null", "", "http://", "http://host/path", "http://host?x=1"} {
		if got, ok := normalOrigin(in); ok {
			t.Errorf("normalOrigin(%q) = %q, want refused", in, got)
		}
	}
}

package httpapi

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// outsideTLS is a client on the internet over https.
var outsideTLS = []reqOpt{withRemote("203.0.113.7:5000"), withTLS}

func withSetupHeader(tok string) reqOpt { return withHeader("X-Yomi-Setup", tok) }

func (e *env) outside(method, path string, body any, opts ...reqOpt) *http.Response {
	e.t.Helper()
	return e.do(e.h, method, path, body, append(append([]reqOpt{}, outsideTLS...), opts...)...).Result()
}

func wantCode(t *testing.T, res *http.Response, status int, code string) {
	t.Helper()
	if res.StatusCode != status {
		t.Fatalf("status = %d, want %d", res.StatusCode, status)
	}
	if code == "" {
		return
	}
	b, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(b), `"code":"`+code+`"`) {
		t.Fatalf("body = %s, want code %s", b, code)
	}
}

func setupCookieOf(res *http.Response) *http.Cookie {
	for _, c := range res.Cookies() {
		if c.Name == "yomi_setup" {
			return c
		}
	}
	return nil
}

func TestSetupTokenRequiredFromOutside(t *testing.T) {
	e := newEnv(t, withVPS)
	if e.api.SetupToken() == "" {
		t.Fatal("no setup token in VPS mode before setup")
	}
	wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil), 403, "admin_lan_only")
	wantCode(t, e.outside("POST", "/admin/api/v1/setup", setupBody("secret-password")), 403, "admin_lan_only")
	wantCode(t, e.outside("GET", "/admin/", nil), 403, "admin_lan_only")
}

func TestSetupTokenHeaderOpensSetup(t *testing.T) {
	e := newEnv(t, withVPS)
	tok := withSetupHeader(e.api.SetupToken())
	wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil, tok), 200, "")
	wantCode(t, e.outside("GET", "/admin/api/v1/session", nil, tok), 200, "")
	wantCode(t, e.outside("GET", "/admin/api/v1/rating-systems", nil, tok), 200, "")
	wantCode(t, e.outside("POST", "/admin/api/v1/setup", setupBody("secret-password"), tok), 201, "")
}

// The token only reaches the setup page over https: plain http from
// outside stays https_required.
func TestSetupTokenNotOverPlainHTTP(t *testing.T) {
	e := newEnv(t, withVPS)
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("203.0.113.7:5000"), withSetupHeader(e.api.SetupToken()))
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "https_required")
}

func TestSetupTokenNotForOtherAdminAPI(t *testing.T) {
	e := newEnv(t, withVPS)
	tok := e.api.SetupToken()
	for _, o := range []reqOpt{withSetupHeader(tok), withCookie(&http.Cookie{Name: "yomi_setup", Value: tok})} {
		wantCode(t, e.outside("GET", "/admin/api/v1/libraries", nil, o), 403, "admin_lan_only")
		wantCode(t, e.outside("GET", "/admin/api/v1/settings", nil, o), 403, "admin_lan_only")
		wantCode(t, e.outside("PUT", "/admin/api/v1/setup", setupBody("x"), o), 403, "admin_lan_only")
		wantCode(t, e.outside("GET", "/admin/api/v1/../v1/libraries", nil, o), 403, "admin_lan_only")
	}
}

func TestSetupTokenLinkSetsCookie(t *testing.T) {
	e := newEnv(t, withVPS)
	tok := e.api.SetupToken()
	res := e.outside("GET", "/admin/?setup="+url.QueryEscape(tok), nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/admin/" {
		t.Fatalf("status = %d, Location = %q, want 303 to /admin/", res.StatusCode, res.Header.Get("Location"))
	}
	want := "yomi_setup=" + tok + "; Path=/admin; HttpOnly; Secure; SameSite=Strict"
	if got := res.Header.Get("Set-Cookie"); got != want {
		t.Fatalf("Set-Cookie = %q, want %q", got, want)
	}
	c := setupCookieOf(res)
	wantCode(t, e.outside("GET", "/admin/", nil, withCookie(c)), 200, "")
	wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil, withCookie(c)), 200, "")

	// A wrong link sets nothing.
	res = e.outside("GET", "/admin/?setup=wrong", nil)
	wantCode(t, res, 403, "admin_lan_only")
	if setupCookieOf(res) != nil {
		t.Fatal("a wrong link set the cookie")
	}
}

func TestSetupTokenWrongCostsLimit(t *testing.T) {
	e := newEnv(t, withVPS)
	for i := 0; i < setupLimit; i++ {
		wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil, withSetupHeader("wrong")), 403, "admin_lan_only")
	}
	wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil, withSetupHeader(e.api.SetupToken())), 429, "rate_limited")
	// Another address is not affected.
	wantCode(t, e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("203.0.113.8:5000"), withTLS,
		withSetupHeader(e.api.SetupToken())).Result(), 200, "")
}

// A wrong link and a wrong header cost a hit as well (a wrong cookie is
// cleared instead: TestSetupTokenStaleCookieAfterRestart).
func TestSetupTokenWrongLinkAndCookieCostLimit(t *testing.T) {
	e := newEnv(t, withVPS)
	for i := 0; i < setupLimit; i++ {
		if i%2 == 0 {
			wantCode(t, e.outside("GET", "/admin/?setup=wrong", nil), 403, "admin_lan_only")
		} else {
			wantCode(t, e.outside("GET", "/admin/", nil, withSetupHeader("wrong")), 403, "admin_lan_only")
		}
	}
	wantCode(t, e.outside("GET", "/admin/?setup="+url.QueryEscape(e.api.SetupToken()), nil), 429, "rate_limited")
}

// The right token does not use up the limit: the setup page loads many
// files with it.
func TestSetupTokenRightDoesNotCostLimit(t *testing.T) {
	e := newEnv(t, withVPS)
	tok := withSetupHeader(e.api.SetupToken())
	for i := 0; i < 3*setupLimit; i++ {
		wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil, tok), 200, "")
	}
}

func TestSetupTokenGoneAfterSetup(t *testing.T) {
	e := newEnv(t, withVPS)
	tok := e.api.SetupToken()
	res := e.outside("POST", "/admin/api/v1/setup", setupBody("secret-password"), withSetupHeader(tok))
	wantCode(t, res, 201, "")
	if got := e.api.SetupToken(); got != "" {
		t.Fatalf("SetupToken() = %q after setup", got)
	}
	cleared := false
	for _, v := range res.Header.Values("Set-Cookie") {
		if strings.HasPrefix(v, "yomi_setup=;") && strings.Contains(v, "Max-Age=0") && strings.Contains(v, "Path=/admin") {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("setup did not clear the cookie: %q", res.Header.Values("Set-Cookie"))
	}
	wantCode(t, e.outside("GET", "/admin/?setup="+url.QueryEscape(tok), nil), 403, "admin_lan_only")
	// A second setup is refused whatever the token.
	wantCode(t, e.outside("POST", "/admin/api/v1/setup", setupBody("secret-password"), withSetupHeader(tok)), 409, "already_set_up")
}

// A server that already has an administrator makes no token.
func TestNoSetupTokenWhenSetUp(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	cfg := e.cfg
	cfg.VPS = true
	if got := New(cfg).SetupToken(); got != "" {
		t.Fatalf("SetupToken() = %q with an administrator", got)
	}
}

func TestNoSetupTokenAtHome(t *testing.T) {
	e := newEnv(t)
	if got := e.api.SetupToken(); got != "" {
		t.Fatalf("SetupToken() = %q at home", got)
	}
	// The home network sets up without a token, as before; a setup
	// parameter means nothing there.
	w := e.do(e.h, "GET", "/admin/?setup=x", nil)
	wantStatus(t, w, http.StatusOK)
}

func TestSetupTokenFormat(t *testing.T) {
	a := newEnv(t, withVPS).api.SetupToken()
	b := newEnv(t, withVPS).api.SetupToken()
	if len(a) != 43 || strings.ContainsAny(a, "+/=") {
		t.Fatalf("token %q is not 32 bytes base64url without padding", a)
	}
	if a == b {
		t.Fatal("two starts gave the same token")
	}
}

// Before setup the admin screen is not open from outside in VPS mode,
// even though it is fixed on: only the token opens the setup page.
func TestVPSAdminClosedBeforeSetup(t *testing.T) {
	e := newEnv(t, withVPS)
	wantCode(t, e.outside("GET", "/admin/api/v1/session", nil), 403, "admin_lan_only")
}

// VPS mode with a custom URL: the user's proxy terminates TLS and speaks
// plain http to the port, so the token works there without r.TLS.
func TestSetupTokenThroughCustomURLProxy(t *testing.T) {
	e := newEnv(t, withVPS, func(c *Config) {
		c.Connect, c.AddressMode, c.CustomURL, c.CustomURLSource = nil, AddressCustom, "https://yomi.example.com", "env"
	})
	proxy := []reqOpt{withRemote("127.0.0.1:5000"), withHost("yomi.example.com")}
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, proxy...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, "admin_lan_only")
	w = e.do(e.h, "GET", "/admin/api/v1/setup", nil, append(proxy, withSetupHeader(e.api.SetupToken()))...)
	wantStatus(t, w, http.StatusOK)
}

// An encoded slash is not a separator for the mux: a path that only
// cleans to an allowed one after decoding is routed elsewhere, so the
// token never opens it.
func TestSetupTokenNotForEncodedPaths(t *testing.T) {
	e := newEnv(t, withVPS)
	tok := withSetupHeader(e.api.SetupToken())
	for _, p := range []string{
		"/admin/api/v1/items/x%2F..%2F..%2Fsetup",
		"/admin/api/v1/items/x%2F..%2F..%2Fsession",
		"/admin/x%2F..%2Fapi/v1/libraries",
	} {
		wantCode(t, e.outside("GET", p, nil, tok), 403, "admin_lan_only")
	}
}

// After a restart before setup the browser still has the cookie of the
// old token. It must not use up the limit: the owner opens the admin
// screen (the page and its files), then the new link, and gets in.
func TestSetupTokenStaleCookieAfterRestart(t *testing.T) {
	e := newEnv(t, withVPS)
	stale := &http.Cookie{Name: "yomi_setup", Value: e.api.SetupToken()}
	// The restart: a new API on the same database, with a new token.
	e.api = New(e.cfg)
	e.h = e.api.Handler()
	if e.api.SetupToken() == stale.Value {
		t.Fatal("the token did not change at the restart")
	}
	for i := 0; i < 3*setupLimit; i++ {
		res := e.outside("GET", "/admin/", nil, withCookie(stale))
		wantCode(t, res, 403, "admin_lan_only")
		if c := setupCookieOf(res); c == nil || c.MaxAge >= 0 {
			t.Fatalf("a stale cookie is not cleared: %q", res.Header.Values("Set-Cookie"))
		}
	}
	res := e.outside("GET", "/admin/?setup="+url.QueryEscape(e.api.SetupToken()), nil, withCookie(stale))
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("new link: status = %d, want 303", res.StatusCode)
	}
	c := setupCookieOf(res)
	wantCode(t, e.outside("GET", "/admin/api/v1/setup", nil, withCookie(c)), 200, "")
	wantCode(t, e.outside("POST", "/admin/api/v1/setup", setupBody("secret-password"), withCookie(c)), 201, "")
}

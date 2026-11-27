package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

func trustProxies(nets ...string) func(*Config) {
	return func(c *Config) {
		for _, n := range nets {
			c.TrustedProxies = append(c.TrustedProxies, netip.MustParsePrefix(n))
		}
	}
}

func TestForwardedFor(t *testing.T) {
	a := &API{cfg: Config{TrustedProxies: []netip.Prefix{
		netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("10.9.9.9/32"),
	}}}
	for _, c := range []struct {
		peer   string
		xff    []string
		want   string
		wantOK bool
	}{
		{"172.18.0.2", []string{"192.168.1.5"}, "192.168.1.5", true},
		// The client may prepend anything; only the proxy's entry counts.
		{"172.18.0.2", []string{"1.2.3.4, 192.168.1.5"}, "192.168.1.5", true},
		// A chain of trusted proxies is skipped from the right.
		{"172.18.0.2", []string{"192.168.1.5, 10.9.9.9"}, "192.168.1.5", true},
		{"172.18.0.2", []string{"192.168.1.5", "10.9.9.9"}, "192.168.1.5", true},
		// Untrusted peer: the header never counts.
		{"192.168.1.20", []string{"192.168.1.5"}, "", false},
		// Trusted peer without a usable header.
		{"172.18.0.2", nil, "", false},
		{"172.18.0.2", []string{"garbage"}, "", false},
		{"172.18.0.2", []string{"192.168.1.5, garbage"}, "", false},
		{"::ffff:172.18.0.2", []string{"::ffff:192.168.1.5"}, "192.168.1.5", true},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		got, ok := a.forwardedFor(r, c.peer)
		if got != c.want || ok != c.wantOK {
			t.Errorf("peer %s, xff %q: got %q %v, want %q %v", c.peer, c.xff, got, ok, c.want, c.wantOK)
		}
	}
	if _, ok := (&API{}).forwardedFor(httptest.NewRequest("GET", "/", nil), "172.18.0.2"); ok {
		t.Error("without trusted proxies X-Forwarded-For must not count")
	}
}

// Behind a trusted proxy one client's failed sign-ins (also of a server
// administrator) do not lock out others.
func TestAdminLoginBehindTrustedProxy(t *testing.T) {
	e := newEnv(t, trustProxies("172.18.0.0/16"))
	e.setupAdmin()
	via := func(client string) []reqOpt {
		return []reqOpt{withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", client)}
	}
	for range 10 {
		e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "wrong-wrong-wrong"), via("192.168.1.77")...)
	}
	w := e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), via("192.168.1.77")...)
	wantStatus(t, w, http.StatusTooManyRequests)
	w = e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), via("192.168.1.5")...)
	wantStatus(t, w, http.StatusOK)
}

// Without the setting, a request with X-Forwarded-For on the admin API
// comes through an unknown proxy: refused, so it never counts as local
// (TestAdminRefusesUnknownProxy) and never reaches the handler.
func TestAdminLoginRefusedThroughUnknownProxy(t *testing.T) {
	e := newEnv(t)
	e.internetOn(8098) // so the admin gate answers, not the internet gate
	e.setupAdmin()
	w := e.do(e.h, "GET", "/admin/api/v1/status", nil, withUserCookie(e.adminCookie),
		withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.5"), withTLS)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeAdminLANOnly)
}

// The TV API also believes a trusted proxy, without a custom URL.
func TestTVRequestLimitBehindTrustedProxy(t *testing.T) {
	e := newEnv(t, trustProxies("172.18.0.0/16"))
	for i := range requestLimit {
		wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "tv"},
			withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1."+strconv.Itoa(i))), 200)
	}
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "tv"},
		withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.99")), 200)
	for range requestLimit {
		e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "tv"},
			withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.50"))
	}
	wantStatus(t, e.do(e.h, "POST", "/api/v1/devices/request", map[string]string{"deviceName": "tv"},
		withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.50")), http.StatusTooManyRequests)
}

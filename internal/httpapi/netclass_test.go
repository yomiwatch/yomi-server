package httpapi

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

func TestLocalAddr(t *testing.T) {
	for _, s := range []string{"192.168.1.2", "10.0.0.1", "172.16.5.5", "127.0.0.1", "::1", "fe80::1", "fd00::1", "100.64.1.1", "169.254.1.1", "::ffff:192.168.1.2"} {
		if !localAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s should be local", s)
		}
	}
	for _, s := range []string{"203.0.113.7", "2001:db8::1", "8.8.8.8", "::ffff:8.8.8.8", "172.32.0.1", "100.128.0.1"} {
		if localAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s should not be local", s)
		}
	}
	if localAddr(netip.Addr{}) {
		t.Error("the zero address should not be local")
	}
}

// With internet access on and over https, so the admin gate is the one
// that answers (the https and internet gates have tests in handler_test.go).
func TestAdminRefusesPublicClient(t *testing.T) {
	e := newEnv(t)
	e.internetOn(8098)
	for remote, want := range map[string]int{
		"203.0.113.7:5000":  403,
		"[2001:db8::5]:1":   403,
		"192.168.1.20:5000": 200,
	} {
		w := e.adminDo("GET", "/session", nil, withRemote(remote), withTLS)
		wantStatus(t, w, want)
		if want == 403 && decodeBody[map[string]any](t, w)["code"] != "admin_lan_only" {
			t.Errorf("%s: body %s", remote, w.Body)
		}
	}
	// The UI files too.
	w := e.do(e.h, "GET", "/admin/", nil, withRemote("203.0.113.7:5000"), withTLS)
	wantStatus(t, w, 403)
	wantError(t, w, apierr.CodeAdminLANOnly)
}

func TestAdminRefusesPublicClientViaTrustedProxy(t *testing.T) {
	e := newEnv(t, trustProxies("10.0.0.0/8"))
	wantStatus(t, e.adminDo("GET", "/session", nil, withRemote("10.0.0.2:1"), withHeader("X-Forwarded-For", "203.0.113.7")), 403)
	wantStatus(t, e.adminDo("GET", "/session", nil, withRemote("10.0.0.2:1"), withHeader("X-Forwarded-For", "192.168.1.9")), 200)
	// An untrusted peer cannot claim to be local, nor can a public one.
	wantStatus(t, e.adminDo("GET", "/session", nil, withRemote("203.0.113.7:1"), withHeader("X-Forwarded-For", "192.168.1.9")), 403)
}

// A request through a proxy that is not in YOMI_TRUSTED_PROXIES carries
// X-Forwarded-For (or Forwarded) from a local peer: the real client is
// unknown, so it is refused (fails closed; a forged header can only deny
// access). So is a trusted proxy's request without a usable
// X-Forwarded-For.
func TestAdminRefusesUnknownProxy(t *testing.T) {
	e := newEnv(t)
	e.internetOn(8098) // so the admin gate answers, not the internet gate
	for _, h := range [][2]string{
		{"X-Forwarded-For", "192.168.1.9"},
		{"X-Forwarded-For", "203.0.113.7"},
		{"Forwarded", "for=192.168.1.9"},
	} {
		w := e.adminDo("GET", "/session", nil, withRemote("172.18.0.2:1"), withHeader(h[0], h[1]), withTLS)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeAdminLANOnly)
	}
	// Without the headers a local peer is served as before.
	wantStatus(t, e.adminDo("GET", "/session", nil, withRemote("172.18.0.2:1")), http.StatusOK)

	e = newEnv(t, trustProxies("172.18.0.0/16"))
	e.internetOn(8098)
	for _, xff := range []string{"", "garbage"} {
		opts := []reqOpt{withRemote("172.18.0.2:1"), withTLS}
		if xff != "" {
			opts = append(opts, withHeader("X-Forwarded-For", xff))
		}
		w := e.adminDo("GET", "/session", nil, opts...)
		wantStatus(t, w, http.StatusForbidden)
		wantError(t, w, apierr.CodeAdminLANOnly)
	}
	// An IPv4-mapped public client through the trusted proxy is refused; a
	// mapped local one is served.
	wantStatus(t, e.adminDo("GET", "/session", nil, withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "::ffff:203.0.113.7")), http.StatusForbidden)
	wantStatus(t, e.adminDo("GET", "/session", nil, withRemote("172.18.0.2:1"), withHeader("X-Forwarded-For", "::ffff:192.168.1.9")), http.StatusOK)
}

func TestIsRemote(t *testing.T) {
	e := newEnv(t)
	if !e.api.isRemote(mustRequest(t, "203.0.113.7:1", "")) {
		t.Error("public peer should be remote")
	}
	if e.api.isRemote(mustRequest(t, "192.168.1.4:1", "")) {
		t.Error("LAN peer should not be remote")
	}
	// Custom mode: the proxy on the LAN forwards a public client.
	f := &fakeAddress{}
	e = newEnv(t, withAddress("unset", f))
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "custom", "customUrl": "https://tv.example.com"}), 200)
	if !e.api.isRemote(mustRequest(t, "192.168.1.4:1", "203.0.113.9")) {
		t.Error("forwarded public client should be remote")
	}
}

// NAT loopback with masquerade: the router hairpins a home viewer with the
// server's own public IP as the source. That viewer is at home (C11).
func TestOwnPublicIPCountsAsLocal(t *testing.T) {
	e := newEnv(t)
	e.connect.internet.PublicIP = "203.0.113.9"
	if e.api.isRemote(mustRequest(t, "203.0.113.9:1", "")) {
		t.Error("the server's own public IP should count as local")
	}
	if e.api.isRemote(mustRequest(t, "[::ffff:203.0.113.9]:1", "")) {
		t.Error("the mapped form of the own public IP should count as local")
	}
	if !e.api.isRemote(mustRequest(t, "203.0.113.7:1", "")) {
		t.Error("another public client should be remote")
	}
	// Without a known public IP nothing changes.
	e.connect.internet.PublicIP = ""
	if !e.api.isRemote(mustRequest(t, "203.0.113.9:1", "")) {
		t.Error("without a public IP a public client is remote")
	}
}

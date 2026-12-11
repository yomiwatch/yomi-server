package httpapi

import (
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/connect"
)

// withVPS is VPS mode: a server on a public address, where "local" is
// loopback only and internet access and the admin screen from outside are
// fixed on.
func withVPS(c *Config) { c.VPS = true }

// loopback is a client on the server itself (an SSH tunnel).
var loopback = withRemote("127.0.0.1:5000")

// vpsEnv is VPS mode with Yomi Connect (address mode connect) and the
// first administrator set up from loopback, its cookie kept for adminDo.
func vpsEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, withVPS)
	w := e.do(e.h, "POST", "/admin/api/v1/setup", setupBody("secret-password"), loopback)
	wantStatus(t, w, http.StatusCreated)
	e.adminCookie = cookieFrom(t, w)
	return e
}

func TestVPSLoopbackIsLocal(t *testing.T) {
	e := newEnv(t, withVPS)
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, loopback)
	wantStatus(t, w, http.StatusOK)
}

func TestVPSPrivateIsOutside(t *testing.T) {
	e := newEnv(t, withVPS)
	for _, ip := range []string{"10.0.0.5", "172.17.0.3", "192.168.1.50", "100.100.1.1"} {
		w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote(ip+":5000"))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403 (%s)", ip, w.Code, w.Body)
		}
		wantError(t, w, "https_required")
	}
}

func TestVPSAdminFromOutsideAfterSetup(t *testing.T) {
	e := vpsEnv(t)
	out := []reqOpt{withRemote("203.0.113.7:5000"), withTLS}
	w := e.do(e.h, "POST", "/api/v1/web/login", loginBody("admin", "secret-password"), out...)
	wantStatus(t, w, http.StatusOK)
	c := cookieFrom(t, w)
	w = e.as(c, "GET", "/libraries", nil, out...)
	wantStatus(t, w, http.StatusOK)
}

func TestVPSInternetFixed(t *testing.T) {
	e := vpsEnv(t)
	w := e.adminDo("GET", "/internet", nil, loopback)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[map[string]any](t, w)
	if got["vps"] != true || got["adminEnabled"] != true || got["adminChangeable"] != false {
		t.Fatalf("internet = %s, want vps, adminEnabled and not adminChangeable", w.Body)
	}
	if got["adminAvailable"] != true || got["available"] != true {
		t.Errorf("internet = %s, want available and adminAvailable", w.Body)
	}

	w = e.adminDo("PUT", "/internet/admin", map[string]any{"enabled": false}, loopback)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "vps_fixed")

	w = e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 9443}, loopback)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "vps_fixed")
	if len(e.connect.setPorts) != 0 {
		t.Errorf("SetInternetPort called: %v", e.connect.setPorts)
	}
}

// Without VPS mode a private address is the home network, as before.
func TestHomeUnchanged(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("192.168.1.50:5000"))
	wantStatus(t, w, http.StatusOK)
	if e.api.cfg.VPS {
		t.Fatal("VPS mode without being asked")
	}
}

// "Set up later" turns internet access off in VPS mode and locks the owner
// out, so it is refused there.
func TestVPSAddressUnsetRefused(t *testing.T) {
	e := vpsEnv(t)
	w := e.adminDo("PUT", "/settings", map[string]any{"addressMode": "unset"}, loopback)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "vps_fixed")
	w = e.adminDo("GET", "/settings", nil, loopback)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]any](t, w)["addressMode"]; got != "connect" {
		t.Fatalf("addressMode = %v, want connect", got)
	}
}

// An own address on a VPS: Connect reports internet access always on and
// refuses to change the port (ErrVPSFixed), which must not stop the switch.
func TestVPSAddressCustom(t *testing.T) {
	e := vpsEnv(t)
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('internet_port', '8098')`); err != nil {
		t.Fatal(err)
	}
	e.connect.setErr = connect.ErrVPSFixed
	w := e.adminDo("PUT", "/settings", map[string]any{"addressMode": "custom", "customUrl": "https://yomi.example.com"}, loopback)
	wantStatus(t, w, http.StatusOK)
	w = e.adminDo("GET", "/settings", nil, loopback)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[map[string]any](t, w)["addressMode"]; got != "custom" {
		t.Fatalf("addressMode = %v, want custom", got)
	}
}

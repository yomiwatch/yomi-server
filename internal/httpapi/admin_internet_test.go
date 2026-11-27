package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/users"
)

type internetResp struct {
	Available         bool   `json:"available"`
	Reason            string `json:"reason"`
	Enabled           bool   `json:"enabled"`
	Port              int    `json:"port"`
	SuggestedPort     int    `json:"suggestedPort"`
	InternalPort      int    `json:"internalPort"`
	LANIP             string `json:"lanIp"`
	PublicIP          string `json:"publicIp"`
	Hostname          string `json:"hostname"`
	WebURL            string `json:"webUrl"`
	Active            bool   `json:"active"`
	LastError         string `json:"lastError"`
	PublicCheck       string `json:"publicCheck"`
	OpenInvitations   int    `json:"openInvitations"`
	OpenPasswordLinks int    `json:"openPasswordLinks"`
}

// internetEnv is Connect mode with a Connect that gave a LAN name.
func internetEnv(t *testing.T, opts ...func(*Config)) *env {
	t.Helper()
	e := newEnv(t, append([]func(*Config){withWebURLOf("https://abc.s.yomi.watch:8098")}, opts...)...)
	e.connect.status.Address = "192.168.1.10:8098"
	e.connect.internet.LANSupported = true
	return e
}

func withWebURLOf(u string) func(*Config) {
	return func(c *Config) { c.WebURL = func() string { return u } }
}

func (e *env) getInternet() internetResp {
	e.t.Helper()
	w := e.adminDo("GET", "/internet", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[internetResp](e.t, w)
}

func TestInternetGetConnectMode(t *testing.T) {
	e := internetEnv(t)
	ctx := context.Background()
	hh := e.household("Home")
	u := e.newUser("anna", hh, 0, false) // uses up an invitation of its own
	if _, _, err := e.api.users.CreateInvitation(ctx, users.NewInvitation{HouseholdID: hh}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.api.users.CreatePasswordLink(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	got := e.getInternet()
	want := internetResp{Available: true, SuggestedPort: 8098, InternalPort: 8098, LANIP: "192.168.1.10",
		Hostname: "abc.s.yomi.watch", WebURL: "https://abc.s.yomi.watch:8098", OpenInvitations: 1, OpenPasswordLinks: 1}
	if got != want {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestInternetGetActive(t *testing.T) {
	e := internetEnv(t)
	e.connect.internet.Active, e.connect.internet.PublicIP = true, "203.0.113.7"
	e.connect.internet.LastError = ""
	if err := e.connect.SetInternetPort(context.Background(), 9443); err != nil {
		t.Fatal(err)
	}
	got := e.getInternet()
	if !got.Enabled || got.Port != 9443 || !got.Active || got.PublicIP != "203.0.113.7" {
		t.Fatalf("%+v", got)
	}
}

func TestInternetPutTurnsOnAndOff(t *testing.T) {
	e := internetEnv(t)
	w := e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[internetResp](t, w); !got.Enabled || got.Port != 8098 || !got.Available {
		t.Fatalf("%+v", got)
	}
	w = e.adminDo("PUT", "/internet", map[string]any{"enabled": false})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[internetResp](t, w); got.Enabled || got.Port != 0 {
		t.Fatalf("%+v", got)
	}
	if !slices.Equal(e.connect.setPorts, []int{8098, 0}) {
		t.Fatalf("SetInternetPort got %v", e.connect.setPorts)
	}
}

func TestInternetPutInvalidPort(t *testing.T) {
	e := internetEnv(t)
	for _, port := range []int{0, 65536, -1} {
		w := e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": port})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_internet_port")
	}
	if len(e.connect.setPorts) != 0 {
		t.Fatalf("SetInternetPort called: %v", e.connect.setPorts)
	}
}

func TestInternetUnavailable(t *testing.T) {
	cases := []struct {
		name, reason string
		env          func(t *testing.T) *env
	}{
		{"custom", "custom", func(t *testing.T) *env {
			return internetEnv(t, func(c *Config) {
				c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://media.example", "setting"
			})
		}},
		{"unset", "unset", func(t *testing.T) *env { return internetEnv(t, withAddress(AddressUnset, nil)) }},
		{"older connect", "connect_unsupported", func(t *testing.T) *env {
			e := internetEnv(t)
			e.connect.internet.LANSupported = false
			return e
		}},
		{"no address yet", "connect_not_ready", func(t *testing.T) *env {
			e := internetEnv(t)
			e.connect.internet.LANSupported = false
			e.connect.status.Address = ""
			return e
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := c.env(t)
			if got := e.getInternet(); got.Available || got.Reason != c.reason {
				t.Fatalf("GET: %+v, want reason %q", got, c.reason)
			}
			for _, body := range []map[string]any{{"enabled": true, "port": 8098}, {"enabled": false}} {
				w := e.adminDo("PUT", "/internet", body)
				wantStatus(t, w, http.StatusConflict)
				if m := decodeBody[map[string]string](t, w); m["code"] != "internet_unavailable" || m["reason"] != c.reason || m["error"] == "" {
					t.Fatalf("PUT %v: %s", body, w.Body)
				}
			}
			w := e.adminDo("POST", "/internet/check", map[string]any{"port": 8098})
			wantStatus(t, w, http.StatusConflict)
			wantError(t, w, "internet_unavailable")
			if len(e.connect.setPorts) != 0 || len(e.connect.reachPorts) != 0 {
				t.Fatalf("Connect called: %v %v", e.connect.setPorts, e.connect.reachPorts)
			}
		})
	}
}

func TestInternetCheck(t *testing.T) {
	e := internetEnv(t)
	e.connect.reach = connect.Reachability{PublicIP: "203.0.113.7", Outside: "ok", Loopback: "failed"}
	w := e.adminDo("POST", "/internet/check", map[string]any{"port": 9443})
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[map[string]string](t, w)
	if len(got) != 3 || got["publicIp"] != "203.0.113.7" || got["outside"] != "ok" || got["loopback"] != "failed" {
		t.Fatalf("%s", w.Body)
	}
	if !slices.Equal(e.connect.reachPorts, []int{9443}) {
		t.Fatalf("checked ports %v", e.connect.reachPorts)
	}
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{connect.ErrTooMany, http.StatusTooManyRequests, "rate_limited"},
		{connect.ErrUnavailable, http.StatusBadGateway, "connect_unreachable"},
		{connect.ErrNotRegistered, http.StatusConflict, "internet_unavailable"},
	} {
		e.connect.reachErr = c.err
		w := e.adminDo("POST", "/internet/check", map[string]any{"port": 9443})
		wantStatus(t, w, c.status)
		wantError(t, w, c.code)
	}
	e.connect.reachErr = nil
	for _, port := range []int{0, 70000} {
		w := e.adminDo("POST", "/internet/check", map[string]any{"port": port})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_internet_port")
	}
}

func TestInternetPutNotRegistered(t *testing.T) {
	e := internetEnv(t)
	e.connect.setErr = connect.ErrNotRegistered
	w := e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098})
	wantStatus(t, w, http.StatusConflict)
	if m := decodeBody[map[string]string](t, w); m["code"] != "internet_unavailable" || m["reason"] != "connect_not_ready" {
		t.Fatalf("%s", w.Body)
	}
	e.connect.setErr = errors.New("disk full")
	w = e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098})
	wantStatus(t, w, http.StatusInternalServerError)
}

// Leaving Connect mode turns internet access off for good: going back
// never exposes the server again without asking.
func TestLeavingConnectModeClearsInternet(t *testing.T) {
	for _, next := range []map[string]any{
		{"addressMode": "custom", "customUrl": "https://media.example"},
		{"addressMode": "unset"},
	} {
		e := internetEnv(t)
		if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('internet_port', '8098')`); err != nil {
			t.Fatal(err)
		}
		if !e.getInternet().Enabled {
			t.Fatal("not enabled before")
		}
		wantStatus(t, e.adminDo("PUT", "/settings", next), http.StatusOK)
		var v string
		if err := e.db.QueryRow(`SELECT value FROM settings WHERE key = 'internet_port'`).Scan(&v); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%v: internet_port = %q (%v), want no row", next, v, err)
		}
		wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect"}), http.StatusOK)
		if got := e.getInternet(); got.Enabled || got.Port != 0 || !got.Available {
			t.Fatalf("%v, back in Connect mode: %+v", next, got)
		}
	}
}

// Other address changes leave internet access alone.
func TestStayingInConnectModeKeepsInternet(t *testing.T) {
	e := internetEnv(t)
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('internet_port', '8098')`); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect", "customUrl": "https://media.example"}), http.StatusOK)
	if !e.getInternet().Enabled {
		t.Fatal("internet access was turned off")
	}
}

// recordApplier records the address changes and what Connect had been
// told by then.
type recordApplier struct {
	c       *fakeConnect
	applied []string
	ports   [][]int // c.setPorts at each ApplyAddress
}

func (r *recordApplier) ApplyAddress(mode, customURL string) error {
	r.applied = append(r.applied, mode)
	r.ports = append(r.ports, slices.Clone(r.c.setPorts))
	return nil
}

// Leaving Connect mode with internet access on first tells Connect to drop
// the public port (the name points back at the LAN IP), before Connect is
// stopped; with it off, nothing extra is sent.
func TestLeavingConnectModeSendsLANOnlyFirst(t *testing.T) {
	for _, next := range []map[string]any{
		{"addressMode": "custom", "customUrl": "https://media.example"},
		{"addressMode": "unset"},
	} {
		rec := &recordApplier{}
		e := internetEnv(t, func(c *Config) { c.Address = rec })
		rec.c = e.connect
		e.internetOn(8098)
		wantStatus(t, e.adminDo("PUT", "/settings", next), http.StatusOK)
		if len(rec.applied) != 1 || !slices.Equal(rec.ports[0], []int{0}) {
			t.Fatalf("%v: applied %v with SetInternetPort calls %v", next, rec.applied, rec.ports)
		}

		rec = &recordApplier{}
		e = internetEnv(t, func(c *Config) { c.Address = rec })
		rec.c = e.connect
		wantStatus(t, e.adminDo("PUT", "/settings", next), http.StatusOK)
		if len(e.connect.setPorts) != 0 {
			t.Fatalf("%v with internet off: SetInternetPort %v", next, e.connect.setPorts)
		}
	}
}

// Connect's check of the public address reaches the admin page.
func TestInternetGetPublicCheck(t *testing.T) {
	e := internetEnv(t)
	e.connect.internet.PublicCheck = "no_proof"
	if err := e.connect.SetInternetPort(context.Background(), 9443); err != nil {
		t.Fatal(err)
	}
	if got := e.getInternet(); got.PublicCheck != "no_proof" || got.Active {
		t.Fatalf("%+v", got)
	}
}

type adminInternetResp struct {
	AdminAvailable  bool `json:"adminAvailable"`
	AdminEnabled    bool `json:"adminEnabled"`
	AdminChangeable bool `json:"adminChangeable"`
}

func (e *env) putInternetAdmin(enabled bool, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.adminDo("PUT", "/internet/admin", map[string]any{"enabled": enabled}, opts...)
}

func TestInternetAdminSwitch(t *testing.T) {
	e := internetEnv(t)
	w := e.putInternetAdmin(true)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeInternetAdminUnavailable)

	wantStatus(t, e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098}), http.StatusOK)
	w = e.putInternetAdmin(true)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[adminInternetResp](t, w); !got.AdminAvailable || !got.AdminEnabled {
		t.Fatalf("%+v", got)
	}
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098"), withTLS}
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/setup", nil, out...), http.StatusOK)

	w = e.adminDo("PUT", "/internet", map[string]any{"enabled": false})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[adminInternetResp](t, w); got.AdminAvailable || got.AdminEnabled {
		t.Fatalf("%+v", got)
	}
	// Internet access is off now, so the internet gate answers first.
	w = e.do(e.h, "GET", "/admin/api/v1/setup", nil, out...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeInternetOff)
	// Back on, the admin switch is still off.
	e.internetOn(8098)
	w = e.do(e.h, "GET", "/admin/api/v1/setup", nil, out...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeAdminLANOnly)
}

func TestAdminGateCustomHost(t *testing.T) {
	e := newGuardEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://yomi.example.org", "setting"
	})
	proxy := []reqOpt{withRemote("192.168.1.2:1"), withHost("yomi.example.org")}
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, proxy...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeAdminLANOnly)
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/setup", nil, withRemote("192.168.1.5:1"), withHost("192.168.1.10:8098")), http.StatusOK)

	w = e.putInternetAdmin(true)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[adminInternetResp](t, w); !got.AdminAvailable || !got.AdminEnabled {
		t.Fatalf("%+v", got)
	}
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/setup", nil, proxy...), http.StatusOK)
}

func TestAddressModeResetsAdminSwitch(t *testing.T) {
	e := internetEnv(t, func(c *Config) {
		c.AddressMode, c.CustomURL, c.CustomURLSource = AddressCustom, "https://yomi.example.org", "setting"
	})
	wantStatus(t, e.putInternetAdmin(true), http.StatusOK)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect"}), http.StatusOK)
	w := e.adminDo("GET", "/internet", nil)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[adminInternetResp](t, w); got.AdminEnabled {
		t.Fatalf("%+v", got)
	}
}

func TestInternetAdminNotRevivedByTurningInternetBackOn(t *testing.T) {
	e := internetEnv(t)
	wantStatus(t, e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098}), http.StatusOK)
	wantStatus(t, e.putInternetAdmin(true), http.StatusOK)
	wantStatus(t, e.adminDo("PUT", "/internet", map[string]any{"enabled": false}), http.StatusOK)
	wantStatus(t, e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098}), http.StatusOK)
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098"), withTLS}
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil, out...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeAdminLANOnly)
}

// A stored flag is not enough when the mode makes the switch unavailable.
func TestInternetAdminStoredFlagNeedsAvailability(t *testing.T) {
	for name, opt := range map[string]func(*Config){
		"connect, internet off": func(c *Config) {},
		"unset":                 func(c *Config) { c.Connect = nil },
	} {
		e := internetEnv(t, opt)
		if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('internet_admin', '1')`); err != nil {
			t.Fatal(err)
		}
		e.api.internetAdmin.Store(true)
		if e.api.adminFromOutsideAllowed() {
			t.Errorf("%s: allowed", name)
		}
	}
}

func TestInternetAdminUnsetMode(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Connect = nil })
	w := e.putInternetAdmin(true)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, apierr.CodeInternetAdminUnavailable)
}

// Decision 19: the admin switch changes from the home network only.
func TestInternetAdminSwitchLANOnly(t *testing.T) {
	e := internetEnv(t)
	wantStatus(t, e.adminDo("PUT", "/internet", map[string]any{"enabled": true, "port": 8098}), http.StatusOK)
	wantStatus(t, e.putInternetAdmin(true), http.StatusOK)
	out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098"), withTLS}
	w := e.putInternetAdmin(false, out...)
	wantStatus(t, w, http.StatusForbidden)
	wantError(t, w, apierr.CodeAdminLANOnly)
	got := decodeBody[adminInternetResp](t, e.adminDo("GET", "/internet", nil))
	if !got.AdminEnabled || !got.AdminChangeable {
		t.Fatalf("at home %+v, want enabled and changeable", got)
	}
	w = e.adminDo("GET", "/internet", nil, out...)
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[adminInternetResp](t, w); !got.AdminEnabled || got.AdminChangeable {
		t.Fatalf("outside %+v, want enabled and not changeable", got)
	}
}

// The stored switch is read at startup.
func TestInternetAdminLoadedAtStartup(t *testing.T) {
	for _, internetOn := range []bool{false, true} {
		e := internetEnv(t)
		if internetOn {
			e.internetOn(8098)
		}
		if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('internet_admin', '1')`); err != nil {
			t.Fatal(err)
		}
		cfg := e.cfg
		a := New(cfg)
		out := []reqOpt{withRemote("203.0.113.9:1"), withHost("abc.s.yomi.watch:8098"), withTLS}
		w := e.do(a.Handler(), "GET", "/admin/api/v1/setup", nil, out...)
		if internetOn {
			wantStatus(t, w, http.StatusOK)
		} else {
			wantStatus(t, w, http.StatusForbidden)
			wantError(t, w, apierr.CodeInternetOff)
		}
	}
}

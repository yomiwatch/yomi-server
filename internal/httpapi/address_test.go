package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/hw"
)

// fakeAddress records ApplyAddress calls.
type fakeAddress struct {
	mu      sync.Mutex
	calls   []string // "mode url"
	err     error
	stopped bool // Running reports false
}

func (f *fakeAddress) Running() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.stopped
}

func (f *fakeAddress) ApplyAddress(mode, customURL string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.TrimSpace(mode+" "+customURL))
	return f.err
}

func (f *fakeAddress) applied() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

type addressStatusResp struct {
	Now             time.Time `json:"now"`
	Problems        []string  `json:"problems"`
	HardwareTesting bool      `json:"hardwareTesting"`
	Hardware        *struct {
		Kind string `json:"kind"`
	} `json:"hardware"`
	Connect *struct {
		State      string `json:"state"`
		Registered bool   `json:"registered"`
	} `json:"connect"`
}

func (e *env) addressStatus() addressStatusResp {
	e.t.Helper()
	w := e.adminDo("GET", "/status", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[addressStatusResp](e.t, w)
}

type addressSettingsResp struct {
	AddressMode        string `json:"addressMode"`
	CustomURL          string `json:"customUrl"`
	CustomURLEffective string `json:"customUrlEffective"`
	CustomURLSource    string `json:"customUrlSource"`
}

func withAddress(mode string, f *fakeAddress) func(*Config) {
	return func(c *Config) {
		c.AddressMode = mode
		if f != nil {
			c.Address = f
		}
	}
}

func connectProblem(p []string) bool {
	return slices.ContainsFunc(p, func(s string) bool {
		return s == "connect_not_registered" || strings.HasPrefix(s, "certificate_")
	})
}

// While the address is not set up, /status says so and reports no
// Connect problem, even when Connect is not registered.
func TestStatusAddressNotSetUp(t *testing.T) {
	e := newEnv(t, withAddress("unset", nil))
	e.connect.status = connect.ConnectStatus{}
	s := e.addressStatus()
	if s.Connect == nil || s.Connect.State != "not_set_up" {
		t.Fatalf("connect = %+v", s.Connect)
	}
	if connectProblem(s.Problems) {
		t.Fatalf("problems = %v", s.Problems)
	}
}

func TestStatusConnectStates(t *testing.T) {
	exp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		st   connect.ConnectStatus
		want string
	}{
		{connect.ConnectStatus{}, "starting"},
		{connect.ConnectStatus{LastError: connect.ErrCodeRegister}, "error"},
		{connect.ConnectStatus{Registered: true, LastError: connect.ErrCodeAddress}, "error"},
		{connect.ConnectStatus{Registered: true, CertificateExpiresAt: &exp}, "registered"},
	} {
		e := newEnv(t, withAddress("connect", nil))
		e.connect.status = c.st
		if s := e.addressStatus(); s.Connect == nil || s.Connect.State != c.want {
			t.Errorf("%+v: connect = %+v, want state %s", c.st, s.Connect, c.want)
		}
	}
	// A server from before address modes (AddressMode "") behaves as
	// connect.
	e := newEnv(t)
	if s := e.addressStatus(); s.Connect.State != "registered" {
		t.Fatalf("legacy state = %s", s.Connect.State)
	}
}

func TestStatusNow(t *testing.T) {
	e := newEnv(t)
	s := e.addressStatus()
	if !s.Now.Equal(e.clock.now()) || s.Now.Location() != time.UTC {
		t.Fatalf("now = %v, want %v", s.Now, e.clock.now())
	}
	w := e.adminDo("GET", "/status", nil)
	if !strings.Contains(w.Body.String(), `"now":"2026-11-22T12:00:00Z"`) {
		t.Fatalf("now not RFC 3339 UTC: %s", w.Body)
	}
}

func TestEventsNow(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("GET", "/events", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[struct {
		Now    time.Time `json:"now"`
		Events []any     `json:"events"`
	}](t, w)
	if !got.Now.Equal(e.clock.now()) || got.Events == nil {
		t.Fatalf("events = %s", w.Body)
	}
}

// While the first hardware test runs, /status has hardware null and
// hardwareTesting true; SetHardware ends it.
func TestStatusHardwareTesting(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Hardware, c.HardwarePending = hw.Hardware{}, true })
	s := e.addressStatus()
	if !s.HardwareTesting || s.Hardware != nil {
		t.Fatalf("while testing: %+v", s)
	}
	e.api.FirstHardware(t.Context(), hw.Hardware{Kind: "vaapi", H264: true})
	s = e.addressStatus()
	if s.HardwareTesting || s.Hardware == nil || s.Hardware.Kind != "vaapi" {
		t.Fatalf("after test: %+v", s)
	}
	w := e.adminDo("GET", "/status", nil)
	if !strings.Contains(w.Body.String(), `"hardwareTesting":false`) {
		t.Fatalf("hardwareTesting missing: %s", w.Body)
	}
}

func TestSettingsAddressModeLiveApply(t *testing.T) {
	f := &fakeAddress{}
	e := newEnv(t, withAddress("unset", f))
	s := decodeBody[addressSettingsResp](t, e.adminDo("GET", "/settings", nil))
	if s.AddressMode != "unset" {
		t.Fatalf("initial = %+v", s)
	}

	w := e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect"})
	wantStatus(t, w, http.StatusOK)
	if s := decodeBody[addressSettingsResp](t, w); s.AddressMode != "connect" {
		t.Fatalf("after connect = %+v", s)
	}

	w = e.adminDo("PUT", "/settings", map[string]any{"addressMode": "custom", "customUrl": "https://tv.example.com"})
	wantStatus(t, w, http.StatusOK)
	s = decodeBody[addressSettingsResp](t, w)
	if s.AddressMode != "custom" || s.CustomURLEffective != "https://tv.example.com" || s.CustomURLSource != "setting" {
		t.Fatalf("after custom = %+v", s)
	}
	// The custom URL counts for the TV API right away.
	if ip := e.api.tvClientIP(mustRequest(t, "192.168.1.2:1", "203.0.113.9")); ip != "203.0.113.9" {
		t.Fatalf("tvClientIP = %s, want the forwarded address", ip)
	}

	// Another URL while custom applies again; an unrelated change does not.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"customUrl": "https://other.example.com"}), 200)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"serverName": "Den"}), 200)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "unset"}), 200)
	want := []string{"connect", "custom https://tv.example.com", "custom https://other.example.com", "unset"}
	if got := f.applied(); !slices.Equal(got, want) {
		t.Fatalf("applied %q, want %q", got, want)
	}
	if ip := e.api.tvClientIP(mustRequest(t, "192.168.1.2:1", "203.0.113.9")); ip != "192.168.1.2" {
		t.Fatalf("tvClientIP after unset = %s", ip)
	}
	var stored string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'address_mode'`).Scan(&stored)
	if stored != "unset" {
		t.Fatalf("stored mode %q", stored)
	}
	// The same mode again changes nothing.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "unset"}), 200)
	if n := len(f.applied()); n != 4 {
		t.Fatalf("%d applies, want 4", n)
	}
}

func TestSettingsAddressModeErrors(t *testing.T) {
	f := &fakeAddress{}
	e := newEnv(t, withAddress("unset", f))
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"addressMode": "auto"}, "invalid_address_mode"},
		{map[string]any{"addressMode": "custom"}, "invalid_custom_url"},
		{map[string]any{"addressMode": "custom", "customUrl": ""}, "invalid_custom_url"},
		{map[string]any{"addressMode": "custom", "customUrl": "http://insecure.example.com"}, "invalid_custom_url"},
	} {
		w := e.adminDo("PUT", "/settings", c.body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
	if n := len(f.applied()); n != 0 {
		t.Fatalf("%d applies after errors", n)
	}

	// A taken TV port: nothing is stored, the mode stays.
	f.err = fmt.Errorf("listen: %w", ErrTVPortInUse)
	w := e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect"})
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "tv_port_in_use")
	if s := decodeBody[addressSettingsResp](t, e.adminDo("GET", "/settings", nil)); s.AddressMode != "unset" {
		t.Fatalf("mode after failure = %s", s.AddressMode)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'address_mode'`).Scan(&n)
	if n != 0 {
		t.Fatal("mode stored despite the failure")
	}
	f.err = errors.New("boom")
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect"}), http.StatusInternalServerError)
}

// YOMI_CUSTOM_URL forces custom: a changed mode is stored but not applied.
func TestSettingsAddressModeEnvForced(t *testing.T) {
	f := &fakeAddress{}
	e := newEnv(t, withAddress("custom", f), func(c *Config) {
		c.CustomURL, c.CustomURLSource = "https://env.example.org", "env"
	})
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"addressMode": "unset"}), 200)
	s := decodeBody[addressSettingsResp](t, e.adminDo("GET", "/settings", nil))
	if s.AddressMode != "custom" || s.CustomURLEffective != "https://env.example.org" || s.CustomURLSource != "env" {
		t.Fatalf("settings = %+v", s)
	}
	if n := len(f.applied()); n != 0 {
		t.Fatalf("applied %v", f.applied())
	}
}

func TestSession(t *testing.T) {
	e := newEnv(t)
	type sessionResp struct {
		SetUp              bool `json:"setUp"`
		OnboardingDone     bool `json:"onboardingDone"`
		MustChangePassword bool `json:"mustChangePassword"`
		Admin              *struct {
			Username string `json:"username"`
		} `json:"admin"`
	}
	get := func(opts ...reqOpt) (sessionResp, string) {
		w := e.do(e.admin, "GET", "/admin/api/v1/session", nil, opts...)
		wantStatus(t, w, http.StatusOK)
		return decodeBody[sessionResp](t, w), w.Body.String()
	}
	s, body := get()
	if s.SetUp || s.Admin != nil || s.MustChangePassword || !strings.Contains(body, `"admin":null`) {
		t.Fatalf("fresh = %s", body)
	}
	e.setupAdmin()
	s, body = get()
	if !s.SetUp || s.Admin != nil {
		t.Fatalf("set up, no cookie = %s", body)
	}
	s, body = get(withCookie(&http.Cookie{Name: adminCookie, Value: "bogus"}))
	if s.Admin != nil {
		t.Fatalf("bogus cookie = %s", body)
	}
	s, body = get(withCookie(e.adminCookie))
	if !s.SetUp || s.OnboardingDone || s.Admin == nil || s.Admin.Username != "admin" || s.MustChangePassword {
		t.Fatalf("signed in = %s", body)
	}
}

func mustRequest(t *testing.T, remote, xff string) *http.Request {
	t.Helper()
	r, err := http.NewRequest("GET", "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.RemoteAddr = remote
	r.Header.Set("X-Forwarded-For", xff)
	return r
}

// When the address applier has nothing running (a failed switch it could
// not undo), /status says not set up instead of "starting".
func TestStatusNotRunningIsNotSetUp(t *testing.T) {
	f := &fakeAddress{stopped: true}
	e := newEnv(t, withAddress("connect", f))
	e.connect.status = connect.ConnectStatus{}
	s := e.addressStatus()
	if s.Connect == nil || s.Connect.State != "not_set_up" || connectProblem(s.Problems) {
		t.Fatalf("status = %+v", s)
	}
}

// When storing fails after the live apply, the apply is undone, so memory
// and database agree.
func TestSettingsAddressModeStoreFailureRollsBack(t *testing.T) {
	f := &fakeAddress{}
	e := newEnv(t, withAddress("unset", f))
	e.setupAdmin() // writes server_name itself
	for _, op := range []string{"INSERT", "UPDATE"} {
		if _, err := e.db.Exec(`CREATE TRIGGER fail_` + op + ` BEFORE ` + op + ` ON settings
			WHEN NEW.key = 'server_name' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
			t.Fatal(err)
		}
	}
	w := e.adminDo("PUT", "/settings", map[string]any{"addressMode": "connect", "serverName": "Den"})
	wantStatus(t, w, http.StatusInternalServerError)
	if got, want := f.applied(), []string{"connect", "unset"}; !slices.Equal(got, want) {
		t.Fatalf("applied %q, want %q", got, want)
	}
	if s := decodeBody[addressSettingsResp](t, e.adminDo("GET", "/settings", nil)); s.AddressMode != "unset" {
		t.Fatalf("mode = %s", s.AddressMode)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'address_mode'`).Scan(&n)
	if n != 0 {
		t.Fatal("address_mode stored although the save failed")
	}
}

// A retest while the first test is pending ends it, and the first test's
// later result does not overwrite the retest (in memory or stored).
func TestRetestWhileFirstHardwareTestPending(t *testing.T) {
	stored := hw.Hardware{Kind: "qsv", H264: true}
	e := newEnv(t, func(c *Config) { c.Hardware, c.HardwarePending = stored, true })
	// Playback meanwhile uses the stored result of an earlier start.
	if got := e.api.currentHardware(); got.Kind != "qsv" {
		t.Fatalf("hardware while pending = %+v", got)
	}
	wantStatus(t, e.adminDo("POST", "/hardware/test", map[string]string{}), http.StatusOK)
	s := e.addressStatus()
	if s.HardwareTesting || s.Hardware == nil || s.Hardware.Kind != "vaapi" {
		t.Fatalf("after retest: %+v", s)
	}
	if e.api.FirstHardware(t.Context(), hw.Hardware{Kind: "cpu"}) {
		t.Fatal("first result applied after a retest")
	}
	if got := e.api.currentHardware(); got.Kind != "vaapi" {
		t.Fatalf("overwritten: %+v", got)
	}
	var saved string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'hardware'`).Scan(&saved)
	if !strings.Contains(saved, "vaapi") {
		t.Fatalf("stored = %q", saved)
	}
}

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
)

// fakeService stands in for connect.Service.
type fakeService struct {
	cfg      config.Config
	startErr error
	tlsCfg   *tls.Config
	mu       sync.Mutex
	started  bool
	tlsAsk   bool
	ctx      context.Context
	waited   bool
	port     int // internet port
}

func (f *fakeService) StartBackground(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	f.started, f.ctx = true, ctx
	return nil
}
func (f *fakeService) TLSConfig(ctx context.Context) (*tls.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tlsAsk = true
	if f.cfg.CustomURL != "" {
		return nil, nil
	}
	return f.tlsCfg, nil
}
func (f *fakeService) Wait() {
	<-f.ctx.Done()
	f.mu.Lock()
	f.waited = true
	f.mu.Unlock()
}
func (f *fakeService) Claim(ctx context.Context, code string, t auth.PairingTarget) error {
	return nil
}
func (f *fakeService) TMDBKey() string     { return "key-" + f.cfg.CustomURL }
func (f *fakeService) Hostname() string    { return "srv.s.yomi.watch" }
func (f *fakeService) ID() string          { return "srv" }
func (f *fakeService) LANHostname() string { return "lan.srv.s.yomi.watch" }
func (f *fakeService) Internet() connect.InternetStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return connect.InternetStatus{Port: f.port, LANSupported: true}
}
func (f *fakeService) SetInternetPort(ctx context.Context, port int) error {
	f.mu.Lock()
	f.port = port
	f.mu.Unlock()
	return nil
}
func (f *fakeService) Proof(nonce string) (string, error) { return "sig-" + nonce, nil }
func (f *fakeService) CheckReachability(ctx context.Context, port int) (connect.Reachability, error) {
	return connect.Reachability{Outside: connect.ReachOK, Loopback: connect.ReachOK}, nil
}
func (f *fakeService) Status() connect.ConnectStatus {
	return connect.ConnectStatus{Registered: true, Address: f.cfg.CustomURL}
}

type controllerEnv struct {
	c        *addressController
	mu       sync.Mutex
	services []*fakeService
	tlsSrv   *httptest.Server
	failURL  string // StartBackground fails for a service with this custom URL
}

func newControllerEnv(t *testing.T) *controllerEnv {
	t.Helper()
	ts := httptest.NewUnstartedServer(http.NotFoundHandler())
	ts.StartTLS()
	t.Cleanup(ts.Close)
	e := &controllerEnv{tlsSrv: ts}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.c = newAddressController(ctx, config.Config{Port: 8098}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(cfg config.Config) connectService {
			s := &fakeService{cfg: cfg, tlsCfg: ts.TLS.Clone()}
			e.mu.Lock()
			if e.failURL != "" && cfg.CustomURL == e.failURL {
				s.startErr = errors.New("identity unreadable")
			}
			e.services = append(e.services, s)
			e.mu.Unlock()
			return s
		})
	t.Cleanup(func() { e.c.Stop() })
	return e
}

func (e *controllerEnv) service(i int) *fakeService {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.services[i]
}

func (e *controllerEnv) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.services)
}

func TestAddressControllerUnset(t *testing.T) {
	e := newControllerEnv(t)
	if err := e.c.ApplyAddress(httpapi.AddressUnset, ""); err != nil {
		t.Fatal(err)
	}
	if e.count() != 0 {
		t.Fatal("Connect started while unset")
	}
	if st := e.c.Status(); st.Registered || e.c.Hostname() != "" || e.c.ID() != "" {
		t.Fatalf("status while unset = %+v", st)
	}
	if err := e.c.Claim(t.Context(), "ABC234", auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, connect.ErrNotRegistered) {
		t.Fatalf("claim while unset: %v", err)
	}
	// custom without a URL is not set up either.
	if err := e.c.ApplyAddress(httpapi.AddressCustom, ""); err != nil || e.count() != 0 {
		t.Fatalf("custom without URL: %v, %d services", err, e.count())
	}
}

func TestAddressControllerLiveSwitch(t *testing.T) {
	e := newControllerEnv(t)
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil {
		t.Fatal(err)
	}
	s0 := e.service(0)
	if !s0.started || !s0.tlsAsk || s0.cfg.CustomURL != "" {
		t.Fatalf("connect service = %+v", s0)
	}
	if !e.c.Status().Registered || e.c.Hostname() != "srv.s.yomi.watch" {
		t.Fatal("status not from the running service")
	}
	// The same again changes nothing.
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil || e.count() != 1 {
		t.Fatalf("again: %v, %d services", err, e.count())
	}

	// To custom: a new service with the URL.
	if err := e.c.ApplyAddress(httpapi.AddressCustom, "https://tv.example.com"); err != nil {
		t.Fatal(err)
	}
	if e.count() != 2 || e.service(1).cfg.CustomURL != "https://tv.example.com" {
		t.Fatalf("services %d", e.count())
	}
	s0.mu.Lock()
	waited := s0.waited
	s0.mu.Unlock()
	if !waited {
		t.Fatal("old service not stopped")
	}
	if k := e.c.TMDBKey(); k != "key-https://tv.example.com" {
		t.Fatalf("TMDB key %q", k)
	}

	// Back to unset: service stopped, last key kept.
	if err := e.c.ApplyAddress(httpapi.AddressUnset, ""); err != nil {
		t.Fatal(err)
	}
	if e.c.Status().Registered {
		t.Fatal("status after unset")
	}
	if k := e.c.TMDBKey(); k != "key-https://tv.example.com" {
		t.Fatalf("TMDB key after unset %q", k)
	}
	// And on again.
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil {
		t.Fatal(err)
	}
	if !e.c.Running() {
		t.Fatal("not running again")
	}
}

// The controller owns no listener: it only hands out the TLS config that
// the sniffing listener of main uses for each new connection.
func TestApplyAddressSetsTLS(t *testing.T) {
	e := newControllerEnv(t)
	if e.c.TLS() != nil {
		t.Fatal("TLS config before any address")
	}
	if err := e.c.ApplyAddress(httpapi.AddressUnset, ""); err != nil || e.c.TLS() != nil {
		t.Fatalf("unset: %v, TLS %v", err, e.c.TLS())
	}
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil {
		t.Fatal(err)
	}
	if e.c.TLS() == nil {
		t.Fatal("no TLS config in connect mode")
	}
	if err := e.c.ApplyAddress(httpapi.AddressCustom, "https://tv.example.com"); err != nil {
		t.Fatal(err)
	}
	if e.c.TLS() != nil {
		t.Fatal("TLS config in custom mode: the proxy provides https")
	}
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil || e.c.TLS() == nil {
		t.Fatalf("connect again: %v, TLS %v", err, e.c.TLS())
	}
	if err := e.c.ApplyAddress(httpapi.AddressUnset, ""); err != nil {
		t.Fatal(err)
	}
	if e.c.TLS() != nil {
		t.Fatal("TLS config after unset")
	}
}

func TestResolveAddressMode(t *testing.T) {
	ctx := t.Context()
	// Fresh install: unset, and stored.
	d, dir := testDB(t), t.TempDir()
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressUnset {
		t.Fatalf("fresh: %q, %v", m, err)
	}
	var v string
	d.QueryRow(`SELECT value FROM settings WHERE key = 'address_mode'`).Scan(&v)
	if v != "unset" {
		t.Fatalf("stored %q", v)
	}
	// A stored mode wins over what an upgrade would derive.
	os.WriteFile(filepath.Join(dir, "identity.json"), []byte(`{"id":"srv1"}`), 0o600)
	if m, _ := resolveAddressMode(ctx, d, dir, ""); m != httpapi.AddressUnset {
		t.Fatalf("stored mode not kept: %q", m)
	}
	// YOMI_CUSTOM_URL forces custom (and stores nothing).
	if m, _ := resolveAddressMode(ctx, d, dir, "https://env.example.org"); m != httpapi.AddressCustom {
		t.Fatalf("env: %q", m)
	}
	d.QueryRow(`SELECT value FROM settings WHERE key = 'address_mode'`).Scan(&v)
	if v != "unset" {
		t.Fatalf("env changed the stored mode to %q", v)
	}

	// Upgrade, registered: connect.
	d, dir = testDB(t), t.TempDir()
	os.WriteFile(filepath.Join(dir, "identity.json"), []byte(`{"id":"srv1"}`), 0o600)
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressConnect {
		t.Fatalf("registered: %q, %v", m, err)
	}
	// Upgrade with a custom URL (also registered, as before): custom.
	d, dir = testDB(t), t.TempDir()
	os.WriteFile(filepath.Join(dir, "identity.json"), []byte(`{"id":"srv1"}`), 0o600)
	d.Exec(`INSERT INTO settings(key, value) VALUES('custom_url', 'https://tv.example.com')`)
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressCustom {
		t.Fatalf("custom URL: %q, %v", m, err)
	}
	// A stored custom URL that is not valid does not make it custom: a
	// registered server stays on connect, an unregistered one is unset.
	d, dir = testDB(t), t.TempDir()
	os.WriteFile(filepath.Join(dir, "identity.json"), []byte(`{"id":"srv1"}`), 0o600)
	d.Exec(`INSERT INTO settings(key, value) VALUES('custom_url', 'http://insecure.example.com')`)
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressConnect {
		t.Fatalf("registered, rejected URL: %q, %v", m, err)
	}
	d, dir = testDB(t), t.TempDir()
	d.Exec(`INSERT INTO settings(key, value) VALUES('custom_url', 'http://insecure.example.com')`)
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressUnset {
		t.Fatalf("unregistered, rejected URL: %q, %v", m, err)
	}
	// Only a key, never registered: unset.
	d, dir = testDB(t), t.TempDir()
	os.WriteFile(filepath.Join(dir, "identity.key"), []byte("x"), 0o600)
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressUnset {
		t.Fatalf("key only: %q, %v", m, err)
	}
	// An invalid stored mode is derived again.
	d, dir = testDB(t), t.TempDir()
	d.Exec(`INSERT INTO settings(key, value) VALUES('address_mode', 'bogus')`)
	if m, err := resolveAddressMode(ctx, d, dir, ""); err != nil || m != httpapi.AddressUnset {
		t.Fatalf("bogus: %q, %v", m, err)
	}
}

// After Stop (shutdown) nothing starts again.
func TestAddressControllerAfterStop(t *testing.T) {
	e := newControllerEnv(t)
	e.c.Stop()
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err == nil {
		t.Fatal("apply after Stop succeeded")
	}
	if e.count() != 0 || e.c.Running() {
		t.Fatal("started after Stop")
	}
}

// A failed switch restores the previous mode.
func TestAddressControllerFailedSwitchRestores(t *testing.T) {
	e := newControllerEnv(t)
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.failURL = "https://bad.example.com"
	e.mu.Unlock()
	if err := e.c.ApplyAddress(httpapi.AddressCustom, "https://bad.example.com"); err == nil {
		t.Fatal("expected an error")
	}
	if !e.c.Running() || e.count() != 3 || e.service(2).cfg.CustomURL != "" {
		t.Fatalf("previous mode not restored: running %v, %d services", e.c.Running(), e.count())
	}
	if e.c.TLS() == nil {
		t.Fatal("TLS config lost after the restore")
	}
	// When the previous mode cannot start again either, nothing runs.
	e.mu.Lock()
	e.failURL = ""
	e.mu.Unlock()
	if err := e.c.ApplyAddress(httpapi.AddressCustom, "https://a.example.com"); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.failURL = "https://a.example.com" // the restore fails too
	e.mu.Unlock()
	e.c.newService = func(cfg config.Config) connectService {
		return &fakeService{cfg: cfg, startErr: errors.New("broken")}
	}
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err == nil {
		t.Fatal("expected an error")
	}
	if e.c.Running() {
		t.Fatal("still running after a failed restore")
	}
	if e.c.TLS() != nil {
		t.Fatal("TLS config still set")
	}
}

func TestWebURLFollowsInternetPort(t *testing.T) {
	for _, c := range []struct {
		custom, host string
		in           connect.InternetStatus
		want         string
	}{
		{"https://tv.example.org", "abc.s.yomi.watch", connect.InternetStatus{}, "https://tv.example.org"},
		{"https://tv.example.org", "abc.s.yomi.watch", connect.InternetStatus{Port: 9443, Active: true}, "https://tv.example.org"},
		{"", "abc.s.yomi.watch", connect.InternetStatus{}, "https://abc.s.yomi.watch:8098"},
		// Not confirmed yet (a restart while Connect is down) or a transient
		// failure: the configured port, which the owner forwards.
		{"", "abc.s.yomi.watch", connect.InternetStatus{Port: 9443}, "https://abc.s.yomi.watch:9443"},
		{"", "abc.s.yomi.watch", connect.InternetStatus{Port: 9443, Active: true, LastError: "rate_limited"}, "https://abc.s.yomi.watch:9443"},
		{"", "abc.s.yomi.watch", connect.InternetStatus{Port: 9443, LastError: "address_failed"}, "https://abc.s.yomi.watch:9443"},
		// Connect refused it for good: no public address, so the TV port.
		{"", "abc.s.yomi.watch", connect.InternetStatus{Port: 9443, LastError: "no_public_ip"}, "https://abc.s.yomi.watch:8098"},
		{"", "abc.s.yomi.watch", connect.InternetStatus{Port: 9443, Active: true}, "https://abc.s.yomi.watch:9443"},
		{"", "abc.s.yomi.watch", connect.InternetStatus{Port: 443, Active: true}, "https://abc.s.yomi.watch"},
		{"", "", connect.InternetStatus{Port: 9443, Active: true}, ""},
	} {
		if got := webURL(c.custom, c.host, 8098, c.in); got != c.want {
			t.Errorf("webURL(%q, %q, 8098, %+v) = %q, want %q", c.custom, c.host, c.in, got, c.want)
		}
	}
	if got := webURL("", "abc.s.yomi.watch", 443, connect.InternetStatus{}); got != "https://abc.s.yomi.watch" {
		t.Errorf("TV port 443: %q", got)
	}
	if got := lanURL("lan.abc.s.yomi.watch", 8098); got != "https://lan.abc.s.yomi.watch:8098" {
		t.Errorf("lanURL = %q", got)
	}
	if got := lanURL("", 8098); got != "" {
		t.Errorf("lanURL without a LAN name = %q", got)
	}
}

// While nothing runs, the controller answers the internet methods with
// zero values and ErrNotRegistered.
func TestAddressControllerInternetWhileUnset(t *testing.T) {
	e := newControllerEnv(t)
	c := e.c
	if c.LANHostname() != "" || c.Internet() != (connect.InternetStatus{}) {
		t.Fatalf("%q %+v", c.LANHostname(), c.Internet())
	}
	if err := c.SetInternetPort(context.Background(), 8098); !errors.Is(err, connect.ErrNotRegistered) {
		t.Fatalf("SetInternetPort: %v", err)
	}
	if _, err := c.CheckReachability(context.Background(), 8098); !errors.Is(err, connect.ErrNotRegistered) {
		t.Fatalf("CheckReachability: %v", err)
	}
	if err := c.ApplyAddress("connect", ""); err != nil {
		t.Fatal(err)
	}
	if c.LANHostname() != "lan.srv.s.yomi.watch" || c.Internet().Port != 0 {
		t.Fatalf("%q %+v", c.LANHostname(), c.Internet())
	}
	if err := c.SetInternetPort(context.Background(), 9443); err != nil || c.Internet().Port != 9443 {
		t.Fatalf("%v %+v", err, c.Internet())
	}
	if r, err := c.CheckReachability(context.Background(), 9443); err != nil || r.Outside != connect.ReachOK {
		t.Fatalf("%+v %v", r, err)
	}
}

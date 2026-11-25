package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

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
func (f *fakeService) Claim(ctx context.Context, code string, householdID int64) error { return nil }
func (f *fakeService) TMDBKey() string                                                 { return "key-" + f.cfg.CustomURL }
func (f *fakeService) Hostname() string                                                { return "srv.s.yomi.watch" }
func (f *fakeService) ID() string                                                      { return "srv" }
func (f *fakeService) Status() connect.ConnectStatus {
	return connect.ConnectStatus{Registered: true, Address: f.cfg.CustomURL}
}

type controllerEnv struct {
	c         *addressController
	mu        sync.Mutex
	services  []*fakeService
	addr      string // address the TV listener got last
	listenErr error
	tlsSrv    *httptest.Server
	failURL   string // StartBackground fails for a service with this custom URL
}

func newControllerEnv(t *testing.T) *controllerEnv {
	t.Helper()
	ts := httptest.NewUnstartedServer(http.NotFoundHandler())
	ts.StartTLS()
	t.Cleanup(ts.Close)
	e := &controllerEnv{tlsSrv: ts}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.c = newAddressController(ctx, config.Config{HTTPSPort: 8098}, slog.New(slog.NewTextHandler(io.Discard, nil)),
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
	e.c.listen = func() (net.Listener, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.listenErr != nil {
			return nil, e.listenErr
		}
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			e.addr = l.Addr().String()
		}
		return l, err
	}
	e.c.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "tv")
	})
	t.Cleanup(func() { e.c.Stop(context.Background()) })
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

func (e *controllerEnv) get(t *testing.T, https bool) (string, error) {
	t.Helper()
	e.mu.Lock()
	addr := e.addr
	e.mu.Unlock()
	cl := &http.Client{Timeout: 3 * time.Second}
	url := "http://" + addr + "/"
	if https {
		cl = e.tlsSrv.Client()
		cl.Timeout = 3 * time.Second
		url = "https://" + addr + "/"
	}
	resp, err := cl.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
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
	if err := e.c.Claim(t.Context(), "ABC234", 1); !errors.Is(err, connect.ErrNotRegistered) {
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
	if body, err := e.get(t, true); err != nil || body != "tv" {
		t.Fatalf("https TV API: %q, %v", body, err)
	}
	if !e.c.Status().Registered || e.c.Hostname() != "srv.s.yomi.watch" {
		t.Fatal("status not from the running service")
	}
	// The same again changes nothing.
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil || e.count() != 1 {
		t.Fatalf("again: %v, %d services", err, e.count())
	}

	// To custom: a new service with the URL, the TV API on plain http on
	// the same listener.
	addr := e.addr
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
	if e.addr != addr {
		t.Fatal("listener reopened")
	}
	if body, err := e.get(t, false); err != nil || body != "tv" {
		t.Fatalf("http TV API: %q, %v", body, err)
	}
	if k := e.c.TMDBKey(); k != "key-https://tv.example.com" {
		t.Fatalf("TMDB key %q", k)
	}

	// Back to unset: listener closed, service stopped, last key kept.
	if err := e.c.ApplyAddress(httpapi.AddressUnset, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.get(t, false); err == nil {
		t.Fatal("TV API still answers after unset")
	}
	if e.c.Status().Registered {
		t.Fatal("status after unset")
	}
	if k := e.c.TMDBKey(); k != "key-https://tv.example.com" {
		t.Fatalf("TMDB key after unset %q", k)
	}
	// And on again: a new listener.
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err != nil {
		t.Fatal(err)
	}
	if body, err := e.get(t, true); err != nil || body != "tv" {
		t.Fatalf("https TV API again: %q, %v", body, err)
	}
}

func TestAddressControllerPortInUse(t *testing.T) {
	e := newControllerEnv(t)
	e.listenErr = &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
	err := e.c.ApplyAddress(httpapi.AddressConnect, "")
	if !errors.Is(err, httpapi.ErrTVPortInUse) || !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("err = %v", err)
	}
	if e.count() != 0 {
		t.Fatal("Connect started although the port is taken")
	}
	var pe *portInUseError
	if !errors.As(serveError("tv", 8098, err), &pe) || pe.Env != "YOMI_HTTPS_PORT" {
		t.Fatalf("serveError = %v", serveError("tv", 8098, err))
	}
	e.listenErr = fmt.Errorf("other")
	if err := e.c.ApplyAddress(httpapi.AddressConnect, ""); err == nil || errors.Is(err, httpapi.ErrTVPortInUse) {
		t.Fatalf("other error = %v", err)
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
	e.c.Stop(context.Background())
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
	if body, err := e.get(t, true); err != nil || body != "tv" {
		t.Fatalf("https TV API after restore: %q, %v", body, err)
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
	if _, err := e.get(t, false); err == nil {
		t.Fatal("TV API still open")
	}
}

func TestWebURL(t *testing.T) {
	for _, c := range []struct {
		custom, host string
		port         int
		want         string
	}{
		{"https://tv.example.org", "abc.s.yomi.watch", 8098, "https://tv.example.org"},
		{"", "abc.s.yomi.watch", 8098, "https://abc.s.yomi.watch:8098"},
		{"", "", 8098, ""},
	} {
		if got := webURL(c.custom, c.host, c.port); got != c.want {
			t.Errorf("webURL(%q, %q, %d) = %q, want %q", c.custom, c.host, c.port, got, c.want)
		}
	}
}

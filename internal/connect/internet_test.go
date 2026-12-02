package connect

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
)

func lanDetect() (string, error) { return "192.168.1.10", nil }

// lockedBuffer is a bytes.Buffer safe for the service's goroutines and the test.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startInternet starts a service with the LAN IP 192.168.1.10.
func startInternet(t *testing.T, e *testEnv, opts Options) *Service {
	t.Helper()
	opts.DetectLANIP = lanDetect
	s := e.service(opts)
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func lastAddress(t *testing.T, e *testEnv) protocol.AddressRequest {
	t.Helper()
	a := e.fake.snapshot().addresses
	if len(a) == 0 {
		t.Fatal("no address requests")
	}
	return a[len(a)-1]
}

func storedInternetPort(t *testing.T, e *testEnv) (string, bool) {
	t.Helper()
	var v string
	err := e.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, internetSetting).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return v, true
}

func TestInternetPortSentToConnect(t *testing.T) {
	e := newEnv(t)
	s := startInternet(t, e, Options{})
	if s.LANHostname() != "lan.srv1.yomi.direct" {
		t.Fatalf("LAN hostname %q", s.LANHostname())
	}
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	if got := lastAddress(t, e); got != (protocol.AddressRequest{LANIP: "192.168.1.10", Port: 8443, PublicPort: 9443}) {
		t.Fatalf("last address %+v", got)
	}
	want := InternetStatus{Port: 9443, Active: true, PublicIP: "203.0.113.7", LANSupported: true}
	if got := s.Internet(); got != want {
		t.Fatalf("Internet() = %+v, want %+v", got, want)
	}
	if v, ok := storedInternetPort(t, e); !ok || v != "9443" {
		t.Fatalf("stored setting %q, %v", v, ok)
	}
	if st := s.Status(); st.Address != "192.168.1.10:8443" || st.LastError != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestInternetOffSendsLANOnly(t *testing.T) {
	e := newEnv(t)
	s := startInternet(t, e, Options{})
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	if err := s.SetInternetPort(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if got := lastAddress(t, e); got != (protocol.AddressRequest{LANIP: "192.168.1.10", Port: 8443}) {
		t.Fatalf("last address %+v", got)
	}
	if got := s.Internet(); got.Active || got.Port != 0 || got.PublicIP != "" || !got.LANSupported {
		t.Fatalf("Internet() = %+v", got)
	}
	if v, ok := storedInternetPort(t, e); ok {
		t.Fatalf("setting still stored: %q", v)
	}
}

func TestInternetPortSurvivesRestart(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES(?, '9443')`, internetSetting); err != nil {
		t.Fatal(err)
	}
	s := startInternet(t, e, Options{})
	a := e.fake.snapshot().addresses
	if len(a) == 0 || a[0].PublicPort != 9443 {
		t.Fatalf("addresses %+v", a)
	}
	if got := s.Internet(); got.Port != 9443 || !got.Active {
		t.Fatalf("Internet() = %+v", got)
	}
}

func TestPublicAddressRefreshedEveryInterval(t *testing.T) {
	e := newEnv(t)
	s := startInternet(t, e, Options{AddressInterval: 20 * time.Millisecond})
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.publicIP = "198.51.100.4" })
	waitFor(t, "new public IP", func() bool { return s.Internet().PublicIP == "198.51.100.4" })
}

func TestNoRefreshWhileInternetOff(t *testing.T) {
	e := newEnv(t)
	startInternet(t, e, Options{AddressInterval: 20 * time.Millisecond})
	time.Sleep(100 * time.Millisecond)
	if n := len(e.fake.snapshot().addresses); n != 1 {
		t.Fatalf("%d address requests, want 1", n)
	}
}

func TestLegacyConnectHasNoLANName(t *testing.T) {
	e := newEnv(t)
	e.fake.set(func(f *fakeConnect) { f.legacy = true })
	s := startInternet(t, e, Options{})
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	if s.LANHostname() != "" {
		t.Fatalf("LAN hostname %q", s.LANHostname())
	}
	if got := s.Internet(); got.LANSupported || got.Active {
		t.Fatalf("Internet() = %+v", got)
	}
}

func TestNoPublicIPTracked(t *testing.T) {
	e := newEnv(t)
	e.fake.set(func(f *fakeConnect) { f.noPublic = true })
	s := startInternet(t, e, Options{})
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatalf("a Connect failure is not returned: %v", err)
	}
	if got := s.Internet(); got.LastError != ErrCodeNoPublicIP || got.Active || got.Port != 9443 {
		t.Fatalf("Internet() = %+v", got)
	}
	if st := s.Status(); st.LastError != ErrCodeAddress || st.LastErrorDetail != protocol.CodeNoPublicIP {
		t.Fatalf("status %+v", st)
	}
	// Fixed at Connect: the next update succeeds and clears the error.
	e.fake.set(func(f *fakeConnect) { f.noPublic = false })
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	if got := s.Internet(); got.LastError != "" || !got.Active {
		t.Fatalf("after recovery Internet() = %+v", got)
	}
}

func TestSetInternetPortRejectsInvalidPort(t *testing.T) {
	e := newEnv(t)
	s := startInternet(t, e, Options{})
	for _, p := range []int{-1, 65536} {
		if err := s.SetInternetPort(t.Context(), p); err == nil {
			t.Errorf("port %d accepted", p)
		}
	}
	if _, ok := storedInternetPort(t, e); ok {
		t.Fatal("invalid port stored")
	}
}

func TestCertificateCoversLANName(t *testing.T) {
	e := newEnv(t)
	var managed []string
	s := e.service(Options{DetectLANIP: lanDetect})
	s.manage = func(_ context.Context, _ *certmagic.Config, names []string) error {
		managed = names
		return nil
	}
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TLSConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(managed, []string{"srv1.yomi.direct", "*.srv1.yomi.direct"}) {
		t.Fatalf("managed names %v", managed)
	}
}

func TestAddressCarriesThePort(t *testing.T) {
	e := newEnv(t)
	e.cfg.Port = 8443
	s := startInternet(t, e, Options{AddressInterval: 10 * time.Millisecond})
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := s.SetInternetPort(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	a := e.fake.snapshot().addresses
	if len(a) < 3 {
		t.Fatalf("only %d address requests", len(a))
	}
	for _, r := range a {
		if r.Port != 8443 || (r.PublicPort != 0 && r.PublicPort != 9443) {
			t.Fatalf("address %+v", r)
		}
	}
}

// A failure where Connect changed nothing (rate limit, DNS provider, its
// own outage, not reached) keeps internet access active with the public
// IP it confirmed last; only the error is recorded.
func TestTransientFailureKeepsInternetActive(t *testing.T) {
	for _, c := range []struct {
		name   string
		break_ func(f *fakeConnect)
		code   string
	}{
		{"rate limited", func(f *fakeConnect) { f.addrFail, f.addrCode = 429, protocol.CodeRateLimited }, protocol.CodeRateLimited},
		{"dns failed", func(f *fakeConnect) { f.addrFail, f.addrCode = 502, protocol.CodeDNSFailed }, protocol.CodeDNSFailed},
		{"down", func(f *fakeConnect) { f.down = true }, protocol.CodeInternal},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			s := startInternet(t, e, Options{})
			if err := s.SetInternetPort(t.Context(), 9443); err != nil {
				t.Fatal(err)
			}
			e.fake.set(c.break_)
			if err := s.updateAddress(t.Context()); err == nil {
				t.Fatal("update succeeded")
			}
			want := InternetStatus{Port: 9443, Active: true, PublicIP: "203.0.113.7", LANSupported: true, LastError: c.code}
			if got := s.Internet(); got != want {
				t.Fatalf("Internet() = %+v, want %+v", got, want)
			}
		})
	}
	t.Run("not reached", func(t *testing.T) {
		e := newEnv(t)
		s := startInternet(t, e, Options{})
		if err := s.SetInternetPort(t.Context(), 9443); err != nil {
			t.Fatal(err)
		}
		e.srv.Close()
		if err := s.updateAddress(t.Context()); err == nil {
			t.Fatal("update succeeded")
		}
		if got := s.Internet(); !got.Active || got.PublicIP != "203.0.113.7" || got.LastError != ErrCodeAddress {
			t.Fatalf("Internet() = %+v", got)
		}
	})
}

// A definitive refusal (the request itself is wrong, or Connect no longer
// knows the server) clears it.
func TestRefusalClearsInternetActive(t *testing.T) {
	for _, code := range []string{protocol.CodeInvalidPort, protocol.CodeInvalidSignature, protocol.CodeServerBlocked} {
		t.Run(code, func(t *testing.T) {
			e := newEnv(t)
			s := startInternet(t, e, Options{})
			if err := s.SetInternetPort(t.Context(), 9443); err != nil {
				t.Fatal(err)
			}
			e.fake.set(func(f *fakeConnect) { f.addrFail, f.addrCode = 400, code })
			s.updateAddress(t.Context())
			if got := s.Internet(); got.Active || got.PublicIP != "" || got.LastError != code || got.Port != 9443 {
				t.Fatalf("Internet() = %+v", got)
			}
		})
	}
}

// After a restart while Connect is down, the stored port is known before
// any address update succeeded (the web address follows it).
func TestInternetPortKnownWhileConnectDown(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES(?, '9443')`, internetSetting); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.down = true })
	s := e.service(Options{DetectLANIP: lanDetect})
	s.Start(t.Context())
	if got := s.Internet(); got.Port != 9443 {
		t.Fatalf("Internet() = %+v", got)
	}
}

// A newer Connect publishes the public address only after checking that
// this server answers there; until then Internet() says what it found.
func TestPublicCheckReported(t *testing.T) {
	e := newEnv(t)
	e.fake.set(func(f *fakeConnect) { f.publicChk = protocol.PublicCheckNoProof })
	s := startInternet(t, e, Options{})
	if err := s.SetInternetPort(t.Context(), 9443); err != nil {
		t.Fatal(err)
	}
	want := InternetStatus{Port: 9443, LANSupported: true, PublicCheck: protocol.PublicCheckNoProof}
	if got := s.Internet(); got != want {
		t.Fatalf("Internet() = %+v, want %+v", got, want)
	}
	e.fake.set(func(f *fakeConnect) { f.publicChk = protocol.PublicCheckOK })
	if err := s.updateAddress(t.Context()); err != nil {
		t.Fatal(err)
	}
	want = InternetStatus{Port: 9443, Active: true, PublicIP: "203.0.113.7", LANSupported: true, PublicCheck: protocol.PublicCheckOK}
	if got := s.Internet(); got != want {
		t.Fatalf("Internet() = %+v, want %+v", got, want)
	}
	if err := s.SetInternetPort(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if got := s.Internet(); got.PublicCheck != "" || got.Active {
		t.Fatalf("Internet() after off = %+v", got)
	}
}

// The proof route's answer: the registered key over Connect's nonce.
func TestProofSignsWithRegisteredKey(t *testing.T) {
	e := newEnv(t)
	s := e.service(Options{DetectLANIP: lanDetect})
	if _, err := s.Proof(protocol.NewNonce()); !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("before Start: %v", err)
	}
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	nonce := protocol.NewNonce()
	sig, err := s.Proof(nonce)
	if err != nil {
		t.Fatal(err)
	}
	if !protocol.VerifyProof(e.fake.pub, "srv1", nonce, sig) {
		t.Fatal("proof does not verify with the registered key")
	}
	if _, err := s.Proof("bad nonce"); err == nil || errors.Is(err, ErrNotRegistered) {
		t.Fatalf("bad nonce: %v", err)
	}
}

func startVPS(t *testing.T, e *testEnv) *Service {
	t.Helper()
	s := e.service(Options{VPS: true, DetectLANIP: func() (string, error) {
		t.Error("DetectLANIP called in VPS mode")
		return "", errors.New("must not be called")
	}, OwnCertificate: haveCertificate})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

// haveCertificate: a certificate for the server's name is cached.
func haveCertificate(string) []byte { return []byte{1} }

// In VPS mode the address goes to Connect only once the certificate is
// there: Connect checks the name over TLS and caches a failure for minutes.
// It goes right after the certificate arrives, not at the next 5-minute tick.
func TestVPSAddressWaitsForCertificate(t *testing.T) {
	e := newEnv(t)
	var cert atomic.Bool
	s := e.service(Options{VPS: true, CertPollInterval: 5 * time.Millisecond, OwnCertificate: func(string) []byte {
		if cert.Load() {
			return []byte{1}
		}
		return nil
	}})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := e.fake.snapshot().addresses; len(got) != 0 {
		t.Fatalf("address sent before the certificate: %+v", got)
	}
	if st := s.Status(); st.LastError != "" || st.Address != "" {
		t.Fatalf("status while waiting %+v", st)
	}
	cert.Store(true)
	waitFor(t, "address after the certificate", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	if got := lastAddress(t, e); got != (protocol.AddressRequest{Port: 8443, PublicPort: 8443}) {
		t.Fatalf("last address %+v", got)
	}
	waitFor(t, "active", func() bool { return s.Internet().Active })
}

// With a custom URL in VPS mode there is no certificate to wait for.
func TestVPSCustomURLDoesNotWaitForCertificate(t *testing.T) {
	e := newEnv(t)
	e.cfg.CustomURL = "https://tv.example.com"
	s := e.service(Options{VPS: true, OwnCertificate: func(string) []byte { return nil }})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := lastAddress(t, e); got != (protocol.AddressRequest{CustomURL: "https://tv.example.com"}) {
		t.Fatalf("last address %+v", got)
	}
}

func TestVPSAddressIsPublicOnly(t *testing.T) {
	e := newEnv(t)
	s := startVPS(t, e)
	if got := lastAddress(t, e); got != (protocol.AddressRequest{LANIP: "", Port: 8443, PublicPort: 8443}) {
		t.Fatalf("last address %+v", got)
	}
	if st := s.Status(); st.Address != "public:8443" || st.LastError != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestVPSInternetAlwaysOn(t *testing.T) {
	e := newEnv(t)
	s := startVPS(t, e)
	in := s.Internet()
	if in.Port != 8443 || !in.LANSupported || !in.Active || in.PublicIP != "203.0.113.7" {
		t.Fatalf("Internet() = %+v", in)
	}
	if err := s.SetInternetPort(t.Context(), 9443); !errors.Is(err, ErrVPSFixed) {
		t.Fatalf("SetInternetPort: %v", err)
	}
	if _, ok := storedInternetPort(t, e); ok {
		t.Fatal("a setting was stored")
	}
}

func TestVPSOldConnect(t *testing.T) {
	e := newEnv(t)
	e.fake.mu.Lock()
	e.fake.addrFail, e.fake.addrCode = 400, protocol.CodeInvalidAddressRequest
	e.fake.mu.Unlock()
	s := startVPS(t, e)
	waitFor(t, "vps_unsupported", func() bool { return s.Status().LastError == ErrCodeVPSUnsupported })
	if ErrCodeVPSUnsupported != "vps_unsupported" {
		t.Fatal(ErrCodeVPSUnsupported)
	}
}

// An older Connect is reported in the log once, not on every retry.
func TestVPSOldConnectWarnsOnce(t *testing.T) {
	e := newEnv(t)
	e.fake.mu.Lock()
	e.fake.addrFail, e.fake.addrCode = 400, protocol.CodeInvalidAddressRequest
	e.fake.mu.Unlock()
	var logs lockedBuffer
	s := e.service(Options{VPS: true, OwnCertificate: haveCertificate, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "three address attempts", func() bool { return len(e.fake.snapshot().addresses) >= 3 })
	if n := strings.Count(logs.String(), "Yomi Connect does not support VPS hosting yet"); n != 1 {
		t.Fatalf("warning logged %d times, want 1:\n%s", n, logs.String())
	}
}

func TestVPSWithCustomURLKeepsCustomURL(t *testing.T) {
	e := newEnv(t)
	e.cfg.CustomURL = "https://tv.example.com"
	s := startVPS(t, e)
	if got := lastAddress(t, e); got != (protocol.AddressRequest{CustomURL: "https://tv.example.com"}) {
		t.Fatalf("last address %+v", got)
	}
	if st := s.Status(); st.Address != "https://tv.example.com" {
		t.Fatalf("status %+v", st)
	}
}

func TestHomeInvalidAddressRequestIsAddressFailed(t *testing.T) {
	e := newEnv(t)
	e.fake.mu.Lock()
	e.fake.addrFail, e.fake.addrCode = 400, protocol.CodeInvalidAddressRequest
	e.fake.mu.Unlock()
	s := e.service(Options{DetectLANIP: lanDetect})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "address_failed", func() bool { return s.Status().LastError != "" })
	if got := s.Status().LastError; got != ErrCodeAddress {
		t.Fatalf("LastError %q", got)
	}
}

func TestVPSWithCustomURLInvalidAddressIsAddressFailed(t *testing.T) {
	e := newEnv(t)
	e.cfg.CustomURL = "https://tv.example.com"
	e.fake.mu.Lock()
	e.fake.addrFail, e.fake.addrCode = 400, protocol.CodeInvalidAddressRequest
	e.fake.mu.Unlock()
	s := startVPS(t, e)
	waitFor(t, "an address error", func() bool { return s.Status().LastError != "" })
	if got := s.Status().LastError; got != ErrCodeAddress {
		t.Fatalf("LastError %q", got)
	}
}

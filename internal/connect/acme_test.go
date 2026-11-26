package connect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
	"github.com/yomiwatch/yomi-server/internal/events"
)

type fakeChallenger struct {
	set, cleared []string
	err          error
}

func (f *fakeChallenger) SetChallenge(_ context.Context, v string) error {
	f.set = append(f.set, v)
	return f.err
}

func (f *fakeChallenger) ClearChallenge(_ context.Context, v string) error {
	f.cleared = append(f.cleared, v)
	return f.err
}

func TestDNSProvider(t *testing.T) {
	f := &fakeChallenger{}
	p := &dnsProvider{client: func() (challenger, error) { return f, nil }}
	ctx := t.Context()
	recs := []libdns.Record{
		libdns.RR{Type: "TXT", Name: "_acme-challenge.abc.s", Data: "value1", TTL: time.Minute},
		libdns.TXT{Name: "_acme-challenge.abc", Text: "value2"},
		libdns.RR{Type: "TXT", Name: "something-else", Data: "x"},
		libdns.RR{Type: "A", Name: "_acme-challenge", Data: "192.168.1.2"},
	}
	got, err := p.AppendRecords(ctx, "yomi.watch.", recs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(f.set) != 2 || f.set[0] != "value1" || f.set[1] != "value2" {
		t.Fatalf("added %v, set %v", got, f.set)
	}
	got, err = p.DeleteRecords(ctx, "yomi.watch.", recs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(f.cleared) != 2 || f.cleared[0] != "value1" || f.cleared[1] != "value2" {
		t.Fatalf("deleted %v, cleared %v", got, f.cleared)
	}

	f.err = errors.New("broken")
	if _, err := p.AppendRecords(ctx, "yomi.watch.", recs[:1]); err == nil {
		t.Fatal("expected an error")
	}
	p.client = func() (challenger, error) { return nil, errors.New("not registered") }
	if _, err := p.AppendRecords(ctx, "yomi.watch.", recs[:1]); err == nil {
		t.Fatal("expected an error without a client")
	}
}

func TestCertConfig(t *testing.T) {
	f := &fakeChallenger{}
	p := &dnsProvider{client: func() (challenger, error) { return f, nil }}
	for _, staging := range []bool{false, true} {
		cfg, cache, iss := newCertConfig("/cfg", staging, p)
		cache.Stop()
		fs, ok := cfg.Storage.(*certmagic.FileStorage)
		if !ok || fs.Path != "/cfg/certs" {
			t.Fatalf("storage %#v", cfg.Storage)
		}
		want := certmagic.LetsEncryptProductionCA
		if staging {
			want = certmagic.LetsEncryptStagingCA
		}
		if iss.CA != want || !iss.Agreed || !iss.DisableHTTPChallenge || !iss.DisableTLSALPNChallenge {
			t.Fatalf("issuer %+v", iss)
		}
		if sol, ok := iss.DNS01Solver.(*certmagic.DNS01Solver); !ok || sol.DNSProvider != p {
			t.Fatal("dns-01 solver missing")
		}
	}
}

func TestTLSConfigManagesName(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	var managed []string
	s := e.service(Options{Events: &fakeEvents{}})
	var onEvent bool
	s.manage = func(_ context.Context, c *certmagic.Config, names []string) error {
		managed, onEvent = names, c.OnEvent != nil
		return nil
	}
	if _, err := s.TLSConfig(t.Context()); err == nil {
		t.Fatal("TLSConfig before Start: expected an error")
	}
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	tc, err := s.TLSConfig(t.Context())
	if err != nil || tc == nil || tc.GetCertificate == nil {
		t.Fatalf("%v, %v", tc, err)
	}
	if !slices.Equal(managed, []string{"srv1.s.yomi.watch", "*.srv1.s.yomi.watch"}) {
		t.Fatalf("managed names %v", managed)
	}
	if !onEvent {
		t.Fatal("no OnEvent handler for certificate events")
	}
}

type fakeEvents struct {
	mu   sync.Mutex
	list []events.Event
}

func (f *fakeEvents) Add(_ context.Context, e events.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append(f.list, e)
	return nil
}

func testCertPEM(t *testing.T, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "srv1.s.yomi.watch"},
		NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestCertEventsMapped(t *testing.T) {
	notAfter := time.Date(2027, 2, 20, 10, 30, 0, 0, time.UTC)
	stored := map[string][]byte{"certs/srv1.crt": testCertPEM(t, notAfter)}
	load := func(_ context.Context, key string) ([]byte, error) {
		if b, ok := stored[key]; ok {
			return b, nil
		}
		return nil, errors.New("not found")
	}
	f := &fakeEvents{}
	h := certEventHandler(f, load, nil)
	ctx := context.Background()

	for _, name := range []string{"cert_obtaining", "cached_managed_cert", "tls_get_certificate"} {
		if err := h(ctx, name, map[string]any{"identifier": "srv1.s.yomi.watch"}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(f.list) != 0 {
		t.Fatalf("other events wrote %+v", f.list)
	}

	h(ctx, "cert_obtained", map[string]any{"renewal": true, "identifier": "srv1.s.yomi.watch", "certificate_path": "certs/srv1.crt"})
	h(ctx, "cert_obtained", map[string]any{"renewal": false, "identifier": "srv1.s.yomi.watch", "certificate_path": "certs/missing.crt"})
	h(ctx, "cert_failed", map[string]any{"renewal": true, "identifier": "srv1.s.yomi.watch", "error": errors.New("secret details")})
	if len(f.list) != 3 {
		t.Fatalf("events = %+v, want 3", f.list)
	}
	if e := f.list[0]; e.Kind != "certificate_renewed" || e.Data["expiresAt"] != "2027-02-20T10:30:00Z" || len(e.Data) != 1 {
		t.Fatalf("renewed = %+v", e)
	}
	if e := f.list[1]; e.Kind != "certificate_renewed" || len(e.Data) != 0 {
		t.Fatalf("renewed without a readable certificate = %+v, want no expiresAt", e)
	}
	if e := f.list[2]; e.Kind != "certificate_failed" || e.Data["code"] != "certificate_failed" || len(e.Data) != 1 {
		t.Fatalf("failed = %+v", e)
	}

	// The wildcard certificate goes with the hostname's: its events are not
	// written a second time.
	h(ctx, "cert_obtained", map[string]any{"identifier": "*.srv1.s.yomi.watch", "certificate_path": "certs/srv1.crt"})
	h(ctx, "cert_failed", map[string]any{"identifier": "*.srv1.s.yomi.watch"})
	if len(f.list) != 3 {
		t.Fatalf("wildcard events written: %+v", f.list[3:])
	}

	// Retries of a failure are one event, until a certificate comes in.
	h(ctx, "cert_failed", map[string]any{"identifier": "srv1.s.yomi.watch"})
	h(ctx, "cert_failed", map[string]any{"identifier": "srv1.s.yomi.watch"})
	if len(f.list) != 3 {
		t.Fatalf("retried failure written again: %+v", f.list[3:])
	}
	h(ctx, "cert_obtained", map[string]any{"identifier": "srv1.s.yomi.watch", "certificate_path": "certs/srv1.crt"})
	h(ctx, "cert_failed", map[string]any{"identifier": "srv1.s.yomi.watch"})
	if len(f.list) != 5 || f.list[3].Kind != "certificate_renewed" || f.list[4].Kind != "certificate_failed" {
		t.Fatalf("after a new certificate: %+v", f.list[3:])
	}

	// Without an event log the handler does nothing.
	if err := certEventHandler(nil, load, nil)(ctx, "cert_failed", map[string]any{}); err != nil {
		t.Fatal(err)
	}
}

package connect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
)

// testTLSCert makes a self-signed certificate for srv1.yomi.direct.
func testTLSCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "srv1.yomi.direct"},
		DNSNames: []string{"srv1.yomi.direct"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

type reachEnv struct {
	*testEnv
	own, other tls.Certificate
	dialed     []string // networks
	dialErr    error
	serveOther bool
}

// newReachEnv starts a TLS listener for the server's own certificate (or
// another one when serveOther is set) behind Options.Dial.
func newReachEnv(t *testing.T, serveOther bool) (*reachEnv, *Service) {
	t.Helper()
	e := &reachEnv{testEnv: newEnv(t), own: testTLSCert(t), other: testTLSCert(t)}
	served := e.own
	if serveOther {
		served = e.other
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{served}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { c.(*tls.Conn).Handshake(); c.Close() }()
		}
	}()
	e.fake.set(func(f *fakeConnect) {
		f.reach = protocol.ReachabilityResponse{IP: "203.0.113.7", Result: protocol.ReachOK, Fingerprint: fingerprint(e.own.Certificate[0])}
	})
	s := startInternet(t, e.testEnv, Options{
		OwnCertificate: func(host string) []byte {
			if host != "srv1.yomi.direct" {
				return nil
			}
			return e.own.Certificate[0]
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			e.dialed = append(e.dialed, network+" "+addr)
			if e.dialErr != nil {
				return nil, e.dialErr
			}
			if addr != "203.0.113.7:9443" {
				t.Errorf("dialed %s", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
		},
	})
	return e, s
}

func TestReachabilityOK(t *testing.T) {
	e, s := newReachEnv(t, false)
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Reachability{"203.0.113.7", ReachOK, ReachOK}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if len(e.dialed) != 1 || e.dialed[0] != "tcp4 203.0.113.7:9443" {
		t.Fatalf("dialed %v", e.dialed)
	}
	if e.fake.reachPort != 9443 {
		t.Fatalf("Connect asked for port %d", e.fake.reachPort)
	}
}

func TestReachabilityOtherDevice(t *testing.T) {
	e, s := newReachEnv(t, false)
	e.fake.set(func(f *fakeConnect) { f.reach.Fingerprint = fingerprint(e.other.Certificate[0]) })
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil || got.Outside != ReachOtherDevice || got.Loopback != ReachOK {
		t.Fatalf("outside: %+v, %v", got, err)
	}
	e2, s2 := newReachEnv(t, true)
	got, err = s2.CheckReachability(t.Context(), 9443)
	if err != nil || got.Outside != ReachOK || got.Loopback != ReachOtherDevice {
		t.Fatalf("loopback: %+v, %v (%v)", got, err, e2.dialed)
	}
}

func TestReachabilityNoTLS(t *testing.T) {
	e, s := newReachEnv(t, false)
	e.fake.set(func(f *fakeConnect) {
		f.reach = protocol.ReachabilityResponse{IP: "203.0.113.7", Result: protocol.ReachNoTLS}
	})
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil || got.Outside != ReachOtherDevice {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestReachabilityClosedAndTimeout(t *testing.T) {
	e, s := newReachEnv(t, false)
	for in, want := range map[string]string{protocol.ReachRefused: ReachPortClosed, protocol.ReachTimeout: ReachTimeout} {
		e.fake.set(func(f *fakeConnect) { f.reach = protocol.ReachabilityResponse{IP: "203.0.113.7", Result: in} })
		got, err := s.CheckReachability(t.Context(), 9443)
		if err != nil || got.Outside != want {
			t.Fatalf("%s: %+v, %v", in, got, err)
		}
	}
}

func TestReachabilityLoopbackFails(t *testing.T) {
	e, s := newReachEnv(t, false)
	e.dialErr = errors.New("no route")
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil || got != (Reachability{"203.0.113.7", ReachOK, ReachFailed}) {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestReachabilityOldConnect(t *testing.T) {
	e, s := newReachEnv(t, false)
	e.fake.set(func(f *fakeConnect) { f.reachFail, f.reachCode = 404, protocol.CodeNotFound })
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil || got != (Reachability{"", ReachUnsupported, ReachSkipped}) {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestReachabilityNoPublicIP(t *testing.T) {
	e, s := newReachEnv(t, false)
	e.fake.set(func(f *fakeConnect) { f.reachFail, f.reachCode = 400, protocol.CodeNoPublicIP })
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil || got != (Reachability{"", ReachNoPublicIP, ReachSkipped}) {
		t.Fatalf("%+v, %v", got, err)
	}
	if len(e.dialed) != 0 {
		t.Fatalf("dialed %v", e.dialed)
	}
}

func TestReachabilityCertificatePending(t *testing.T) {
	e := newEnv(t)
	s := startInternet(t, e, Options{OwnCertificate: func(string) []byte { return nil }})
	got, err := s.CheckReachability(t.Context(), 9443)
	if err != nil || got != (Reachability{"", ReachCertificatePending, ReachSkipped}) {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestReachabilityErrors(t *testing.T) {
	e, s := newReachEnv(t, false)
	e.fake.set(func(f *fakeConnect) { f.reachFail, f.reachCode = 429, protocol.CodeRateLimited })
	if _, err := s.CheckReachability(t.Context(), 9443); !errors.Is(err, ErrTooMany) {
		t.Fatalf("429: %v", err)
	}
	e.fake.set(func(f *fakeConnect) { f.down = true })
	if _, err := s.CheckReachability(t.Context(), 9443); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("down: %v", err)
	}
	unreg := newEnv(t).service(Options{})
	if _, err := unreg.CheckReachability(t.Context(), 9443); !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("unregistered: %v", err)
	}
}

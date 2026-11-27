package listen

import (
	"errors"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// serve starts an http.Server on a sniffing listener and returns its address.
func serve(t *testing.T, cfg func() *tls.Config) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := Sniff(ln, cfg, 200*time.Millisecond)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			io.WriteString(w, "tls")
			return
		}
		io.WriteString(w, "plain")
	})}
	go srv.Serve(sl)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA: true, BasicConstraintsValid: true, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func tlsClient(pool *x509.CertPool) *http.Client {
	return &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool}, ForceAttemptHTTP2: true,
	}}
}

func get(t *testing.T, c *http.Client, url string) (string, *http.Response) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp
}

func plainGet(t *testing.T, addr string) string {
	t.Helper()
	body, _ := get(t, &http.Client{Timeout: 2 * time.Second}, "http://"+addr+"/")
	return body
}

func TestSniffPlain(t *testing.T) {
	addr := serve(t, func() *tls.Config { return nil })
	if got := plainGet(t, addr); got != "plain" {
		t.Fatalf("body = %q", got)
	}
}

func TestSniffTLS(t *testing.T) {
	cert, pool := testCert(t)
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}}
	addr := serve(t, func() *tls.Config { return cfg })
	body, resp := get(t, tlsClient(pool), "https://"+addr+"/")
	if body != "tls" {
		t.Fatalf("body = %q", body)
	}
	if resp.ProtoMajor != 2 {
		t.Fatalf("proto = %s, want HTTP/2", resp.Proto)
	}
}

func TestSniffTLSWithoutConfig(t *testing.T) {
	_, pool := testCert(t)
	addr := serve(t, func() *tls.Config { return nil })
	if resp, err := tlsClient(pool).Get("https://" + addr + "/"); err == nil {
		resp.Body.Close()
		t.Fatal("TLS without a config should fail")
	}
	if got := plainGet(t, addr); got != "plain" {
		t.Fatalf("body = %q", got)
	}
}

func TestSniffIdleDoesNotBlock(t *testing.T) {
	addr := serve(t, func() *tls.Config { return nil })
	idle, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	start := time.Now()
	if got := plainGet(t, addr); got != "plain" {
		t.Fatalf("body = %q", got)
	}
	// Had the idle conn blocked the accept loop, the request could only have
	// finished after its peek deadline passed.
	if d := time.Since(start); d >= 200*time.Millisecond {
		t.Fatalf("plain request took %v behind an idle conn", d)
	}
	time.Sleep(300 * time.Millisecond)
	idle.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := idle.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("idle conn read = %v, want EOF", err)
	}
}

func TestSniffConfigChanges(t *testing.T) {
	cert, pool := testCert(t)
	var p atomic.Pointer[tls.Config]
	addr := serve(t, func() *tls.Config { return p.Load() })
	c := tlsClient(pool)
	if resp, err := c.Get("https://" + addr + "/"); err == nil {
		resp.Body.Close()
		t.Fatal("TLS should fail while the config is nil")
	}
	p.Store(&tls.Config{Certificates: []tls.Certificate{cert}})
	if body, _ := get(t, c, "https://"+addr+"/"); body != "tls" {
		t.Fatalf("body = %q", body)
	}
}

func TestSniffClose(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := Sniff(ln, func() *tls.Config { return nil }, time.Second)
	done := make(chan error, 1)
	go func() { _, err := sl.Accept(); done <- err }()
	time.Sleep(50 * time.Millisecond)
	sl.Close()
	select {
	case err := <-done:
		if err != net.ErrClosed {
			t.Fatalf("Accept = %v, want net.ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Accept did not return after Close")
	}
}

// flakyListener fails its first Accept with a transient error, then serves conns.
type flakyListener struct {
	net.Listener
	failed bool
}

func (f *flakyListener) Accept() (net.Conn, error) {
	if !f.failed {
		f.failed = true
		return nil, errors.New("accept: too many open files")
	}
	return f.Listener.Accept()
}

func TestSniffAcceptErrorIsTransient(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := Sniff(&flakyListener{Listener: ln}, func() *tls.Config { return nil }, time.Second)
	defer sl.Close()
	if _, err := sl.Accept(); err == nil || errors.Is(err, net.ErrClosed) {
		t.Fatalf("first Accept = %v, want the transient error", err)
	}
	go func() {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err == nil {
			c.Write([]byte("GET"))
			time.Sleep(200 * time.Millisecond)
			c.Close()
		}
	}()
	c, err := sl.Accept()
	if err != nil {
		t.Fatalf("second Accept = %v, want a conn", err)
	}
	c.Close()
}

func TestSniffInnerCloseIsSticky(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := Sniff(ln, func() *tls.Config { return nil }, time.Second)
	ln.Close()
	for i := 0; i < 2; i++ {
		if _, err := sl.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept %d = %v, want net.ErrClosed", i, err)
		}
	}
}

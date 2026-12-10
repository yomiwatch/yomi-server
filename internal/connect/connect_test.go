package connect

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/db"
)

// fakeConnect mimics the Yomi Connect routes the server uses.
type fakeConnect struct {
	t  *testing.T
	mu sync.Mutex

	down      bool
	pub       ed25519.PublicKey
	registers int
	addresses []protocol.AddressRequest
	configs   int
	tmdbKey   string
	claims    []string
	taken     map[string]bool // public keys (base64url) Connect already has: 409
	rejected  int             // signed requests refused with invalid_signature
	hold      chan struct{}   // when set, requests wait until it is closed
	publicIP  string          // answered as PublicIP when internet access is asked for
	publicChk string          // answered as PublicCheck; not "" or "ok": no PublicIP
	noPublic  bool            // internet access asked for: 400 no_public_ip
	legacy    bool            // an older Connect: 204 without a body
	addrFail  int             // when set: address updates fail with that status (and addrCode)
	addrCode  string
	reach     protocol.ReachabilityResponse // answered to POST .../reachability
	reachFail int                           // when set: that status (with reachCode) instead
	reachCode string
	reachPort int    // port of the last reachability request
	tooOld    bool   // signed requests: 426 server_too_old
	level     string // X-Yomi-Api-Level of the last signed request
}

func (f *fakeConnect) fail(w http.ResponseWriter, status int, code, msg string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(protocol.ErrorResponse{Message: msg, Code: code})
}

func (f *fakeConnect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	hold := f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		f.fail(w, http.StatusServiceUnavailable, protocol.CodeInternal, "maintenance")
		return
	}
	body, _ := io.ReadAll(r.Body)
	if r.Method == http.MethodPost && r.URL.Path == "/v1/servers" {
		var req protocol.RegisterRequest
		json.Unmarshal(body, &req)
		pub, err := base64.RawURLEncoding.DecodeString(req.PublicKey)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			f.fail(w, 400, protocol.CodeInvalidPublicKey, "invalid key")
			return
		}
		if f.taken[req.PublicKey] {
			f.fail(w, 409, protocol.CodePublicKeyTaken, "public key already registered")
			return
		}
		f.pub = pub
		f.registers++
		json.NewEncoder(w).Encode(protocol.RegisterResponse{ID: "srv1", Hostname: "srv1.yomi.direct"})
		return
	}
	f.level = r.Header.Get(protocol.HeaderAPILevel)
	if f.tooOld {
		f.fail(w, http.StatusUpgradeRequired, protocol.CodeServerTooOld, "update Yomi")
		return
	}
	auth, err := protocol.ParseAuth(r.Header.Get("Authorization"))
	if err != nil || auth.ID != "srv1" || f.pub == nil {
		f.rejected++
		f.fail(w, 401, protocol.CodeInvalidSignature, "unauthorised")
		return
	}
	if err := protocol.VerifyRequest(f.pub, auth, r.Method, r.URL.Path, body, time.Now()); err != nil {
		f.rejected++
		f.fail(w, 401, protocol.CodeInvalidSignature, err.Error())
		return
	}
	switch {
	case r.Method == http.MethodPut && r.URL.Path == "/v1/servers/srv1/address":
		var req protocol.AddressRequest
		json.Unmarshal(body, &req)
		f.addresses = append(f.addresses, req)
		if f.addrFail != 0 {
			f.fail(w, f.addrFail, f.addrCode, "address update failed")
			return
		}
		if f.legacy || req.CustomURL != "" {
			w.WriteHeader(204)
			return
		}
		if req.PublicPort > 0 && f.noPublic {
			f.fail(w, 400, protocol.CodeNoPublicIP, "the request did not come from a public IPv4 address")
			return
		}
		res := protocol.AddressResponse{Hostname: "srv1.yomi.direct", LANHostname: "lan.srv1.yomi.direct"}
		if req.PublicPort > 0 {
			res.PublicIP, res.PublicCheck = f.publicIP, f.publicChk
			if f.publicChk != "" && f.publicChk != protocol.PublicCheckOK {
				res.PublicIP = ""
			}
		}
		json.NewEncoder(w).Encode(res)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/servers/srv1/reachability":
		var req protocol.ReachabilityRequest
		json.Unmarshal(body, &req)
		f.reachPort = req.Port
		if f.reachFail != 0 {
			f.fail(w, f.reachFail, f.reachCode, "reachability failed")
			return
		}
		json.NewEncoder(w).Encode(f.reach)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/config":
		f.configs++
		json.NewEncoder(w).Encode(protocol.ConfigResponse{TMDBKey: f.tmdbKey})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/pair/claim":
		var req protocol.ClaimRequest
		json.Unmarshal(body, &req)
		if len(f.addresses) == 0 {
			f.fail(w, 412, protocol.CodeNoAddress, "set an address first")
			return
		}
		switch req.Code {
		case "WXY234":
			// No body, as an older TV app or Connect answers: the code is not bound.
		case "ABC234", "BND234":
			// A code the TV bound to a secret.
			f.claims = append(f.claims, req.Code)
			json.NewEncoder(w).Encode(protocol.ClaimResponse{SecretHash: boundHash})
			return
		case "BAD234":
			json.NewEncoder(w).Encode(protocol.ClaimResponse{SecretHash: "not a hash"})
			return
		case "EXP234":
			f.fail(w, 410, protocol.CodePairingCodeExpired, "pairing code expired")
			return
		case "USE234":
			f.fail(w, 409, protocol.CodePairingCodeClaimed, "pairing code already claimed")
			return
		case "RTE234":
			f.fail(w, 429, protocol.CodeRateLimited, "too many requests")
			return
		case "MSG234":
			// Mapping goes by code, not by status or message.
			f.fail(w, 400, protocol.CodePairingCodeClaimed, "pairing code unknown")
			return
		case "NCA234", "NCB234", "NCC234", "NCD234", "NCE234":
			// An older Connect: error body without a code.
			st := map[string]int{"NCA234": 404, "NCB234": 410, "NCC234": 409, "NCD234": 412, "NCE234": 429}[req.Code]
			f.fail(w, st, "", "old error")
			return
		case "SGN234":
			f.fail(w, 401, protocol.CodeInvalidSignature, "invalid signature")
			return
		default:
			f.fail(w, 404, protocol.CodePairingCodeUnknown, "unknown code")
			return
		}
		f.claims = append(f.claims, req.Code)
		w.WriteHeader(204)
	default:
		f.fail(w, 404, protocol.CodeNotFound, "not found")
	}
}

func (f *fakeConnect) snapshot() fakeConnect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeConnect{registers: f.registers, addresses: append([]protocol.AddressRequest(nil), f.addresses...), configs: f.configs, claims: append([]string(nil), f.claims...), rejected: f.rejected}
}

func (f *fakeConnect) set(fn func(f *fakeConnect)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

type testEnv struct {
	fake *fakeConnect
	srv  *httptest.Server
	db   *sql.DB
	auth *auth.Service
	cfg  config.Config
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	f := &fakeConnect{t: t, tmdbKey: "tmdb-from-connect", publicIP: "203.0.113.7"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return &testEnv{
		fake: f, srv: srv, db: d, auth: auth.New(d, nil),
		cfg: config.Config{ConfigDir: t.TempDir(), Port: 8443, ConnectURL: srv.URL},
	}
}

func (e *testEnv) service(opts Options) *Service {
	if opts.RetryMin == 0 {
		opts.RetryMin = 5 * time.Millisecond
	}
	return NewService(e.cfg, e.db, e.auth, opts)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartRegistersAndSetsAddress(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "192.168.1.50"
	s := e.service(Options{DetectLANIP: func() (string, error) { t.Error("detection not expected"); return "", nil }})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := e.fake.snapshot()
	if got.registers != 1 {
		t.Fatalf("registrations %d", got.registers)
	}
	if len(got.addresses) != 1 || got.addresses[0] != (protocol.AddressRequest{LANIP: "192.168.1.50", Port: 8443}) {
		t.Fatalf("addresses %+v", got.addresses)
	}
	if s.ID() != "srv1" || s.Hostname() != "srv1.yomi.direct" {
		t.Fatalf("id %q hostname %q", s.ID(), s.Hostname())
	}
	if s.TMDBKey() != "tmdb-from-connect" {
		t.Fatalf("tmdb key %q", s.TMDBKey())
	}
	var v string
	if err := e.db.QueryRow(`SELECT value FROM settings WHERE key = 'connect_tmdb_key'`).Scan(&v); err != nil || v != "tmdb-from-connect" {
		t.Fatalf("stored key %q, %v", v, err)
	}
	if _, id, err := LoadOrCreateIdentity(e.cfg.ConfigDir); err != nil || id != "srv1" {
		t.Fatalf("id not stored: %q, %v", id, err)
	}

	// Restart: no new registration, but the address again.
	s2 := e.service(Options{})
	if err := s2.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.fake.snapshot(); got.registers != 1 || len(got.addresses) != 2 {
		t.Fatalf("after restart: registrations %d addresses %d", got.registers, len(got.addresses))
	}
}

func TestStartCustomURL(t *testing.T) {
	e := newEnv(t)
	e.cfg.CustomURL = "https://tv.example.com"
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := e.fake.snapshot()
	if len(got.addresses) != 1 || got.addresses[0] != (protocol.AddressRequest{CustomURL: "https://tv.example.com"}) {
		t.Fatalf("addresses %+v", got.addresses)
	}
	tc, err := s.TLSConfig(t.Context())
	if err != nil || tc != nil {
		t.Fatalf("TLSConfig with custom URL: %v, %v; want nil", tc, err)
	}
}

func TestAddressOnlyOnChange(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	ip := "192.168.1.10"
	detect := func() (string, error) { mu.Lock(); defer mu.Unlock(); return ip, nil }
	s := e.service(Options{DetectLANIP: detect, AddressInterval: 10 * time.Millisecond})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond) // a few ticks without a change
	if n := len(e.fake.snapshot().addresses); n != 1 {
		t.Fatalf("%d address updates without a change", n)
	}
	mu.Lock()
	ip = "192.168.1.11"
	mu.Unlock()
	waitFor(t, "new address", func() bool {
		a := e.fake.snapshot().addresses
		return len(a) == 2 && a[1].LANIP == "192.168.1.11"
	})
	time.Sleep(50 * time.Millisecond)
	if n := len(e.fake.snapshot().addresses); n != 2 {
		t.Fatalf("%d address updates, want 2", n)
	}
}

func TestTMDBRefresh(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{ConfigInterval: 10 * time.Millisecond})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.tmdbKey = "new" })
	waitFor(t, "new tmdb key", func() bool { return s.TMDBKey() == "new" })

	// An empty key never replaces a working one (also not the stored one).
	before := e.fake.snapshot().configs
	e.fake.set(func(f *fakeConnect) { f.tmdbKey = "" })
	waitFor(t, "two more config fetches", func() bool { return e.fake.snapshot().configs >= before+2 })
	if s.TMDBKey() != "new" {
		t.Fatalf("key after an empty one: %q", s.TMDBKey())
	}
	var stored string
	e.db.QueryRow(`SELECT value FROM settings WHERE key = 'connect_tmdb_key'`).Scan(&stored)
	if stored != "new" {
		t.Fatalf("stored key after an empty one: %q", stored)
	}
}

func TestStartConnectUnreachable(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('connect_tmdb_key', 'old')`); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.down = true })
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatalf("a network error must not be fatal: %v", err)
	}
	if s.TMDBKey() != "old" {
		t.Fatalf("stored key %q", s.TMDBKey())
	}
	e.fake.set(func(f *fakeConnect) { f.down = false })
	waitFor(t, "registration after recovery", func() bool {
		g := e.fake.snapshot()
		return g.registers == 1 && len(g.addresses) == 1 && s.TMDBKey() == "tmdb-from-connect"
	})
}

func TestTMDBDespiteAddressError(t *testing.T) {
	e := newEnv(t)
	s := e.service(Options{DetectLANIP: func() (string, error) { return "", errors.New("set YOMI_ADVERTISE_IP") }})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.TMDBKey() != "tmdb-from-connect" {
		t.Fatalf("tmdb key %q", s.TMDBKey())
	}
	if n := len(e.fake.snapshot().addresses); n != 0 {
		t.Fatalf("%d addresses", n)
	}
}

func TestStartUnreadableIdentity(t *testing.T) {
	e := newEnv(t)
	e.cfg.ConfigDir = "/dev/null/does-not-exist"
	if err := e.service(Options{}).Start(t.Context()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestClaim(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{})
	if err := s.Claim(t.Context(), "abc 234", auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("before Start: %v", err)
	}
	// Refuse the address so Connect returns 412.
	e.fake.set(func(f *fakeConnect) { f.down = true })
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.down = false })
	waitFor(t, "registration", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	e.fake.set(func(f *fakeConnect) { f.addresses = nil })
	if err := s.Claim(t.Context(), "abc 234", auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, ErrNoAddress) {
		t.Fatalf("412: %v", err)
	}
	e.fake.set(func(f *fakeConnect) { f.addresses = []protocol.AddressRequest{{LANIP: "10.0.0.2", Port: 8443}} })
	if err := s.Claim(t.Context(), "ZZZ999", auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, ErrCodeUnknown) {
		t.Fatalf("404: %v", err)
	}
	if err := s.Claim(t.Context(), "!!", auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, ErrCodeUnknown) {
		t.Fatalf("invalid code: %v", err)
	}
	for code, want := range map[string]error{
		"EXP234": ErrCodeExpired,
		"USE234": ErrCodeUsed,
		"RTE234": ErrTooMany,
		"MSG234": ErrCodeUsed,
		"SGN234": ErrUnavailable,
		// Without a code (older Connect) the HTTP status decides.
		"NCA234": ErrCodeUnknown,
		"NCB234": ErrCodeExpired,
		"NCC234": ErrCodeUsed,
		"NCD234": ErrNoAddress,
		"NCE234": ErrTooMany,
	} {
		if err := s.Claim(t.Context(), code, auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", code, err, want)
		}
	}
	// The claim is recorded for the household chosen by the administrator.
	if _, err := e.db.Exec(`INSERT INTO households(id, name, created_at) VALUES(2, 'Grandparents', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Claim(t.Context(), "abc 234", auth.PairingTarget{HouseholdID: 2}); err != nil {
		t.Fatal(err)
	}
	if c := e.fake.snapshot().claims; len(c) != 1 || c[0] != "ABC234" {
		t.Fatalf("claims %v", c)
	}
	var src string
	var approved, household int
	if err := e.db.QueryRow(`SELECT source, approved, household_id FROM pairing_codes WHERE code = 'ABC234'`).Scan(&src, &approved, &household); err != nil || src != "connect" || approved != 1 || household != 2 {
		t.Fatalf("pairing code %q %d household %d %v", src, approved, household, err)
	}
}

// boundHash is the secret hash the fake Connect returns for BND234.
var boundHash = auth.SecretHash("tv-secret")

func TestClaimStoresTheTVsSecretHash(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "registration", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	if err := s.Claim(t.Context(), "BND234", auth.PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	var hash sql.NullString
	if err := e.db.QueryRow(`SELECT secret_hash FROM pairing_codes WHERE code = 'BND234'`).Scan(&hash); err != nil || hash.String != boundHash {
		t.Fatalf("secret_hash %v %v, want %q", hash, err, boundHash)
	}
	// A code without a secret (an older TV app or Connect) is refused: the
	// one redeeming it would not have to prove it is the TV.
	if err := s.Claim(t.Context(), "WXY234", auth.PairingTarget{HouseholdID: 1}); !errors.Is(err, ErrTVTooOld) {
		t.Fatalf("unbound code: %v, want ErrTVTooOld", err)
	}
	var unbound int
	e.db.QueryRow(`SELECT COUNT(*) FROM pairing_codes WHERE code = 'WXY234'`).Scan(&unbound)
	if unbound != 0 {
		t.Fatal("WXY234 was recorded")
	}
	// A malformed hash is not stored as an unbound code.
	if err := s.Claim(t.Context(), "BAD234", auth.PairingTarget{HouseholdID: 1}); err == nil {
		t.Fatal("a malformed secret hash was accepted")
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM pairing_codes WHERE code = 'BAD234'`).Scan(&n)
	if n != 0 {
		t.Fatal("BAD234 was recorded")
	}
}

func TestConnectStatus(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "192.168.1.50"
	s := e.service(Options{})
	if st := s.Status(); st.Registered || st.Address != "" || st.CertificateExpiresAt != nil {
		t.Fatalf("before Start: %+v", st)
	}
	s.manage = func(context.Context, *certmagic.Config, []string) error { return nil }
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TLSConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if !st.Registered || st.Address != "192.168.1.50:8443" || st.CertificateExpiresAt != nil || st.LastError != "" {
		t.Fatalf("registered, no certificate yet: %+v", st)
	}

	// A certificate in certmagic's cache for the server's name gives its expiry.
	notAfter := time.Now().Add(40 * 24 * time.Hour).Truncate(time.Second)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"srv1.yomi.direct"},
		NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.certCfg.CacheUnmanagedTLSCertificate(t.Context(), tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil); err != nil {
		t.Fatal(err)
	}
	st = s.Status()
	if st.CertificateExpiresAt == nil || !st.CertificateExpiresAt.Equal(notAfter) {
		t.Fatalf("certificate expiry %v, want %v", st.CertificateExpiresAt, notAfter)
	}

	// A failure gives a code (and Yomi Connect's own code), never text.
	e.fake.set(func(f *fakeConnect) { f.down = true })
	if err := s.refreshConfig(t.Context()); err == nil {
		t.Fatal("expected an error")
	}
	if st := s.Status(); st.LastError != ErrCodeConfig || st.LastErrorDetail != protocol.CodeInternal {
		t.Fatalf("after a failure: %q / %q", st.LastError, st.LastErrorDetail)
	}
	// A success of another kind does not clear it; one of the same kind does.
	s.track(kindAddress, "", nil)
	if st := s.Status(); st.LastError != ErrCodeConfig {
		t.Fatalf("cleared by another kind: %q", st.LastError)
	}
	e.fake.set(func(f *fakeConnect) { f.down = false })
	if err := s.refreshConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.LastError != "" || st.LastErrorDetail != "" {
		t.Fatalf("after a success: %q / %q", st.LastError, st.LastErrorDetail)
	}
	// A full sync clears any error.
	e.fake.set(func(f *fakeConnect) { f.down = true })
	s.refreshConfig(t.Context())
	e.fake.set(func(f *fakeConnect) { f.down = false })
	if err := s.sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.LastError != "" {
		t.Fatalf("after a sync: %q", st.LastError)
	}
}

func TestConnectStatusRegisterFailure(t *testing.T) {
	e := newEnv(t)
	e.fake.set(func(f *fakeConnect) { f.down = true })
	s := e.service(Options{RetryMin: time.Hour})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Registered || st.LastError != ErrCodeRegister || st.LastErrorDetail != protocol.CodeInternal {
		t.Fatalf("status %+v", st)
	}
	e.fake.set(func(f *fakeConnect) { f.down = false })
	if err := s.ensureRegistered(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); !st.Registered || st.LastError != "" {
		t.Fatalf("after registering: %+v", st)
	}
}

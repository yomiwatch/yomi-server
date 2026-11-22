package connect

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flowan/yomi-connect/protocol"
	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/config"
	"github.com/flowan/yomi-server/internal/db"
)

// fakeConnect bootst de routes van Yomi Connect na die de server gebruikt.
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
}

func (f *fakeConnect) fail(w http.ResponseWriter, status int, msg string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(protocol.ErrorResponse{Fout: msg})
}

func (f *fakeConnect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		f.fail(w, http.StatusServiceUnavailable, "onderhoud")
		return
	}
	body, _ := io.ReadAll(r.Body)
	if r.Method == http.MethodPost && r.URL.Path == "/v1/servers" {
		var req protocol.RegisterRequest
		json.Unmarshal(body, &req)
		pub, err := base64.RawURLEncoding.DecodeString(req.PublicKey)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			f.fail(w, 400, "ongeldige sleutel")
			return
		}
		f.pub = pub
		f.registers++
		json.NewEncoder(w).Encode(protocol.RegisterResponse{ID: "srv1", Hostname: "srv1.s.yomi.watch"})
		return
	}
	id, ts, sig, err := protocol.ParseAuth(r.Header.Get("Authorization"))
	if err != nil || id != "srv1" || f.pub == nil {
		f.fail(w, 401, "niet geautoriseerd")
		return
	}
	if err := protocol.VerifyRequest(f.pub, r.Method, r.URL.Path, ts, body, sig, time.Now()); err != nil {
		f.fail(w, 401, err.Error())
		return
	}
	switch {
	case r.Method == http.MethodPut && r.URL.Path == "/v1/servers/srv1/address":
		var req protocol.AddressRequest
		json.Unmarshal(body, &req)
		f.addresses = append(f.addresses, req)
		w.WriteHeader(204)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/config":
		f.configs++
		json.NewEncoder(w).Encode(protocol.ConfigResponse{TMDBKey: f.tmdbKey})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/pair/claim":
		var req protocol.ClaimRequest
		json.Unmarshal(body, &req)
		if len(f.addresses) == 0 {
			f.fail(w, 412, "eerst een adres instellen")
			return
		}
		if req.Code != "ABC234" {
			f.fail(w, 404, "onbekende code")
			return
		}
		f.claims = append(f.claims, req.Code)
		w.WriteHeader(204)
	default:
		f.fail(w, 404, "niet gevonden")
	}
}

func (f *fakeConnect) snapshot() fakeConnect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeConnect{registers: f.registers, addresses: append([]protocol.AddressRequest(nil), f.addresses...), configs: f.configs, claims: append([]string(nil), f.claims...)}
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
	f := &fakeConnect{t: t, tmdbKey: "tmdb-van-connect"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return &testEnv{
		fake: f, srv: srv, db: d, auth: auth.New(d, nil),
		cfg: config.Config{ConfigDir: t.TempDir(), HTTPSPort: 8443, HTTPPort: 8096, ConnectURL: srv.URL},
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
			t.Fatalf("time-out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartRegistreertEnZetAdres(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "192.168.1.50"
	s := e.service(Options{DetectLANIP: func() (string, error) { t.Error("detectie niet verwacht"); return "", nil }})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := e.fake.snapshot()
	if got.registers != 1 {
		t.Fatalf("registraties %d", got.registers)
	}
	if len(got.addresses) != 1 || got.addresses[0] != (protocol.AddressRequest{LANIP: "192.168.1.50", Port: 8443}) {
		t.Fatalf("adressen %+v", got.addresses)
	}
	if s.ID() != "srv1" || s.Hostname() != "srv1.s.yomi.watch" {
		t.Fatalf("id %q hostnaam %q", s.ID(), s.Hostname())
	}
	if s.TMDBKey() != "tmdb-van-connect" {
		t.Fatalf("tmdb-sleutel %q", s.TMDBKey())
	}
	var v string
	if err := e.db.QueryRow(`SELECT value FROM settings WHERE key = 'connect_tmdb_key'`).Scan(&v); err != nil || v != "tmdb-van-connect" {
		t.Fatalf("opgeslagen sleutel %q, %v", v, err)
	}
	if _, id, err := LoadOrCreateIdentity(e.cfg.ConfigDir); err != nil || id != "srv1" {
		t.Fatalf("id niet bewaard: %q, %v", id, err)
	}

	// Herstart: geen nieuwe registratie, wel opnieuw het adres.
	s2 := e.service(Options{})
	if err := s2.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.fake.snapshot(); got.registers != 1 || len(got.addresses) != 2 {
		t.Fatalf("na herstart: registraties %d adressen %d", got.registers, len(got.addresses))
	}
}

func TestStartEigenURL(t *testing.T) {
	e := newEnv(t)
	e.cfg.CustomURL = "https://tv.example.com"
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := e.fake.snapshot()
	if len(got.addresses) != 1 || got.addresses[0] != (protocol.AddressRequest{CustomURL: "https://tv.example.com"}) {
		t.Fatalf("adressen %+v", got.addresses)
	}
	tc, err := s.TLSConfig(t.Context())
	if err != nil || tc != nil {
		t.Fatalf("TLSConfig bij eigen URL: %v, %v; verwacht nil", tc, err)
	}
}

func TestAdresAlleenBijWijziging(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	ip := "192.168.1.10"
	detect := func() (string, error) { mu.Lock(); defer mu.Unlock(); return ip, nil }
	s := e.service(Options{DetectLANIP: detect, AddressInterval: 10 * time.Millisecond})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond) // enkele tikken zonder wijziging
	if n := len(e.fake.snapshot().addresses); n != 1 {
		t.Fatalf("%d adres-updates zonder wijziging", n)
	}
	mu.Lock()
	ip = "192.168.1.11"
	mu.Unlock()
	waitFor(t, "nieuw adres", func() bool {
		a := e.fake.snapshot().addresses
		return len(a) == 2 && a[1].LANIP == "192.168.1.11"
	})
	time.Sleep(50 * time.Millisecond)
	if n := len(e.fake.snapshot().addresses); n != 2 {
		t.Fatalf("%d adres-updates, verwacht 2", n)
	}
}

func TestTMDBVerversen(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{ConfigInterval: 10 * time.Millisecond})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.tmdbKey = "nieuw" })
	waitFor(t, "nieuwe tmdb-sleutel", func() bool { return s.TMDBKey() == "nieuw" })
}

func TestStartConnectOnbereikbaar(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('connect_tmdb_key', 'oud')`); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.down = true })
	s := e.service(Options{})
	if err := s.Start(t.Context()); err != nil {
		t.Fatalf("netwerkfout mag niet fataal zijn: %v", err)
	}
	if s.TMDBKey() != "oud" {
		t.Fatalf("bewaarde sleutel %q", s.TMDBKey())
	}
	e.fake.set(func(f *fakeConnect) { f.down = false })
	waitFor(t, "registratie na herstel", func() bool {
		g := e.fake.snapshot()
		return g.registers == 1 && len(g.addresses) == 1 && s.TMDBKey() == "tmdb-van-connect"
	})
}

func TestTMDBOndanksAdresFout(t *testing.T) {
	e := newEnv(t)
	s := e.service(Options{DetectLANIP: func() (string, error) { return "", errors.New("stel YOMI_ADVERTISE_IP in") }})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.TMDBKey() != "tmdb-van-connect" {
		t.Fatalf("tmdb-sleutel %q", s.TMDBKey())
	}
	if n := len(e.fake.snapshot().addresses); n != 0 {
		t.Fatalf("%d adressen", n)
	}
}

func TestStartOnleesbareIdentiteit(t *testing.T) {
	e := newEnv(t)
	e.cfg.ConfigDir = "/dev/null/bestaat-niet"
	if err := e.service(Options{}).Start(t.Context()); err == nil {
		t.Fatal("verwachtte fout")
	}
}

func TestClaim(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{})
	if err := s.Claim(t.Context(), "abc 234"); !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("vóór Start: %v", err)
	}
	// Adres weigeren zodat Connect 412 geeft.
	e.fake.set(func(f *fakeConnect) { f.down = true })
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.down = false })
	waitFor(t, "registratie", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	e.fake.set(func(f *fakeConnect) { f.addresses = nil })
	if err := s.Claim(t.Context(), "abc 234"); !errors.Is(err, ErrNoAddress) || !strings.Contains(err.Error(), "nog geen adres") {
		t.Fatalf("412: %v", err)
	}
	e.fake.set(func(f *fakeConnect) { f.addresses = []protocol.AddressRequest{{LANIP: "10.0.0.2", Port: 8443}} })
	if err := s.Claim(t.Context(), "ZZZ999"); !errors.Is(err, ErrCodeUnknown) || err.Error() != "code onbekend of verlopen" {
		t.Fatalf("404: %v", err)
	}
	if err := s.Claim(t.Context(), "!!"); !errors.Is(err, ErrCodeUnknown) {
		t.Fatalf("ongeldige code: %v", err)
	}
	if err := s.Claim(t.Context(), "abc 234"); err != nil {
		t.Fatal(err)
	}
	if c := e.fake.snapshot().claims; len(c) != 1 || c[0] != "ABC234" {
		t.Fatalf("claims %v", c)
	}
	var src string
	var approved int
	if err := e.db.QueryRow(`SELECT source, approved FROM pairing_codes WHERE code = 'ABC234'`).Scan(&src, &approved); err != nil || src != "connect" || approved != 1 {
		t.Fatalf("koppelcode %q %d %v", src, approved, err)
	}
}

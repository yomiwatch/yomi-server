package connect

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/yomiwatch/yomi-connect-sdk-go/client"
	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/compat"
	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/events"
)

// Zone is the DNS zone under which Yomi Connect publishes servers.
const Zone = "yomi.direct"

const (
	tmdbSetting    = "connect_tmdb_key"
	claimTTL       = 10 * time.Minute
	startupTimeout = 15 * time.Second
)

// Errors from Claim. The HTTP layer maps each to its own error code.
var (
	ErrNotRegistered = errors.New("server is not registered with Yomi Connect yet")
	ErrNoAddress     = errors.New("server has no address at Yomi Connect yet")
	ErrCodeUnknown   = errors.New("pairing code unknown")
	ErrCodeExpired   = errors.New("pairing code expired")
	ErrCodeUsed      = errors.New("pairing code already used")
	ErrTooMany       = errors.New("too many attempts, try again later")
	ErrUnavailable   = errors.New("Yomi Connect is unreachable")
	// ErrTVTooOld: the code is not bound to a TV secret (an older TV app).
	// Such a code is refused: whoever redeems it, Connect included, would
	// not have to prove it is the TV that asked for it.
	ErrTVTooOld = errors.New("the TV app is too old to pair safely; update it")
)

// Options make the Service testable; zero values give the default.
type Options struct {
	BaseURL         string                 // default cfg.ConnectURL
	Now             func() time.Time       // default time.Now
	DetectLANIP     func() (string, error) // default DetectLANIP
	AddressInterval time.Duration          // default 5 min
	ConfigInterval  time.Duration          // default 24 h
	RetryMin        time.Duration          // default 5 s
	RetryMax        time.Duration          // default 10 min
	// CertPollInterval: in VPS mode, how often to look whether the
	// certificate arrived while the address waits for it (default 2 s).
	CertPollInterval time.Duration
	Logger           *slog.Logger // default slog.Default()
	// VPS: the server has a public address (see DetectHosting). It hands
	// Connect a public-only address (no LAN address) on its own port, and
	// internet access is always on.
	VPS bool
	// Dial opens the connection of the NAT-loopback check (default: a
	// net.Dialer with a 5 s timeout).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// OwnCertificate returns the leaf certificate (DER) of the cached
	// certificate for host, or nil (default: read from the certificate cache).
	OwnCertificate func(host string) []byte
	// Events receives certificate_renewed and certificate_failed (nil: none).
	Events interface {
		Add(context.Context, events.Event) error
	}
}

// Service keeps the server registered with Yomi Connect.
type Service struct {
	cfg  config.Config
	db   *sql.DB
	auth *auth.Service
	opt  Options
	log  *slog.Logger
	now  func() time.Time

	// manage starts certificate management (replaceable in tests).
	manage func(context.Context, *certmagic.Config, []string) error

	wg sync.WaitGroup // background work of Start / StartBackground

	mu       sync.RWMutex
	started  bool
	priv     ed25519.PrivateKey
	id       string
	cl       *client.Client // nil while not registered
	tmdbKey  string
	lastAddr string // last address set successfully (<ip>:<port> or the custom URL)
	// lastKey identifies the last request set successfully: lastAddr, plus
	// +public:<port> with internet access.
	lastKey string
	cfgOK   bool // TMDB key fetched at least once
	// addressSet: an address was set at Connect for id (see identityJSON).
	addressSet bool
	// certWait: in VPS mode the address is held back until the certificate
	// is cached (see updateAddress); run sends it as soon as it is.
	certWait bool
	// rejected counts signed calls in a row that Connect refused with
	// invalid_signature; see noteSigned.
	rejected int
	lastErr  *connectError // last failed call to Yomi Connect; nil after a success

	// Internet access (see internet.go).
	internetPort int    // stored external port; 0 = off
	active       bool   // Connect points the hostname at publicIP
	publicIP     string // as Connect last reported it
	lanSupported bool   // Connect gave a LAN name on the last address update
	internetErr  string // Connect's code for the last failed public update
	publicCheck  string // Connect's check of the public address on the last update

	// addrMu serialises address updates, so an older request (an earlier
	// internet port) never reaches Connect after a newer one.
	addrMu sync.Mutex

	acmeMu      sync.Mutex
	certCfg     *certmagic.Config
	certCache   *certmagic.Cache
	acmeCtx     context.Context
	acmeStarted bool
}

// NewService creates a Service; call Start to begin.
func NewService(cfg config.Config, db *sql.DB, a *auth.Service, opt Options) *Service {
	if opt.BaseURL == "" {
		opt.BaseURL = cfg.ConnectURL
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.DetectLANIP == nil {
		opt.DetectLANIP = DetectLANIP
	}
	if opt.AddressInterval <= 0 {
		opt.AddressInterval = 5 * time.Minute
	}
	if opt.ConfigInterval <= 0 {
		opt.ConfigInterval = 24 * time.Hour
	}
	if opt.RetryMin <= 0 {
		opt.RetryMin = 5 * time.Second
	}
	if opt.RetryMax <= 0 {
		opt.RetryMax = 10 * time.Minute
	}
	if opt.CertPollInterval <= 0 {
		opt.CertPollInterval = 2 * time.Second
	}
	if opt.RetryMax < opt.RetryMin {
		opt.RetryMax = opt.RetryMin
	}
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	return &Service{
		cfg: cfg, db: db, auth: a, opt: opt,
		log: opt.Logger.With("component", "yomi-connect"), now: opt.Now,
		manage: manageAsync,
	}
}

// Start loads the identity, registers if needed, sets the address and
// fetches the TMDB key. Network errors are not fatal: they are logged and
// retried in the background. After that a background loop refreshes the
// TMDB key every 24 h and checks every 5 min whether the LAN address has
// changed. Only local problems (identity, database) return an error. The
// loop stops when ctx is cancelled.
func (s *Service) Start(ctx context.Context) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	err := s.firstSync(ctx)
	s.wg.Go(func() { s.run(ctx, err == nil) })
	return nil
}

// StartBackground is Start without waiting for Yomi Connect: only the
// local part (identity, stored TMDB key) happens before it returns; the
// first sync and the loop run in the background. TLSConfig can be called
// right after it. Wait waits for the background work once ctx is done.
func (s *Service) StartBackground(ctx context.Context) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	s.wg.Go(func() {
		err := s.firstSync(ctx)
		s.run(ctx, err == nil)
	})
	return nil
}

// Wait waits until the background work of Start or StartBackground (and
// the certificate cache of TLSConfig) has stopped, after its ctx was
// cancelled.
func (s *Service) Wait() { s.wg.Wait() }

// begin loads the identity and the stored TMDB key and marks the service
// as started.
func (s *Service) begin(ctx context.Context) error {
	priv, id, err := LoadOrCreateIdentity(s.cfg.ConfigDir)
	if err != nil {
		return err
	}
	ident, err := readIdentity(s.cfg.ConfigDir)
	if err != nil {
		return err
	}
	var key string
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, tmdbSetting).Scan(&key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read stored TMDB key: %w", err)
	}
	port, err := s.readInternetPort(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("yomi connect: Start was already called")
	}
	s.started, s.priv, s.tmdbKey, s.addressSet = true, priv, key, ident.addressSet
	s.internetPort = port
	if id != "" {
		s.setClientLocked(id)
	}
	return nil
}

// firstSync is the first sync, limited to startupTimeout.
func (s *Service) firstSync(ctx context.Context) error {
	sctx, cancel := context.WithTimeout(ctx, startupTimeout)
	err := s.sync(sctx)
	cancel()
	if err != nil && ctx.Err() == nil {
		s.log.Warn("Yomi Connect not reached; retrying in the background", "err", err)
	}
	return err
}

// ID returns the server id ("" while not registered).
func (s *Service) ID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.id
}

// Hostname returns <id>.yomi.direct ("" while not registered).
func (s *Service) Hostname() string {
	id := s.ID()
	if id == "" {
		return ""
	}
	return id + "." + Zone
}

// ConnectStatus is the state of Yomi Connect for the admin overview.
type ConnectStatus struct {
	Registered bool
	// Address is the address last set at Yomi Connect: <ip>:<port>, or the
	// custom URL ("" while none was set).
	Address string
	// CertificateExpiresAt is the expiry of the certificate for the
	// server's name in certmagic's cache; nil when there is none (yet), and
	// always with a custom URL (no ACME then).
	CertificateExpiresAt *time.Time
	// LastError is the code of the last failed call to Yomi Connect (see
	// the Err* codes); "" when there is none or it has been resolved.
	LastError string
	// LastErrorDetail is Yomi Connect's machine code for that failure
	// (client.Error.Code), "" when it sent none or was not reached.
	LastErrorDetail string
	// ClockOffset is how far this server's clock is ahead of Yomi Connect's
	// (negative: behind) when LastError is ErrCodeClock; 0 otherwise.
	ClockOffset time.Duration
}

// Codes in ConnectStatus.LastError.
const (
	ErrCodeRegister   = "register_failed"    // registering with Yomi Connect failed
	ErrCodeAddress    = "address_failed"     // setting the address at Yomi Connect failed
	ErrCodeLANAddress = "lan_address_failed" // no LAN address could be found to hand over
	ErrCodeConfig     = "config_failed"      // fetching the configuration (TMDB key) failed
	// ErrCodeVPSUnsupported: VPS mode, and Yomi Connect (still) refuses a
	// public-only address; it is too old.
	ErrCodeVPSUnsupported = "vps_unsupported"
	// ErrCodeClock: Yomi Connect refused a signed call because this
	// server's clock is too far off (see ConnectStatus.ClockOffset).
	ErrCodeClock = "clock_wrong"
	// ErrCodeServerTooOld: Yomi Connect refused a signed call because this
	// server's API level is below its minimum; Yomi needs an update.
	ErrCodeServerTooOld = "server_too_old"
)

// clockLimit: a clock further off than this explains an invalid_signature.
// Connect allows protocol.MaxClockSkew; the margin covers the whole seconds
// of the Date header and the time the response took.
const clockLimit = protocol.MaxClockSkew - 10*time.Second

// wrongClock reports whether err is Connect refusing a signature because
// this server's clock is off, and by how much (positive: ahead).
func wrongClock(err error) (time.Duration, bool) {
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Code != protocol.CodeInvalidSignature || !ce.ClockKnown {
		return 0, false
	}
	if ce.ClockOffset > clockLimit || ce.ClockOffset < -clockLimit {
		return ce.ClockOffset, true
	}
	return 0, false
}

// connectError is a tracked failure: its code and kind (the call it came
// from), and Yomi Connect's own code if any.
type connectError struct {
	kind, code, detail string
	clock              time.Duration // with ErrCodeClock
}

// Kinds of tracked calls; a success of a kind clears a failure of that kind.
const (
	kindRegister = "register"
	kindAddress  = "address"
	kindConfig   = "config"
)

// Status returns the current Yomi Connect state.
func (s *Service) Status() ConnectStatus {
	s.mu.RLock()
	st := ConnectStatus{Registered: s.id != "", Address: s.lastAddr}
	if e := s.lastErr; e != nil {
		st.LastError, st.LastErrorDetail, st.ClockOffset = e.code, e.detail, e.clock
	}
	s.mu.RUnlock()
	st.CertificateExpiresAt = s.certificateExpiry()
	return st
}

// certificateExpiry returns the latest expiry among the cached
// certificates for the server's name, or nil.
func (s *Service) certificateExpiry() *time.Time {
	host := s.Hostname()
	s.acmeMu.Lock()
	cache := s.certCache
	s.acmeMu.Unlock()
	if cache == nil || host == "" {
		return nil
	}
	var latest *time.Time
	for _, c := range cache.AllMatchingCertificates(host) {
		leaf := c.Leaf
		if leaf == nil && len(c.Certificate.Certificate) > 0 {
			var err error
			if leaf, err = x509.ParseCertificate(c.Certificate.Certificate[0]); err != nil {
				continue
			}
		}
		if leaf != nil && (latest == nil || leaf.NotAfter.After(*latest)) {
			t := leaf.NotAfter
			latest = &t
		}
	}
	return latest
}

// track records the outcome of a call of kind: a failure (err != nil)
// becomes the last error with code; a success clears a last error of the
// same kind. It returns err.
func (s *Service) track(kind, code string, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil:
		e := &connectError{kind: kind, code: code}
		var ce *client.Error
		if errors.As(err, &ce) {
			e.detail = ce.Code
		}
		if kind == kindAddress && s.opt.VPS && s.cfg.CustomURL == "" && ce != nil && ce.Code == protocol.CodeInvalidAddressRequest {
			e.code = ErrCodeVPSUnsupported
			if s.lastErr == nil || s.lastErr.code != ErrCodeVPSUnsupported {
				s.log.Warn("Yomi Connect does not support VPS hosting yet; wait for an update of the pairing service",
					"code", ErrCodeVPSUnsupported)
			}
		}
		if off, ok := wrongClock(err); ok {
			e.code, e.clock = ErrCodeClock, off
			s.log.Warn("this server's clock is off, so Yomi Connect refuses its requests; set the time (for example with NTP)",
				"offset", off.Round(time.Second).String())
		}
		if client.IsServerTooOld(err) {
			e.code = ErrCodeServerTooOld
		}
		s.lastErr = e
	case s.lastErr != nil && s.lastErr.kind == kind:
		s.lastErr = nil
	}
	return err
}

// clearError clears the last error (after a fully successful sync).
func (s *Service) clearError() {
	s.mu.Lock()
	s.lastErr = nil
	s.mu.Unlock()
}

// TMDBKey returns the TMDB key last fetched from Yomi Connect (also from a
// previous start, if Connect is unreachable now); "" if there is none.
func (s *Service) TMDBKey() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tmdbKey
}

// Claim links a code shown on the TV to this server and records the claim
// so the TV can exchange the code; the TV becomes t (household, profile
// lock, who paired it). The TV binds the code to a secret through Connect
// and exchanges it only with that secret; a code without one (an older TV
// app or Connect) is refused with ErrTVTooOld, so neither Connect nor anyone
// else who learns the code can redeem it. Errors from Yomi Connect are mapped by
// their machine code (client.Error.Code), not by message text; an error
// without a code (an older Yomi Connect) is mapped by its HTTP status.
func (s *Service) Claim(ctx context.Context, code string, t auth.PairingTarget) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return ErrCodeUnknown
	}
	cl := s.current()
	if cl == nil {
		return ErrNotRegistered
	}
	res, err := cl.ClaimPairing(ctx, c)
	s.noteSigned(cl, err)
	if err != nil {
		var ce *client.Error
		if !errors.As(err, &ce) {
			s.log.Warn("claim pairing code: Yomi Connect not reached", "err", err)
			return ErrUnavailable
		}
		code := ce.Code
		if code == "" {
			code = codeForStatus(ce.Status)
		}
		switch code {
		case protocol.CodeNoAddress:
			return ErrNoAddress
		case protocol.CodePairingCodeUnknown:
			return ErrCodeUnknown
		case protocol.CodePairingCodeExpired:
			return ErrCodeExpired
		case protocol.CodePairingCodeClaimed:
			return ErrCodeUsed
		case protocol.CodeRateLimited:
			return ErrTooMany
		default:
			s.log.Warn("claim pairing code failed", "status", ce.Status, "code", ce.Code, "err", ce.Message)
			return ErrUnavailable
		}
	}
	// The hash the TV gave Connect binds the code to that TV. Empty: an
	// older TV app or Connect, refused (see ErrTVTooOld).
	if res.SecretHash == "" {
		return ErrTVTooOld
	}
	return s.auth.RecordConnectClaim(ctx, c, s.now().Add(claimTTL), t, res.SecretHash)
}

func (s *Service) isStarted() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.started
}

// current returns the client of the registered server, or nil.
func (s *Service) current() *client.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cl
}

// setClientLocked creates a new client for id; s.mu is locked. A fixed
// client per id prevents ID from changing while requests are in flight.
func (s *Service) setClientLocked(id string) {
	c := client.New(s.opt.BaseURL, s.priv, id)
	c.Now = s.now
	c.APILevel = compat.APILevel
	s.id, s.cl = id, c
}

// sync runs the steps that have not succeeded yet: register, fetch the
// TMDB key and set the address (only when it changed). A failed address
// (e.g. no LAN address found) does not hold back the TMDB key.
func (s *Service) sync(ctx context.Context) error {
	if err := s.ensureRegistered(ctx); err != nil {
		return err
	}
	var cfgErr error
	s.mu.RLock()
	ok := s.cfgOK
	s.mu.RUnlock()
	if !ok {
		cfgErr = s.refreshConfig(ctx)
	}
	err := errors.Join(cfgErr, s.updateAddress(ctx))
	if err == nil {
		s.clearError()
	}
	return err
}

func (s *Service) ensureRegistered(ctx context.Context) error {
	if s.current() != nil {
		return nil
	}
	s.mu.RLock()
	priv := s.priv
	s.mu.RUnlock()
	res, err := s.register(ctx, priv)
	if isCode(err, protocol.CodePublicKeyTaken) {
		// Connect knows this key under an id this server lost (identity.json
		// gone, identity.key kept). That id cannot be recovered: register
		// with a new key.
		s.log.Warn("Yomi Connect already knows this server key under a lost id; registering with a new key")
		if priv, err = newKey(s.cfg.ConfigDir); err != nil {
			return err
		}
		s.mu.Lock()
		s.priv = priv
		s.mu.Unlock()
		res, err = s.register(ctx, priv)
	}
	if err != nil {
		return s.track(kindRegister, ErrCodeRegister, fmt.Errorf("register: %w", err))
	}
	if res.ID == "" {
		return s.track(kindRegister, ErrCodeRegister, errors.New("register: Yomi Connect returned no id"))
	}
	s.track(kindRegister, "", nil)
	if err := saveIdentity(s.cfg.ConfigDir, identity{id: res.ID}); err != nil {
		return err
	}
	s.mu.Lock()
	s.setClientLocked(res.ID)
	s.addressSet, s.rejected = false, 0
	s.mu.Unlock()
	s.log.Info("registered with Yomi Connect", "hostname", res.ID+"."+Zone)
	s.startACME()
	return nil
}

func (s *Service) register(ctx context.Context, priv ed25519.PrivateKey) (protocol.RegisterResponse, error) {
	reg := client.New(s.opt.BaseURL, priv, "")
	reg.Now = s.now
	reg.APILevel = compat.APILevel
	return reg.Register(ctx)
}

// isCode reports whether err is an error from Yomi Connect with this code.
func isCode(err error, code string) bool {
	var ce *client.Error
	return errors.As(err, &ce) && ce.Code == code
}

// rejectLimit: after this many signed calls in a row refused with
// invalid_signature, a registration that never got an address is taken
// as removed by Connect.
const rejectLimit = 3

// noteSigned records the outcome of a signed call. Connect removes a
// registration that never set an address after 7 days; every signed call
// then fails with invalid_signature. When that happens rejectLimit times
// in a row and no address was ever set for this id, the registration is
// forgotten so the next sync registers again. A registration with an
// address is never dropped this way: the same error also means a wrong
// clock, and its hostname (which TVs use) must survive that.
func (s *Service) noteSigned(cl *client.Client, err error) {
	if !s.forgetIfRemoved(cl, err) {
		return
	}
	// The certificate is for the old hostname; the new registration starts
	// its own. (acmeMu is taken after s.mu is released: startACMELocked
	// takes s.mu while holding acmeMu.)
	s.acmeMu.Lock()
	s.acmeStarted = false
	s.acmeMu.Unlock()
}

// forgetIfRemoved is noteSigned's bookkeeping; true when the registration
// was forgotten.
func (s *Service) forgetIfRemoved(cl *client.Client, err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cl != s.cl {
		return false // the registration changed meanwhile
	}
	if !isCode(err, protocol.CodeInvalidSignature) {
		if err == nil {
			s.rejected = 0
		}
		return false
	}
	if _, ok := wrongClock(err); ok {
		return false // the clock, not a removed registration
	}
	s.rejected++
	if s.rejected < rejectLimit || s.addressSet {
		return false
	}
	if err := saveIdentity(s.cfg.ConfigDir, identity{}); err != nil {
		s.log.Error("forgetting the removed registration failed", "err", err)
		return false
	}
	s.log.Warn("Yomi Connect no longer knows this server (registered without an address); registering again", "id", s.id)
	s.id, s.cl, s.lastAddr, s.lastKey, s.rejected = "", nil, "", "", 0
	s.lanSupported, s.active, s.publicIP, s.publicCheck = false, false, "", ""
	return true
}

// updateAddress determines the address and sets it if it changed; with
// internet access on it sets it on every call, so Connect follows a new
// public IP (it only touches DNS when an IP changed).
func (s *Service) updateAddress(ctx context.Context) error {
	s.addrMu.Lock()
	defer s.addrMu.Unlock()
	cl := s.current()
	if cl == nil {
		return ErrNotRegistered
	}
	var req protocol.AddressRequest
	var addr, key string
	switch {
	case s.cfg.CustomURL != "":
		req = protocol.AddressRequest{CustomURL: s.cfg.CustomURL}
		addr, key = s.cfg.CustomURL, s.cfg.CustomURL
	case s.opt.VPS:
		// (A custom URL wins above: then Connect is not involved in the address.)
		// Not before the certificate is cached: Connect checks the name
		// over TLS right away and caches a failure for minutes. run sends
		// the address as soon as the certificate is there.
		if s.ownCertificate(s.Hostname()) == nil {
			s.mu.Lock()
			s.certWait = true
			s.mu.Unlock()
			return nil
		}
		s.mu.Lock()
		s.certWait = false
		s.mu.Unlock()
		// Public address only: Connect reads the IP from the request.
		req = protocol.AddressRequest{Port: s.cfg.Port, PublicPort: s.cfg.Port}
		addr = fmt.Sprintf("public:%d", s.cfg.Port)
		key = addr
	default:
		ip := s.cfg.AdvertiseIP
		if ip == "" {
			var err error
			if ip, err = s.opt.DetectLANIP(); err != nil {
				return s.track(kindAddress, ErrCodeLANAddress, fmt.Errorf("LAN address: %w", err))
			}
		}
		s.mu.RLock()
		public := s.internetPort
		s.mu.RUnlock()
		req = protocol.AddressRequest{LANIP: ip, Port: s.cfg.Port, PublicPort: public}
		addr = fmt.Sprintf("%s:%d", ip, s.cfg.Port)
		key = addr
		if public > 0 {
			key += fmt.Sprintf("+public:%d", public)
		}
	}
	s.mu.RLock()
	same, prevIP := key == s.lastKey, s.publicIP
	s.mu.RUnlock()
	if same && req.PublicPort == 0 {
		return nil
	}
	res, err := cl.PutAddress(ctx, req)
	s.noteSigned(cl, err)
	if err != nil {
		s.noteInternetFailure(req, err)
		return s.track(kindAddress, ErrCodeAddress, fmt.Errorf("set address: %w", err))
	}
	s.track(kindAddress, "", nil)
	s.mu.Lock()
	s.lastAddr, s.lastKey = addr, key
	s.noteAddressResultLocked(res)
	if !s.addressSet && cl == s.cl {
		if err := saveIdentity(s.cfg.ConfigDir, identity{id: s.id, addressSet: true}); err != nil {
			s.log.Error("storing identity failed", "err", err)
		} else {
			s.addressSet = true
		}
	}
	s.mu.Unlock()
	if !same || res.PublicIP != prevIP {
		s.log.Info("address at Yomi Connect updated", "address", addr, "publicPort", req.PublicPort, "publicIP", res.PublicIP)
	}
	return nil
}

// waitingForCertificate reports whether the address is held back until
// the certificate is cached (VPS mode).
func (s *Service) waitingForCertificate() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.certWait
}

func (s *Service) refreshConfig(ctx context.Context) error {
	cl := s.current()
	if cl == nil {
		return ErrNotRegistered
	}
	res, err := cl.Config(ctx)
	s.noteSigned(cl, err)
	if err != nil {
		return s.track(kindConfig, ErrCodeConfig, fmt.Errorf("fetch configuration: %w", err))
	}
	s.track(kindConfig, "", nil)
	if res.TMDBKey == "" {
		// Never wipe a working key: an empty one (a fault, or a hostile
		// service) keeps the key fetched before.
		s.log.Warn("Yomi Connect sent no TMDB key; keeping the previous one")
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, tmdbSetting, res.TMDBKey); err != nil && ctx.Err() == nil {
		s.log.Error("storing TMDB key failed", "err", err)
	}
	s.mu.Lock()
	s.tmdbKey, s.cfgOK = res.TMDBKey, true
	s.mu.Unlock()
	return nil
}

// run is the background loop. synced tells whether the first sync
// succeeded; if not, it retries with increasing delay.
func (s *Service) run(ctx context.Context, synced bool) {
	addrT := time.NewTicker(s.opt.AddressInterval)
	defer addrT.Stop()
	cfgT := time.NewTicker(s.opt.ConfigInterval)
	defer cfgT.Stop()

	// In VPS mode (with Connect's name) the address waits for the
	// certificate: look for it often, so it goes out right after.
	var certC <-chan time.Time
	if s.opt.VPS && s.cfg.CustomURL == "" {
		certT := time.NewTicker(s.opt.CertPollInterval)
		defer certT.Stop()
		certC = certT.C
	}

	backoff := s.opt.RetryMin
	retry := time.NewTimer(backoff)
	defer retry.Stop()
	if synced {
		retry.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-retry.C:
			if err := s.sync(ctx); err != nil {
				backoff = min(backoff*2, s.opt.RetryMax)
				s.log.Warn("Yomi Connect not reached; retrying", "in", backoff, "err", err)
				retry.Reset(backoff)
				continue
			}
			synced, backoff = true, s.opt.RetryMin
		case <-addrT.C:
			if !synced {
				continue
			}
			update := s.updateAddress
			if s.current() == nil {
				// The registration was dropped (noteSigned): register again.
				update = s.sync
			}
			if err := update(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("updating address failed", "err", err)
			}
		case <-certC:
			if !synced || !s.waitingForCertificate() || s.ownCertificate(s.Hostname()) == nil {
				continue
			}
			if err := s.updateAddress(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("updating address failed", "err", err)
			}
		case <-cfgT.C:
			if !synced {
				continue
			}
			if err := s.refreshConfig(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("refreshing TMDB key failed", "err", err)
			}
		}
	}
}

// codeForStatus maps the HTTP status of an error without a machine code
// (an older Yomi Connect) to the code a newer one would have sent for the
// claim endpoint.
func codeForStatus(status int) string {
	switch status {
	case http.StatusNotFound:
		return protocol.CodePairingCodeUnknown
	case http.StatusGone:
		return protocol.CodePairingCodeExpired
	case http.StatusConflict:
		return protocol.CodePairingCodeClaimed
	case http.StatusPreconditionFailed:
		return protocol.CodeNoAddress
	case http.StatusTooManyRequests:
		return protocol.CodeRateLimited
	}
	return ""
}

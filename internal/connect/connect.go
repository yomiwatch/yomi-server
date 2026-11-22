package connect

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/flowan/yomi-connect/client"
	"github.com/flowan/yomi-connect/protocol"
	"github.com/flowan/yomi-server/internal/auth"
	"github.com/flowan/yomi-server/internal/config"
)

// Zone is de DNS-zone waaronder Yomi Connect servers publiceert.
const Zone = "s.yomi.watch"

const (
	tmdbSetting    = "connect_tmdb_key"
	claimTTL       = 10 * time.Minute
	startupTimeout = 15 * time.Second
)

// Fouten van Claim, geschikt om aan de beheerder te tonen.
var (
	ErrNotRegistered = errors.New("server is nog niet geregistreerd bij Yomi Connect")
	ErrNoAddress     = errors.New("server heeft nog geen adres bij Yomi Connect")
	ErrCodeUnknown   = errors.New("code onbekend of verlopen")
	ErrCodeUsed      = errors.New("code is al gebruikt")
	ErrTooMany       = errors.New("te veel pogingen, probeer het later opnieuw")
	ErrUnavailable   = errors.New("Yomi Connect is niet bereikbaar")
)

// Options maakt de Service testbaar; nulwaarden geven de standaard.
type Options struct {
	BaseURL         string                 // standaard cfg.ConnectURL
	Now             func() time.Time       // standaard time.Now
	DetectLANIP     func() (string, error) // standaard DetectLANIP
	AddressInterval time.Duration          // standaard 5 min
	ConfigInterval  time.Duration          // standaard 24 u
	RetryMin        time.Duration          // standaard 5 s
	RetryMax        time.Duration          // standaard 10 min
	Logger          *slog.Logger           // standaard slog.Default()
}

// Service houdt de server aangemeld bij Yomi Connect.
type Service struct {
	cfg  config.Config
	db   *sql.DB
	auth *auth.Service
	opt  Options
	log  *slog.Logger
	now  func() time.Time

	// manage start het certificaatbeheer (vervangbaar in tests).
	manage func(context.Context, *certmagic.Config, []string) error

	mu       sync.RWMutex
	started  bool
	priv     ed25519.PrivateKey
	id       string
	cl       *client.Client // nil zolang niet geregistreerd
	tmdbKey  string
	lastAddr string // laatst succesvol gezette adres
	cfgOK    bool   // TMDB-sleutel minstens één keer opgehaald

	acmeMu      sync.Mutex
	certCfg     *certmagic.Config
	acmeCtx     context.Context
	acmeStarted bool
}

// NewService maakt een Service; roep Start aan om te beginnen.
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
	if opt.RetryMax < opt.RetryMin {
		opt.RetryMax = opt.RetryMin
	}
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	return &Service{
		cfg: cfg, db: db, auth: a, opt: opt,
		log: opt.Logger.With("onderdeel", "yomi-connect"), now: opt.Now,
		manage: manageAsync,
	}
}

// Start laadt de identiteit, registreert indien nodig, zet het adres en haalt
// de TMDB-sleutel op. Netwerkfouten zijn niet fataal: ze worden gelogd en op
// de achtergrond opnieuw geprobeerd. Daarna ververst een achtergrondlus elke
// 24 u de TMDB-sleutel en controleert elke 5 min of het LAN-adres veranderd
// is. Alleen lokale problemen (identiteit, database) geven een fout. De lus
// stopt als ctx wordt geannuleerd.
func (s *Service) Start(ctx context.Context) error {
	priv, id, err := LoadOrCreateIdentity(s.cfg.ConfigDir)
	if err != nil {
		return err
	}
	var key string
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, tmdbSetting).Scan(&key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("bewaarde TMDB-sleutel lezen: %w", err)
	}
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("yomi connect: Start is al aangeroepen")
	}
	s.started, s.priv, s.tmdbKey = true, priv, key
	if id != "" {
		s.setClientLocked(id)
	}
	s.mu.Unlock()

	sctx, cancel := context.WithTimeout(ctx, startupTimeout)
	err = s.sync(sctx)
	cancel()
	if err != nil {
		s.log.Warn("Yomi Connect niet bereikt; nieuwe poging op de achtergrond", "err", err)
	}
	go s.run(ctx, err == nil)
	return nil
}

// ID geeft het server-id ("" zolang niet geregistreerd).
func (s *Service) ID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.id
}

// Hostname geeft <id>.s.yomi.watch ("" zolang niet geregistreerd).
func (s *Service) Hostname() string {
	id := s.ID()
	if id == "" {
		return ""
	}
	return id + "." + Zone
}

// TMDBKey geeft de laatst van Yomi Connect opgehaalde TMDB-sleutel (ook van
// een vorige start, als Connect nu onbereikbaar is); "" als die er niet is.
func (s *Service) TMDBKey() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tmdbKey
}

// Claim koppelt een op de tv getoonde code aan deze server en legt de claim
// vast zodat de tv de code kan inruilen.
func (s *Service) Claim(ctx context.Context, code string) error {
	c, ok := protocol.NormalizeCode(code)
	if !ok {
		return ErrCodeUnknown
	}
	cl := s.current()
	if cl == nil {
		return ErrNotRegistered
	}
	if err := cl.ClaimPairing(ctx, c); err != nil {
		var ce *client.Error
		if !errors.As(err, &ce) {
			s.log.Warn("koppelcode claimen: Yomi Connect niet bereikt", "err", err)
			return ErrUnavailable
		}
		switch ce.Status {
		case http.StatusPreconditionFailed:
			return ErrNoAddress
		case http.StatusNotFound, http.StatusGone:
			return ErrCodeUnknown
		case http.StatusConflict:
			return ErrCodeUsed
		case http.StatusTooManyRequests:
			return ErrTooMany
		default:
			s.log.Warn("koppelcode claimen mislukt", "status", ce.Status)
			return ErrUnavailable
		}
	}
	return s.auth.RecordConnectClaim(ctx, c, s.now().Add(claimTTL))
}

func (s *Service) isStarted() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.started
}

// current geeft de client van de geregistreerde server, of nil.
func (s *Service) current() *client.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cl
}

// setClientLocked maakt een nieuwe client voor id; s.mu is vergrendeld.
// Een vaste client per id voorkomt dat ID wijzigt terwijl er verzoeken lopen.
func (s *Service) setClientLocked(id string) {
	c := client.New(s.opt.BaseURL, s.priv, id)
	c.Now = s.now
	s.id, s.cl = id, c
}

// sync voert de stappen uit die nog niet gelukt zijn: registreren, de
// TMDB-sleutel ophalen en het adres zetten (alleen bij wijziging). Een
// mislukt adres (bijv. geen LAN-adres te vinden) houdt de TMDB-sleutel niet
// tegen.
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
	return errors.Join(cfgErr, s.updateAddress(ctx))
}

func (s *Service) ensureRegistered(ctx context.Context) error {
	if s.current() != nil {
		return nil
	}
	s.mu.RLock()
	priv := s.priv
	s.mu.RUnlock()
	reg := client.New(s.opt.BaseURL, priv, "")
	reg.Now = s.now
	res, err := reg.Register(ctx)
	if err != nil {
		return fmt.Errorf("registreren: %w", err)
	}
	if res.ID == "" {
		return errors.New("registreren: Yomi Connect gaf geen id")
	}
	if err := saveIdentityID(s.cfg.ConfigDir, res.ID); err != nil {
		return err
	}
	s.mu.Lock()
	s.setClientLocked(res.ID)
	s.mu.Unlock()
	s.log.Info("geregistreerd bij Yomi Connect", "hostnaam", res.ID+"."+Zone)
	s.startACME()
	return nil
}

// updateAddress bepaalt het adres en zet het alleen als het veranderd is.
func (s *Service) updateAddress(ctx context.Context) error {
	cl := s.current()
	if cl == nil {
		return ErrNotRegistered
	}
	var addr string
	var set func() error
	switch {
	case s.cfg.CustomURL != "":
		addr = s.cfg.CustomURL
		set = func() error { return cl.SetCustomURL(ctx, s.cfg.CustomURL) }
	default:
		ip := s.cfg.AdvertiseIP
		if ip == "" {
			var err error
			if ip, err = s.opt.DetectLANIP(); err != nil {
				return fmt.Errorf("LAN-adres: %w", err)
			}
		}
		addr = fmt.Sprintf("%s:%d", ip, s.cfg.HTTPSPort)
		set = func() error { return cl.SetAddress(ctx, ip, s.cfg.HTTPSPort) }
	}
	s.mu.RLock()
	same := addr == s.lastAddr
	s.mu.RUnlock()
	if same {
		return nil
	}
	if err := set(); err != nil {
		return fmt.Errorf("adres zetten: %w", err)
	}
	s.mu.Lock()
	s.lastAddr = addr
	s.mu.Unlock()
	s.log.Info("adres bij Yomi Connect bijgewerkt", "adres", addr)
	return nil
}

func (s *Service) refreshConfig(ctx context.Context) error {
	cl := s.current()
	if cl == nil {
		return ErrNotRegistered
	}
	res, err := cl.Config(ctx)
	if err != nil {
		return fmt.Errorf("configuratie ophalen: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, tmdbSetting, res.TMDBKey); err != nil && ctx.Err() == nil {
		s.log.Error("TMDB-sleutel bewaren mislukt", "err", err)
	}
	s.mu.Lock()
	s.tmdbKey, s.cfgOK = res.TMDBKey, true
	s.mu.Unlock()
	return nil
}

// run is de achtergrondlus. synced geeft aan of de eerste sync gelukt is;
// zo niet, dan wordt met oplopende wachttijd opnieuw geprobeerd.
func (s *Service) run(ctx context.Context, synced bool) {
	addrT := time.NewTicker(s.opt.AddressInterval)
	defer addrT.Stop()
	cfgT := time.NewTicker(s.opt.ConfigInterval)
	defer cfgT.Stop()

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
				s.log.Warn("Yomi Connect niet bereikt; nieuwe poging", "over", backoff, "err", err)
				retry.Reset(backoff)
				continue
			}
			synced, backoff = true, s.opt.RetryMin
		case <-addrT.C:
			if !synced {
				continue
			}
			if err := s.updateAddress(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("adres bijwerken mislukt", "err", err)
			}
		case <-cfgT.C:
			if !synced {
				continue
			}
			if err := s.refreshConfig(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("TMDB-sleutel verversen mislukt", "err", err)
			}
		}
	}
}

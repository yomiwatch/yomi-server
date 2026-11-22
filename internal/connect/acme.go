package connect

import (
	"context"
	"crypto/tls"
	"errors"
	"path/filepath"
	"strings"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
)

// challenger is het deel van de Connect-client dat DNS-01 nodig heeft.
type challenger interface {
	SetChallenge(ctx context.Context, value string) error
	ClearChallenge(ctx context.Context, value string) error
}

// dnsProvider is een libdns-provider die ACME-challenges via Yomi Connect
// zet. Alleen TXT-records op _acme-challenge… worden behandeld; andere
// records worden niet teruggegeven (dus niet als verwerkt gemeld).
type dnsProvider struct {
	client func() (challenger, error)
}

var (
	_ libdns.RecordAppender = (*dnsProvider)(nil)
	_ libdns.RecordDeleter  = (*dnsProvider)(nil)
)

func isChallenge(r libdns.Record) (libdns.RR, bool) {
	rr := r.RR()
	name := strings.ToLower(rr.Name)
	return rr, rr.Type == "TXT" && (name == "_acme-challenge" || strings.HasPrefix(name, "_acme-challenge."))
}

func (p *dnsProvider) each(ctx context.Context, recs []libdns.Record, fn func(challenger, context.Context, string) error) ([]libdns.Record, error) {
	var done []libdns.Record
	for _, r := range recs {
		rr, ok := isChallenge(r)
		if !ok {
			continue
		}
		c, err := p.client()
		if err != nil {
			return done, err
		}
		if err := fn(c, ctx, rr.Data); err != nil {
			return done, err
		}
		done = append(done, r)
	}
	return done, nil
}

// AppendRecords zet elke _acme-challenge-TXT-waarde via SetChallenge.
func (p *dnsProvider) AppendRecords(ctx context.Context, _ string, recs []libdns.Record) ([]libdns.Record, error) {
	return p.each(ctx, recs, challenger.SetChallenge)
}

// DeleteRecords verwijdert elke _acme-challenge-TXT-waarde via ClearChallenge.
func (p *dnsProvider) DeleteRecords(ctx context.Context, _ string, recs []libdns.Record) ([]libdns.Record, error) {
	return p.each(ctx, recs, challenger.ClearChallenge)
}

// newCertConfig maakt de CertMagic-configuratie (zonder iets aan te vragen):
// opslag in <configDir>/certs, Let's Encrypt (staging indien gevraagd), alleen
// DNS-01 via provider.
func newCertConfig(configDir string, staging bool, provider certmagic.DNSProvider) (*certmagic.Config, *certmagic.Cache, *certmagic.ACMEIssuer) {
	var cfg *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return cfg, nil },
	})
	cfg = certmagic.New(cache, certmagic.Config{
		Storage: &certmagic.FileStorage{Path: filepath.Join(configDir, "certs")},
	})
	ca := certmagic.LetsEncryptProductionCA
	if staging {
		ca = certmagic.LetsEncryptStagingCA
	}
	iss := certmagic.NewACMEIssuer(cfg, certmagic.ACMEIssuer{
		CA:                      ca,
		Agreed:                  true,
		DisableHTTPChallenge:    true,
		DisableTLSALPNChallenge: true,
		DNS01Solver: &certmagic.DNS01Solver{
			DNSManager: certmagic.DNSManager{DNSProvider: provider},
		},
	})
	cfg.Issuers = []certmagic.Issuer{iss}
	return cfg, cache, iss
}

func manageAsync(ctx context.Context, cfg *certmagic.Config, names []string) error {
	return cfg.ManageAsync(ctx, names)
}

// TLSConfig geeft de TLS-configuratie voor de tv-API met een automatisch
// beheerd certificaat voor <id>.s.yomi.watch. Het aanvragen gebeurt op de
// achtergrond (en pas zodra de server geregistreerd is), dus deze aanroep
// blokkeert niet op ACME. Met CustomURL is er geen ACME en is het resultaat
// nil: de tv-API draait dan op http achter de eigen proxy. Roep eerst Start
// aan. Annuleren van ctx stopt het certificaatbeheer.
func (s *Service) TLSConfig(ctx context.Context) (*tls.Config, error) {
	if s.cfg.CustomURL != "" {
		return nil, nil
	}
	s.acmeMu.Lock()
	defer s.acmeMu.Unlock()
	if !s.isStarted() {
		return nil, errors.New("yomi connect: TLSConfig vóór Start")
	}
	if s.certCfg == nil {
		provider := &dnsProvider{client: func() (challenger, error) {
			c := s.current()
			if c == nil {
				return nil, ErrNotRegistered
			}
			return c, nil
		}}
		cfg, cache, _ := newCertConfig(s.cfg.ConfigDir, s.cfg.ACMEStaging, provider)
		s.certCfg, s.acmeCtx = cfg, ctx
		go func() {
			<-ctx.Done()
			cache.Stop()
		}()
		s.startACMELocked()
	}
	tc := s.certCfg.TLSConfig()
	tc.NextProtos = []string{"h2", "http/1.1"}
	return tc, nil
}

// startACME start het certificaatbeheer zodra TLSConfig is aangeroepen en
// het id bekend is, één keer.
func (s *Service) startACME() {
	s.acmeMu.Lock()
	defer s.acmeMu.Unlock()
	s.startACMELocked()
}

// startACMELocked: s.acmeMu is vergrendeld.
func (s *Service) startACMELocked() {
	host := s.Hostname()
	if s.certCfg == nil || s.acmeStarted || host == "" {
		return
	}
	s.acmeStarted = true
	if err := s.manage(s.acmeCtx, s.certCfg, []string{host}); err != nil {
		s.log.Error("certificaatbeheer starten mislukt", "err", err)
	}
}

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

// challenger is the part of the Connect client that DNS-01 needs.
type challenger interface {
	SetChallenge(ctx context.Context, value string) error
	ClearChallenge(ctx context.Context, value string) error
}

// dnsProvider is a libdns provider that sets ACME challenges through Yomi
// Connect. Only TXT records on _acme-challenge… are handled; other records
// are not returned (so not reported as processed).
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

// AppendRecords sets every _acme-challenge TXT value via SetChallenge.
func (p *dnsProvider) AppendRecords(ctx context.Context, _ string, recs []libdns.Record) ([]libdns.Record, error) {
	return p.each(ctx, recs, challenger.SetChallenge)
}

// DeleteRecords removes every _acme-challenge TXT value via ClearChallenge.
func (p *dnsProvider) DeleteRecords(ctx context.Context, _ string, recs []libdns.Record) ([]libdns.Record, error) {
	return p.each(ctx, recs, challenger.ClearChallenge)
}

// newCertConfig creates the CertMagic configuration (without requesting
// anything): storage in <configDir>/certs, Let's Encrypt (staging if
// requested), DNS-01 via provider only.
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

// TLSConfig returns the TLS configuration for the TV API with an
// automatically managed certificate for <id>.s.yomi.watch. Requesting
// happens in the background (and only once the server is registered), so
// this call does not block on ACME. With CustomURL there is no ACME and
// the result is nil: the TV API then runs on http behind the user's own
// proxy. Call Start first. Cancelling ctx stops certificate management.
func (s *Service) TLSConfig(ctx context.Context) (*tls.Config, error) {
	if s.cfg.CustomURL != "" {
		return nil, nil
	}
	s.acmeMu.Lock()
	defer s.acmeMu.Unlock()
	if !s.isStarted() {
		return nil, errors.New("yomi connect: TLSConfig before Start")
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

// startACME starts certificate management once TLSConfig has been called
// and the id is known, once.
func (s *Service) startACME() {
	s.acmeMu.Lock()
	defer s.acmeMu.Unlock()
	s.startACMELocked()
}

// startACMELocked: s.acmeMu is locked.
func (s *Service) startACMELocked() {
	host := s.Hostname()
	if s.certCfg == nil || s.acmeStarted || host == "" {
		return
	}
	s.acmeStarted = true
	if err := s.manage(s.acmeCtx, s.certCfg, []string{host}); err != nil {
		s.log.Error("starting certificate management failed", "err", err)
	}
}

package connect

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
	"github.com/yomiwatch/yomi-server/internal/events"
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

// eventAdder is where certificate events go (events.Log).
type eventAdder interface {
	Add(context.Context, events.Event) error
}

// certEventHandler is a certmagic OnEvent handler that writes
// cert_obtained as certificate_renewed (with the new certificate's expiry
// when it can be read through load at the event's certificate_path) and
// cert_failed as certificate_failed. Other events are ignored. The wildcard
// certificate (*.<hostname>) is always obtained and renewed with the
// hostname's, so only the hostname's events are written; and a failure is
// written once, not again for each retry, until a certificate comes in. It never
// asks certmagic to abort, and the error from certmagic (which may name
// internals) is not stored.
func certEventHandler(ev eventAdder, load func(context.Context, string) ([]byte, error), log *slog.Logger) func(context.Context, string, map[string]any) error {
	if log == nil {
		log = slog.Default()
	}
	var (
		mu      sync.Mutex
		failing bool // a failure was written and no certificate came in since
	)
	return func(ctx context.Context, name string, data map[string]any) error {
		if ev == nil {
			return nil
		}
		if id, _ := data["identifier"].(string); strings.HasPrefix(id, "*.") {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		var e events.Event
		switch name {
		case "cert_obtained":
			failing = false
			e = events.Event{Kind: events.KindCertificateRenewed, Data: map[string]any{}}
			if exp, ok := certExpiry(ctx, load, data); ok {
				e.Data["expiresAt"] = exp.UTC().Format(time.RFC3339)
			}
		case "cert_failed":
			if failing {
				return nil
			}
			failing = true
			e = events.Event{Kind: events.KindCertificateFailed, Data: map[string]any{"code": "certificate_failed"}}
		default:
			return nil
		}
		if err := ev.Add(context.WithoutCancel(ctx), e); err != nil {
			log.Warn("writing certificate event failed", "kind", e.Kind, "err", err)
			if name == "cert_failed" {
				failing = false // not written: the next failure tries again
			}
		}
		return nil
	}
}

// certExpiry reads the NotAfter of the leaf certificate that certmagic
// stored at data["certificate_path"].
func certExpiry(ctx context.Context, load func(context.Context, string) ([]byte, error), data map[string]any) (time.Time, bool) {
	path, _ := data["certificate_path"].(string)
	if path == "" || load == nil {
		return time.Time{}, false
	}
	raw, err := load(ctx, path)
	if err != nil {
		return time.Time{}, false
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return time.Time{}, false
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, false
	}
	return c.NotAfter, true
}

func manageAsync(ctx context.Context, cfg *certmagic.Config, names []string) error {
	return cfg.ManageAsync(ctx, names)
}

// TLSConfig returns the TLS configuration for the TV API with an
// automatically managed certificate for <id>.s.yomi.watch and
// *.<id>.s.yomi.watch. Requesting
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
		if s.opt.Events != nil {
			cfg.OnEvent = certEventHandler(s.opt.Events, cfg.Storage.Load, s.log)
		}
		s.certCfg, s.certCache, s.acmeCtx = cfg, cache, ctx
		// Under s.wg, so Wait also waits for the cache to stop.
		s.wg.Go(func() {
			<-ctx.Done()
			cache.Stop()
		})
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
	// The wildcard covers lan.<id>; its DNS-01 TXT record also goes on
	// _acme-challenge.<id>, so Connect's challenge routes serve both.
	if err := s.manage(s.acmeCtx, s.certCfg, []string{host, "*." + host}); err != nil {
		s.log.Error("starting certificate management failed", "err", err)
	}
}

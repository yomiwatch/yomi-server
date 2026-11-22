package connect

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"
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
		libdns.RR{Type: "TXT", Name: "_acme-challenge.abc.s", Data: "waarde1", TTL: time.Minute},
		libdns.TXT{Name: "_acme-challenge.abc", Text: "waarde2"},
		libdns.RR{Type: "TXT", Name: "iets-anders", Data: "x"},
		libdns.RR{Type: "A", Name: "_acme-challenge", Data: "192.168.1.2"},
	}
	got, err := p.AppendRecords(ctx, "yomi.watch.", recs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(f.set) != 2 || f.set[0] != "waarde1" || f.set[1] != "waarde2" {
		t.Fatalf("toegevoegd %v, gezet %v", got, f.set)
	}
	got, err = p.DeleteRecords(ctx, "yomi.watch.", recs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(f.cleared) != 2 || f.cleared[0] != "waarde1" || f.cleared[1] != "waarde2" {
		t.Fatalf("verwijderd %v, gewist %v", got, f.cleared)
	}

	f.err = errors.New("stuk")
	if _, err := p.AppendRecords(ctx, "yomi.watch.", recs[:1]); err == nil {
		t.Fatal("verwachtte fout")
	}
	p.client = func() (challenger, error) { return nil, errors.New("niet geregistreerd") }
	if _, err := p.AppendRecords(ctx, "yomi.watch.", recs[:1]); err == nil {
		t.Fatal("verwachtte fout zonder client")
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
			t.Fatalf("opslag %#v", cfg.Storage)
		}
		want := certmagic.LetsEncryptProductionCA
		if staging {
			want = certmagic.LetsEncryptStagingCA
		}
		if iss.CA != want || !iss.Agreed || !iss.DisableHTTPChallenge || !iss.DisableTLSALPNChallenge {
			t.Fatalf("issuer %+v", iss)
		}
		if sol, ok := iss.DNS01Solver.(*certmagic.DNS01Solver); !ok || sol.DNSProvider != p {
			t.Fatal("dns-01-oplosser ontbreekt")
		}
	}
}

func TestTLSConfigBeheertNaam(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	var managed []string
	s := e.service(Options{})
	s.manage = func(_ context.Context, _ *certmagic.Config, names []string) error {
		managed = names
		return nil
	}
	if _, err := s.TLSConfig(t.Context()); err == nil {
		t.Fatal("TLSConfig vóór Start: verwachtte fout")
	}
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	tc, err := s.TLSConfig(t.Context())
	if err != nil || tc == nil || tc.GetCertificate == nil {
		t.Fatalf("%v, %v", tc, err)
	}
	if len(managed) != 1 || managed[0] != "srv1.s.yomi.watch" {
		t.Fatalf("beheerde namen %v", managed)
	}
}

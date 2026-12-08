package lanannounce

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/brutella/dnssd"
)

// needMulticast skips the test when this machine cannot take part in mDNS,
// such as CI without a network.
func needMulticast(t *testing.T) {
	t.Helper()
	conn, err := dnssd.NewMDNSConn()
	if err != nil {
		t.Skipf("cannot bind mDNS multicast: %v", err)
	}
	conn.Close()
	if len(dnssd.MulticastInterfaces()) == 0 {
		t.Skip("no multicast interface")
	}
}

// browse looks for the instance name of type _yomi._tcp, with a TXT
// record, for at most 3 s. dnssd's browser also picks up the SRV record a
// responder sends in its probes, before there is a TXT record, and does not
// report the entry again; so a sighting without TXT starts a fresh browse.
func browse(t *testing.T, name string) (dnssd.BrowseEntry, bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		var found dnssd.BrowseEntry
		ok := false
		_ = dnssd.LookupType(ctx, "_yomi._tcp.local.", func(e dnssd.BrowseEntry) {
			if e.Name == name && !ok {
				found, ok = e, true
				cancel()
			}
		}, func(dnssd.BrowseEntry) {})
		cancel()
		if ok && len(found.Text) > 0 {
			return found, true
		}
		if ok {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return dnssd.BrowseEntry{}, false
}

func newTestResponder(t *testing.T) *Responder {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(r.Withdraw)
	return r
}

func TestAnnounceIsBrowsable(t *testing.T) {
	needMulticast(t)
	r := newTestResponder(t)
	if err := r.Announce("Test", "https://k7qm28.yomi.direct:8098", 8098,
		[]string{"url=https://k7qm28.yomi.direct:8098", "v=1"}); err != nil {
		t.Fatalf("Announce: %v", err)
	}
	e, ok := browse(t, "Test")
	if !ok {
		t.Fatal("instance Test not found when browsing _yomi._tcp")
	}
	if e.Text["url"] != "https://k7qm28.yomi.direct:8098" || e.Text["v"] != "1" || len(e.Text) != 2 {
		t.Errorf("TXT = %v, want url=https://k7qm28.yomi.direct:8098 and v=1", e.Text)
	}
	if e.Port != 8098 {
		t.Errorf("port = %d, want 8098", e.Port)
	}
}

func TestAnnounceReplaces(t *testing.T) {
	needMulticast(t)
	r := newTestResponder(t)
	if err := r.Announce("Test A", "https://a.yomi.direct", 8098,
		[]string{"url=https://a.yomi.direct", "v=1"}); err != nil {
		t.Fatalf("Announce A: %v", err)
	}
	if err := r.Announce("Test B", "https://b.yomi.direct:9000", 9000,
		[]string{"url=https://b.yomi.direct:9000", "v=1"}); err != nil {
		t.Fatalf("Announce B: %v", err)
	}
	e, ok := browse(t, "Test B")
	if !ok {
		t.Fatal("instance Test B not found after replacing Test A")
	}
	if e.Text["url"] != "https://b.yomi.direct:9000" || e.Port != 9000 {
		t.Errorf("got url %q port %d", e.Text["url"], e.Port)
	}
	if _, ok := browse(t, "Test A"); ok {
		t.Error("Test A is still announced after replacing it")
	}
}

func TestWithdrawWithoutAnnounce(t *testing.T) {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.Withdraw()
	r.Withdraw()
}

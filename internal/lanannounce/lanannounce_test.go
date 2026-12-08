package lanannounce

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"slices"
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

// unique makes an instance name unique to this run, so two runs on one
// network do not collide.
func unique(name string) string {
	return fmt.Sprintf("%s %06x", name, rand.IntN(1<<24))
}

func newTestResponder(t *testing.T) *Responder {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(r.Withdraw)
	return r
}

func TestAnnounceIsBrowsable(t *testing.T) {
	needMulticast(t)
	r := newTestResponder(t)
	name := unique("Test")
	if err := r.Announce(name, "https://k7qm28.yomi.direct:8098", 8098,
		[]string{"url=https://k7qm28.yomi.direct:8098", "v=1"}); err != nil {
		t.Fatalf("Announce: %v", err)
	}
	e, ok := browse(t, name)
	if !ok {
		t.Fatalf("instance %q not found when browsing _yomi._tcp", name)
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
	nameA, nameB := unique("Test A"), unique("Test B")
	if err := r.Announce(nameA, "https://a.yomi.direct", 8098,
		[]string{"url=https://a.yomi.direct", "v=1"}); err != nil {
		t.Fatalf("Announce A: %v", err)
	}
	if err := r.Announce(nameB, "https://b.yomi.direct:9000", 9000,
		[]string{"url=https://b.yomi.direct:9000", "v=1"}); err != nil {
		t.Fatalf("Announce B: %v", err)
	}
	e, ok := browse(t, nameB)
	if !ok {
		t.Fatalf("instance %q not found after replacing %q", nameB, nameA)
	}
	if e.Text["url"] != "https://b.yomi.direct:9000" || e.Port != 9000 {
		t.Errorf("got url %q port %d", e.Text["url"], e.Port)
	}
	if _, ok := browse(t, nameA); ok {
		t.Errorf("%q is still announced after replacing it", nameA)
	}
}

func TestWithdrawWithoutAnnounce(t *testing.T) {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.Withdraw()
	r.Withdraw()
}

func TestLANInterfaces(t *testing.T) {
	up := net.FlagUp | net.FlagMulticast
	v4 := func(s string) net.Addr { ip, n, _ := net.ParseCIDR(s); n.IP = ip; return n }
	lan := []net.Addr{v4("192.168.1.10/24"), v4("fe80::1/64")}
	ifis := []netInterface{
		{Name: "lo", Flags: up | net.FlagLoopback, Addrs: []net.Addr{v4("127.0.0.1/8")}},
		{Name: "br0", Flags: up, Addrs: lan},
		{Name: "eth1", Flags: up, Addrs: []net.Addr{&net.IPAddr{IP: net.ParseIP("10.0.0.5")}}},
		{Name: "eth2", Flags: net.FlagMulticast, Addrs: lan},               // down
		{Name: "tun0", Flags: net.FlagUp, Addrs: lan},                      // no multicast
		{Name: "eth3", Flags: up, Addrs: []net.Addr{v4("169.254.3.4/16")}}, // link-local only
		{Name: "eth4", Flags: up, Addrs: []net.Addr{v4("fd00::5/64")}},     // IPv6 only
		{Name: "veth1a2b", Flags: up, Addrs: lan},
		{Name: "docker0", Flags: up, Addrs: []net.Addr{v4("172.17.0.1/16")}},
		{Name: "br-5f3c", Flags: up, Addrs: []net.Addr{v4("172.18.0.1/16")}},
		{Name: "virbr0", Flags: up, Addrs: []net.Addr{v4("192.168.122.1/24")}},
	}
	if got, want := lanInterfaces(ifis), []string{"br0", "eth1"}; !slices.Equal(got, want) {
		t.Errorf("lanInterfaces = %v, want %v", got, want)
	}
	// Nothing qualifies: nil, so dnssd announces on every multicast
	// interface rather than nowhere.
	if got := lanInterfaces(ifis[3:]); got != nil {
		t.Errorf("lanInterfaces without a LAN interface = %v, want nil", got)
	}
}

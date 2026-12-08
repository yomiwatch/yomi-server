// Package lanannounce announces the server on the local network over
// multicast DNS (Bonjour), so the Yomi app on a phone can find it.
//
// It uses github.com/brutella/dnssd (v1.2.14): a pure-Go mDNS responder
// (so the binary stays CGO_ENABLED=0) that answers queries, probes for a
// unique name, adds and removes services while running and sends goodbye
// packets, and passes Apple's Bonjour Conformance Test.
//
// Sharing UDP 5353 with Avahi (Unraid) or mDNSResponder (macOS): dnssd binds
// with net.ListenUDP("udp4", 224.0.0.251:5353) and ("udp6", [ff02::fb]:5353)
// (mdns.go, newMDNSConn). For a multicast local address the Go runtime calls
// setDefaultMulticastSockopts before bind (net/sock_posix.go), which sets
// SO_REUSEADDR on Linux (net/sockopt_linux.go) and SO_REUSEADDR plus
// SO_REUSEPORT on BSD/macOS (net/sockopt_bsd.go). Avahi sets SO_REUSEADDR
// (and SO_REUSEPORT where defined) on its own 5353 sockets, and Linux lets
// UDP sockets share a port when all of them set SO_REUSEADDR, so both
// receive the multicast queries.
package lanannounce

import (
	"context"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"

	"github.com/brutella/dnssd"
)

// serviceType is the DNS-SD service type the app browses for.
const serviceType = "_yomi._tcp"

// Responder announces at most one service at a time. Its methods may be
// called from several goroutines.
//
// Each announcement gets its own dnssd responder, with the service added
// before Respond starts. dnssd's Add on a responder whose Respond has not
// yet taken its lock would leave the service unmanaged, so Remove would not
// find it; never adding to a running responder avoids that race. Replacing
// is therefore: stop the old responder (goodbye, sockets closed), start a
// new one.
type Responder struct {
	log *slog.Logger

	mu     sync.Mutex
	cancel context.CancelFunc // stops the running responder; nil if none
	done   chan struct{}      // closed when its Respond has returned
}

// New returns a Responder that announces nothing yet. It opens no socket
// until the first Announce.
func New(log *slog.Logger) *Responder {
	return &Responder{log: log}
}

// Announce replaces what is announced with the service name on port, with
// txt ("key=value" strings) as its TXT record. url is only logged. Sockets
// that cannot be opened are returned as an error, and then nothing is
// announced. Probing for a unique name (about a second) and announcing run
// in the background; if the name is taken, dnssd picks "name (2)".
func (r *Responder) Announce(name, url string, port int, txt []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopLocked()

	svc, err := dnssd.NewService(dnssd.Config{
		Name:   name,
		Type:   serviceType,
		Host:   host(),
		Port:   port,
		Text:   textMap(txt),
		Ifaces: lanInterfaces(systemInterfaces()),
	})
	if err != nil {
		return err
	}
	rp, err := dnssd.NewResponder()
	if err != nil {
		return err
	}
	if _, err := rp.Add(svc); err != nil { // not running yet: only queues it
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Respond probes, announces and answers until ctx is cancelled;
		// then it sends a goodbye and closes its sockets.
		if err := rp.Respond(ctx); err != nil && ctx.Err() == nil {
			r.log.Warn("stopped announcing this server on the local network", "err", err)
		}
	}()
	r.cancel, r.done = cancel, done
	r.log.Info("announcing this server on the local network",
		"name", name, "type", serviceType, "port", port, "url", url)
	return nil
}

// Withdraw stops announcing, sending a goodbye, and closes the sockets. It
// does nothing when nothing is announced.
func (r *Responder) Withdraw() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.log.Info("no longer announcing this server on the local network")
	}
	r.stopLocked()
}

// stopLocked stops the running responder, if any, and waits until it has
// sent its goodbye and closed its sockets.
//
// One leak remains in dnssd: cancelled while still probing (the first
// second), Respond returns without closing its two sockets. The announce
// loop changes at most every 10 s, so that happens only when the server
// stops within a second of announcing.
func (r *Responder) stopLocked() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	<-r.done
	r.cancel, r.done = nil, nil
}

// textMap turns "key=value" strings into the map dnssd takes.
func textMap(txt []string) map[string]string {
	m := make(map[string]string, len(txt))
	for _, kv := range txt {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

// host is the mDNS host name for the service's SRV record: "yomi-" and the
// machine name, so it does not claim the name Avahi or mDNSResponder already
// answers for the machine itself.
func host() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "yomi"
	}
	h, _, _ = strings.Cut(h, ".")
	return "yomi-" + h
}

// netInterface is a network interface with its addresses, as
// lanInterfaces needs it.
type netInterface struct {
	Name  string
	Flags net.Flags
	Addrs []net.Addr
}

// systemInterfaces lists this machine's interfaces with their addresses.
func systemInterfaces() []netInterface {
	ifis, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]netInterface, 0, len(ifis))
	for _, ifi := range ifis {
		addrs, _ := ifi.Addrs()
		out = append(out, netInterface{Name: ifi.Name, Flags: ifi.Flags, Addrs: addrs})
	}
	return out
}

// skippedPrefixes are container and VM bridges: nobody browses for the
// server there, and dnssd sends its goodbyes one interface at a time with a
// 250 ms pause, so on an Unraid host with many containers they would add
// seconds to every stop and replace.
var skippedPrefixes = []string{"veth", "docker", "br-", "virbr"}

// lanInterfaces is the names of the interfaces to announce on: up,
// multicast, not loopback, not a container or VM bridge, with an IPv4
// address that is not link-local. Nil (dnssd's default: every multicast
// interface) when none qualifies, rather than announcing nowhere.
func lanInterfaces(ifis []netInterface) []string {
	var names []string
	for _, ifi := range ifis {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		if hasAnyPrefix(ifi.Name, skippedPrefixes) || !hasLANIPv4(ifi.Addrs) {
			continue
		}
		names = append(names, ifi.Name)
	}
	return names
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// hasLANIPv4 reports whether addrs has an IPv4 address that is not
// link-local (169.254/16) or loopback.
func hasLANIPv4(addrs []net.Addr) bool {
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip4 := ip.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() && !ip4.IsLoopback() {
			return true
		}
	}
	return false
}

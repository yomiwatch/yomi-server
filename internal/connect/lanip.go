package connect

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/config"
)

var dockerBridge = netip.MustParsePrefix("172.17.0.0/16")

// lanEnv makes detection testable.
type lanEnv struct {
	defaultIface func() (string, error)                // interface with the default route
	ifaceAddrs   func(name string) ([]net.Addr, error) // addresses of an interface
	udpLocal     func() (string, error)                // local address towards the internet
}

var systemLAN = lanEnv{
	defaultIface: func() (string, error) {
		f, err := os.Open("/proc/net/route")
		if err != nil {
			return "", err
		}
		defer f.Close()
		return parseDefaultRoute(f)
	},
	ifaceAddrs: func(name string) ([]net.Addr, error) {
		ifi, err := net.InterfaceByName(name)
		if err != nil {
			return nil, err
		}
		return ifi.Addrs()
	},
	udpLocal: func() (string, error) {
		// A UDP "connect" sends nothing; it only picks the source route.
		c, err := net.Dial("udp4", "1.1.1.1:80")
		if err != nil {
			return "", err
		}
		defer c.Close()
		a, ok := c.LocalAddr().(*net.UDPAddr)
		if !ok {
			return "", errors.New("unknown local address")
		}
		return a.IP.String(), nil
	},
}

// DetectLANIP returns the first private IPv4 address of the interface with
// the default route (Linux: /proc/net/route; otherwise the source address
// of a UDP "connection" to 1.1.1.1). An address in the Docker bridge
// network 172.17.0.0/16 gives an error: set YOMI_ADVERTISE_IP then.
func DetectLANIP() (string, error) { return detectLANIP(systemLAN) }

func detectLANIP(env lanEnv) (string, error) {
	candidates, err := defaultCandidates(env)
	if err != nil {
		return "", err
	}
	docker := false
	for _, ip := range candidates {
		if !protocol.ValidPrivateIPv4(ip) {
			continue
		}
		if dockerBridge.Contains(netip.MustParseAddr(ip)) {
			docker = true
			continue
		}
		return ip, nil
	}
	if docker {
		return "", errors.New("only a Docker bridge address (172.17.0.0/16) found; use host networking or set YOMI_ADVERTISE_IP")
	}
	return "", errors.New("no private IPv4 address found; set YOMI_ADVERTISE_IP, or YOMI_HOSTING=public on a server with a public address")
}

// defaultCandidates lists the IPv4 addresses of the interface with the
// default route (or, without a default route, the UDP source address).
func defaultCandidates(env lanEnv) ([]string, error) {
	var candidates []string
	if name, err := env.defaultIface(); err == nil {
		addrs, err := env.ifaceAddrs(name)
		if err != nil {
			return nil, fmt.Errorf("read addresses of %s: %w; set YOMI_ADVERTISE_IP", name, err)
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip4 := n.IP.To4(); ip4 != nil {
					candidates = append(candidates, ip4.String())
				}
			}
		}
	} else {
		ip, err := env.udpLocal()
		if err != nil {
			return nil, fmt.Errorf("determine LAN address: %w; set YOMI_ADVERTISE_IP", err)
		}
		candidates = append(candidates, ip)
	}
	return candidates, nil
}

// Hosting is where this server runs: behind a router (home) or on a server
// with a public address (VPS).
type Hosting struct {
	VPS      bool
	PublicIP string // the public address of the default interface; may be empty
	Reason   string // for the log
}

// DetectHosting decides from the setting (config.Hosting: auto, home or
// public) and, for auto, from the interface with the default route: a
// public IPv4 address and no private one means a VPS. In auto mode an
// explicit YOMI_ADVERTISE_IP (a WireGuard, provider-private or second-NIC
// address) keeps home mode, so an existing server never flips to VPS mode.
func DetectHosting(setting, advertiseIP string) Hosting {
	return detectHosting(systemLAN, setting, advertiseIP)
}

func detectHosting(env lanEnv, setting, advertiseIP string) Hosting {
	publicIP := func(candidates []string) string {
		for _, ip := range candidates {
			if a, err := netip.ParseAddr(ip); err == nil && protocol.PublicIPv4(a) {
				return ip
			}
		}
		return ""
	}
	candidates, candErr := defaultCandidates(env)
	switch setting {
	case config.HostingPublic:
		return Hosting{VPS: true, PublicIP: publicIP(candidates), Reason: "YOMI_HOSTING=public"}
	case config.HostingHome:
		return Hosting{Reason: "YOMI_HOSTING=home"}
	}
	if advertiseIP != "" {
		return Hosting{Reason: "YOMI_ADVERTISE_IP set"}
	}
	if candErr != nil {
		return Hosting{Reason: "detected: no address found"}
	}
	for _, ip := range candidates {
		if protocol.ValidPrivateIPv4(ip) && !dockerBridge.Contains(netip.MustParseAddr(ip)) {
			return Hosting{Reason: "detected: LAN address " + ip}
		}
	}
	if ip := publicIP(candidates); ip != "" {
		return Hosting{VPS: true, PublicIP: ip, Reason: "detected: only the public address " + ip}
	}
	return Hosting{Reason: "detected: no public address"}
}

// parseDefaultRoute finds in /proc/net/route the active interface (flag
// RTF_UP) with destination and mask 0.0.0.0; with several, the lowest metric.
func parseDefaultRoute(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	best, bestMetric := "", -1
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue // header line
		}
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&0x1 == 0 {
			continue
		}
		metric, err := strconv.Atoi(f[6])
		if err != nil {
			continue
		}
		if bestMetric < 0 || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if best == "" {
		return "", errors.New("no default route found")
	}
	return best, nil
}

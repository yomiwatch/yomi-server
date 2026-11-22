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

	"github.com/yomiwatch/yomi-connect/protocol"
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
	var candidates []string
	if name, err := env.defaultIface(); err == nil {
		addrs, err := env.ifaceAddrs(name)
		if err != nil {
			return "", fmt.Errorf("read addresses of %s: %w; set YOMI_ADVERTISE_IP", name, err)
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
			return "", fmt.Errorf("determine LAN address: %w; set YOMI_ADVERTISE_IP", err)
		}
		candidates = append(candidates, ip)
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
	return "", errors.New("no private IPv4 address found; set YOMI_ADVERTISE_IP")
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

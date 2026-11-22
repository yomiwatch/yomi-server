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

	"github.com/flowan/yomi-connect/protocol"
)

var dockerBridge = netip.MustParsePrefix("172.17.0.0/16")

// lanEnv maakt de detectie testbaar.
type lanEnv struct {
	defaultIface func() (string, error)                // interface met de standaardroute
	ifaceAddrs   func(name string) ([]net.Addr, error) // adressen van een interface
	udpLocal     func() (string, error)                // lokaal adres richting internet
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
		// UDP "verbinden" verstuurt niets; het kiest alleen de bronroute.
		c, err := net.Dial("udp4", "1.1.1.1:80")
		if err != nil {
			return "", err
		}
		defer c.Close()
		a, ok := c.LocalAddr().(*net.UDPAddr)
		if !ok {
			return "", errors.New("onbekend lokaal adres")
		}
		return a.IP.String(), nil
	},
}

// DetectLANIP geeft het eerste privé-IPv4-adres van de interface met de
// standaardroute (Linux: /proc/net/route; anders het bronadres van een
// UDP-"verbinding" naar 1.1.1.1). Een adres in het Docker-bridgenetwerk
// 172.17.0.0/16 geeft een fout: stel dan YOMI_ADVERTISE_IP in.
func DetectLANIP() (string, error) { return detectLANIP(systemLAN) }

func detectLANIP(env lanEnv) (string, error) {
	var candidates []string
	if name, err := env.defaultIface(); err == nil {
		addrs, err := env.ifaceAddrs(name)
		if err != nil {
			return "", fmt.Errorf("adressen van %s lezen: %w; stel YOMI_ADVERTISE_IP in", name, err)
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
			return "", fmt.Errorf("LAN-adres bepalen: %w; stel YOMI_ADVERTISE_IP in", err)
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
		return "", errors.New("alleen een Docker-bridgeadres (172.17.0.0/16) gevonden; gebruik host-netwerk of stel YOMI_ADVERTISE_IP in")
	}
	return "", errors.New("geen privé IPv4-adres gevonden; stel YOMI_ADVERTISE_IP in")
}

// parseDefaultRoute zoekt in /proc/net/route de interface met bestemming en
// masker 0.0.0.0 die actief is (vlag RTF_UP); bij meerdere de laagste metric.
func parseDefaultRoute(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	best, bestMetric := "", -1
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue // kopregel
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
		return "", errors.New("geen standaardroute gevonden")
	}
	return best, nil
}

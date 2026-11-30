package connect

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func cidr(t *testing.T, s ...string) []net.Addr {
	t.Helper()
	var out []net.Addr
	for _, c := range s {
		ip, n, err := net.ParseCIDR(c)
		if err != nil {
			t.Fatal(err)
		}
		n.IP = ip
		out = append(out, n)
	}
	return out
}

func TestDetectLANIP(t *testing.T) {
	ifaces := map[string][]net.Addr{
		"eth0":    cidr(t, "fe80::1/64", "192.168.1.20/24"),
		"docker0": cidr(t, "172.17.0.1/16"),
		"wan0":    cidr(t, "8.8.4.4/24"),
		"lo":      cidr(t, "127.0.0.1/8"),
	}
	env := func(def string, defErr error, udp string) lanEnv {
		return lanEnv{
			defaultIface: func() (string, error) { return def, defErr },
			ifaceAddrs:   func(n string) ([]net.Addr, error) { return ifaces[n], nil },
			udpLocal:     func() (string, error) { return udp, nil },
		}
	}
	cases := []struct {
		name, def string
		defErr    error
		udp, want string
		errPart   string
	}{
		{name: "default route", def: "eth0", want: "192.168.1.20"},
		{name: "docker-bridge", def: "docker0", errPart: "YOMI_ADVERTISE_IP"},
		{name: "public", def: "wan0", errPart: "YOMI_ADVERTISE_IP"},
		{name: "public hint", def: "wan0", errPart: "YOMI_HOSTING=public"},
		{name: "fallback udp", defErr: errors.New("no /proc"), udp: "10.0.0.7", want: "10.0.0.7"},
		{name: "fallback udp docker", defErr: errors.New("no /proc"), udp: "172.17.0.3", errPart: "YOMI_ADVERTISE_IP"},
	}
	for _, c := range cases {
		got, err := detectLANIP(env(c.def, c.defErr, c.udp))
		if c.errPart != "" {
			if err == nil || !strings.Contains(err.Error(), c.errPart) {
				t.Errorf("%s: err %v, want %q", c.name, err, c.errPart)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestParseDefaultRoute(t *testing.T) {
	tab := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
		"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"
	got, err := parseDefaultRoute(strings.NewReader(tab))
	if err != nil || got != "eth0" {
		t.Fatalf("%q, %v", got, err)
	}
	if _, err := parseDefaultRoute(strings.NewReader(tab[:strings.Index(tab, "eth0")])); err == nil {
		t.Fatal("expected an error without a default route")
	}
}

func TestDetectHosting(t *testing.T) {
	ifaces := map[string][]net.Addr{
		"eth0":    cidr(t, "192.168.1.10/24"),
		"wan0":    cidr(t, "5.222.19.202/32"),
		"docker0": cidr(t, "172.17.0.1/16"),
		"bridge":  cidr(t, "172.17.0.2/16"),
		"nat":     cidr(t, "10.0.0.5/24"),
	}
	env := func(def string, defErr error, udp string) lanEnv {
		return lanEnv{
			defaultIface: func() (string, error) { return def, defErr },
			ifaceAddrs:   func(n string) ([]net.Addr, error) { return ifaces[n], nil },
			udpLocal:     func() (string, error) { return udp, nil },
		}
	}
	noRoute := errors.New("no default route")
	cases := []struct {
		name, def, setting, udp string
		advertise               string
		defErr                  error
		vps                     bool
		publicIP, reason        string
	}{
		{name: "home lan", def: "eth0", setting: "auto", reason: "detected: LAN address 192.168.1.10"},
		{name: "vps", def: "wan0", setting: "auto", vps: true, publicIP: "5.222.19.202", reason: "detected: only the public address 5.222.19.202"},
		{name: "vps with docker0 aside", def: "wan0", setting: "auto", vps: true, publicIP: "5.222.19.202"},
		{name: "docker bridge", def: "bridge", setting: "auto"},
		{name: "nothing, udp private", defErr: noRoute, udp: "10.0.0.5", setting: "auto"},
		{name: "forced home", def: "wan0", setting: "home", reason: "YOMI_HOSTING=home"},
		{name: "forced public on NAT", def: "nat", setting: "public", vps: true, reason: "YOMI_HOSTING=public"},
		{name: "no route, udp public", defErr: noRoute, udp: "203.0.113.9", setting: "auto", vps: true, publicIP: "203.0.113.9"},
		{name: "public only but advertise ip set", def: "wan0", setting: "auto", advertise: "10.8.0.2", reason: "YOMI_ADVERTISE_IP set"},
		{name: "forced home with advertise ip", def: "wan0", setting: "home", advertise: "10.8.0.2", reason: "YOMI_HOSTING=home"},
	}
	for _, c := range cases {
		got := detectHosting(env(c.def, c.defErr, c.udp), c.setting, c.advertise)
		if got.VPS != c.vps || got.PublicIP != c.publicIP || (c.reason != "" && got.Reason != c.reason) || got.Reason == "" {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

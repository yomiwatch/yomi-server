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

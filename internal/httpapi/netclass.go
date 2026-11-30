package httpapi

import (
	"net/http"
	"net/netip"
)

// cgnat is 100.64.0.0/10, the carrier-grade NAT range. It counts as local
// here because Tailscale hands out addresses from it.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// localAddr reports whether ip is a local address: loopback, private
// (10/8, 172.16/12, 192.168/16, fc00::/7), link-local (169.254/16,
// fe80::/10) or CGNAT (100.64/10). An IPv4 address inside IPv6 is unwrapped
// first. The zero address is not local.
func localAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

// localClient reports whether s (an address as text) is local; text that is
// not an address is not.
func localClient(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && localAddr(ip)
}

// localAddr is the gates' rule for a local address: in VPS mode loopback
// only (private, Docker bridge, link-local and CGNAT addresses are other
// containers, other machines in the cloud's network or VPN peers there),
// otherwise the package rule (localAddr). Loopback stays local, so an SSH
// tunnel keeps working as a way in.
func (a *API) localAddr(ip netip.Addr) bool {
	if a.cfg.VPS {
		ip = ip.Unmap()
		return ip.IsValid() && ip.IsLoopback()
	}
	return localAddr(ip)
}

// localClient is localClient with the gates' rule (a.localAddr).
func (a *API) localClient(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && a.localAddr(ip)
}

// outside reports whether r comes from outside the home network: the one
// rule of the https, internet and admin gates (Handler). The client is
// outside unless adminLocal says it is local; and in custom-URL mode a
// request on the custom URL's host (customHost) is outside whatever the
// peer, because the user's proxy is usually on the LAN and its address
// would otherwise look local and expose the admin screen. The looser
// tvClientIP is for rate-limit keys and quality only, never for a gate.
// In VPS mode only loopback is local (a.localAddr).
func (a *API) outside(r *http.Request) bool {
	return !a.adminLocal(r) || a.customHost(r)
}

// adminLocal reports whether the admin client is local. From a trusted
// proxy (YOMI_TRUSTED_PROXIES) that is the client X-Forwarded-For names
// (forwardedFor); without a usable one the client is unknown and not
// local. From any other peer a request with X-Forwarded-For or Forwarded
// came through a proxy that is not trusted: the real client is unknown,
// so it is not local either, whatever the peer. Both fail closed: a forged
// header can only deny access, never grant it.
func (a *API) adminLocal(r *http.Request) bool {
	peer := remoteIP(r)
	p, err := netip.ParseAddr(peer)
	if err != nil {
		return false
	}
	if a.trustedProxy(p) {
		ip, ok := a.forwardedFor(r, peer)
		return ok && a.localClient(ip)
	}
	if len(r.Header.Values("X-Forwarded-For")) > 0 || len(r.Header.Values("Forwarded")) > 0 {
		return false
	}
	return a.localAddr(p)
}

// isRemote reports a viewer outside the home (part 5: quality by upload
// speed). Hairpinned requests arrive with a LAN source and count as local;
// so does a client at the server's own public IP (Connect's PublicIP):
// routers that hairpin with masquerade use it as the source (C11).
func (a *API) isRemote(r *http.Request) bool {
	ip := a.tvClientIP(r)
	if localClient(ip) {
		return false
	}
	if a.cfg.Connect != nil {
		if pub, err := netip.ParseAddr(a.cfg.Connect.Internet().PublicIP); err == nil {
			if c, err := netip.ParseAddr(ip); err == nil && c.Unmap() == pub.Unmap() {
				return false
			}
		}
	}
	return true
}

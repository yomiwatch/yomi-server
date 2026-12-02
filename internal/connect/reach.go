package connect

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-connect-sdk-go/client"
	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
)

// Results of the reachability check. Outside is one of ReachOK,
// ReachPortClosed, ReachTimeout, ReachOtherDevice, ReachNoPublicIP,
// ReachUnsupported, ReachCertificatePending; Loopback one of ReachOK,
// ReachFailed, ReachOtherDevice, ReachSkipped.
const (
	ReachOK                 = "ok"
	ReachPortClosed         = "port_closed"
	ReachTimeout            = "timeout"
	ReachOtherDevice        = "other_device"
	ReachNoPublicIP         = "no_public_ip"
	ReachUnsupported        = "connect_unsupported"
	ReachCertificatePending = "certificate_pending"
	ReachFailed             = "failed"
	ReachSkipped            = "skipped"
)

const loopbackTimeout = 5 * time.Second

// Reachability is the result of CheckReachability. Outside is whether
// Yomi Connect reached this server from the internet; Loopback is whether
// the server reaches itself through its public address (NAT loopback, which
// a TV on the same network needs).
type Reachability struct {
	PublicIP string
	Outside  string
	Loopback string
}

func fingerprintOf(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// ownCertificate returns the leaf certificate (DER) for host, or nil.
func (s *Service) ownCertificate(host string) []byte {
	if s.opt.OwnCertificate != nil {
		return s.opt.OwnCertificate(host)
	}
	s.acmeMu.Lock()
	cache := s.certCache
	s.acmeMu.Unlock()
	if cache == nil || host == "" {
		return nil
	}
	var best []byte
	var bestEnd time.Time
	for _, c := range cache.AllMatchingCertificates(host) {
		if len(c.Certificate.Certificate) == 0 {
			continue
		}
		der := c.Certificate.Certificate[0]
		leaf := c.Leaf
		if leaf == nil {
			var err error
			if leaf, err = x509.ParseCertificate(der); err != nil {
				continue
			}
		}
		if best == nil || leaf.NotAfter.After(bestEnd) {
			best, bestEnd = der, leaf.NotAfter
		}
	}
	return best
}

// CheckReachability asks Yomi Connect to connect to this server on port from
// the internet, then dials the server's own public address the same way. Both
// compare the certificate they see with the server's own (ReachOtherDevice
// when it differs, e.g. the router's own login page). Without a certificate
// yet nothing is asked of Connect (its hourly limit is not spent). Errors:
// ErrNotRegistered, ErrTooMany, ErrUnavailable.
func (s *Service) CheckReachability(ctx context.Context, port int) (Reachability, error) {
	cl := s.current()
	if cl == nil {
		return Reachability{}, ErrNotRegistered
	}
	host := s.Hostname()
	own := s.ownCertificate(host)
	if own == nil {
		return Reachability{Outside: ReachCertificatePending, Loopback: ReachSkipped}, nil
	}
	res, err := cl.CheckReachability(ctx, port)
	s.noteSigned(cl, err)
	if err != nil {
		var ce *client.Error
		if !errors.As(err, &ce) {
			s.log.Warn("reachability check: Yomi Connect not reached", "err", err)
			return Reachability{}, ErrUnavailable
		}
		switch {
		case ce.Code == protocol.CodeNotFound || (ce.Code == "" && ce.Status == http.StatusNotFound):
			return Reachability{Outside: ReachUnsupported, Loopback: ReachSkipped}, nil
		case ce.Code == protocol.CodeNoPublicIP:
			return Reachability{Outside: ReachNoPublicIP, Loopback: ReachSkipped}, nil
		case ce.Code == protocol.CodeRateLimited || (ce.Code == "" && ce.Status == http.StatusTooManyRequests):
			return Reachability{}, ErrTooMany
		}
		s.log.Warn("reachability check failed", "status", ce.Status, "code", ce.Code, "err", ce.Message)
		return Reachability{}, ErrUnavailable
	}
	fp := fingerprintOf(own)
	r := Reachability{PublicIP: res.IP}
	switch res.Result {
	case protocol.ReachOK:
		r.Outside = ReachOtherDevice
		if strings.EqualFold(res.Fingerprint, fp) {
			r.Outside = ReachOK
		}
	case protocol.ReachRefused:
		r.Outside = ReachPortClosed
	case protocol.ReachTimeout:
		r.Outside = ReachTimeout
	case protocol.ReachNoTLS:
		r.Outside = ReachOtherDevice
	default:
		s.log.Warn("reachability check: unknown result", "result", res.Result)
		return Reachability{}, ErrUnavailable
	}
	r.Loopback = s.checkLoopback(ctx, host, res.IP, port, fp)
	return r, nil
}

// checkLoopback completes a TLS handshake with the server's own public
// address and compares the certificate. No HTTP request is made, so there
// are no redirects or credentials to leak. The certificate is not verified
// here: the fingerprint comparison is the check.
func (s *Service) checkLoopback(ctx context.Context, host, ip string, port int, fp string) string {
	if ip == "" {
		return ReachSkipped
	}
	ctx, cancel := context.WithTimeout(ctx, loopbackTimeout)
	defer cancel()
	dial := s.opt.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	conn, err := dial(ctx, "tcp4", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return ReachFailed
	}
	defer conn.Close()
	tc := tls.Client(conn, &tls.Config{ServerName: host, InsecureSkipVerify: true})
	if err := tc.HandshakeContext(ctx); err != nil {
		return ReachFailed
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return ReachFailed
	}
	if fingerprintOf(certs[0].Raw) != fp {
		return ReachOtherDevice
	}
	return ReachOK
}

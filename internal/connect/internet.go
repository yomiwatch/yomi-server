package connect

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/yomiwatch/yomi-connect-sdk-go/client"
	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
)

// internetSetting holds the external port for internet access as a decimal
// string; missing or "0" means off. The Service owns it.
const internetSetting = "internet_port"

// ErrVPSFixed: the internet port cannot be changed in VPS mode; the server's
// own port is the public port.
var ErrVPSFixed = errors.New("the internet port is fixed on a VPS")

// ErrCodeNoPublicIP is InternetStatus.LastError when Connect saw no public
// IPv4 address on the request (CGNAT, DS-Lite, …).
const ErrCodeNoPublicIP = protocol.CodeNoPublicIP

// InternetStatus is the state of internet access through Yomi Connect.
type InternetStatus struct {
	Port         int    // stored external port; 0 = off
	Active       bool   // Connect confirmed <id>.yomi.direct points at the public IP; kept across transient failures, false after a restart until the first update
	PublicIP     string // as Connect last confirmed it
	LANSupported bool   // Connect gave a LAN name on the last address update
	LastError    string // Connect's code for the last failed public update; "" after a success
	// PublicCheck is Connect's check of the public address on the last
	// update with internet access (protocol.PublicCheck*): "ok" once it
	// confirmed this server answers there, else why the name still points
	// at the LAN IP; "" from an older Connect (no check) or while off.
	PublicCheck string
}

// Internet returns the state of internet access.
func (s *Service) Internet() InternetStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := InternetStatus{
		Port: s.internetPort, Active: s.active, PublicIP: s.publicIP,
		LANSupported: s.lanSupported, LastError: s.internetErr, PublicCheck: s.publicCheck,
	}
	if s.opt.VPS {
		// Always on, on the server's own port; there is no LAN name.
		st.Port, st.LANSupported = s.cfg.Port, true
	}
	return st
}

// LANHostname returns lan.<id>.yomi.direct once Connect gave the LAN name
// on an address update, else "".
func (s *Service) LANHostname() string {
	s.mu.RLock()
	ok := s.lanSupported
	s.mu.RUnlock()
	if h := s.Hostname(); ok && h != "" {
		return "lan." + h
	}
	return ""
}

// validInternetPort: 0 (off) or 1–65535.
func (s *Service) validInternetPort(port int) bool {
	return port == 0 || (port >= 1 && port <= 65535)
}

// SetInternetPort stores the setting (0 deletes it) and updates the address at
// Connect right away. Connect failures are tracked (Internet().LastError /
// Status()) and retried in the background; only local errors are returned.
func (s *Service) SetInternetPort(ctx context.Context, port int) error {
	if s.opt.VPS {
		return ErrVPSFixed
	}
	if !s.validInternetPort(port) {
		return fmt.Errorf("invalid internet port %d", port)
	}
	if !s.isStarted() {
		return errors.New("yomi connect: SetInternetPort before Start")
	}
	var err error
	if port == 0 {
		_, err = s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, internetSetting)
	} else {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO settings(key, value) VALUES(?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, internetSetting, strconv.Itoa(port))
	}
	if err != nil {
		return fmt.Errorf("store internet port: %w", err)
	}
	s.mu.Lock()
	s.internetPort = port
	s.mu.Unlock()
	if s.current() == nil {
		return nil // the background sync sets the address once registered
	}
	if err := s.updateAddress(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("updating address failed; retrying in the background", "err", err)
	}
	return nil
}

// readInternetPort reads the stored external port (0 when off or invalid).
func (s *Service) readInternetPort(ctx context.Context) (int, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, internetSetting).Scan(&v)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("read internet port: %w", err)
	}
	port, err := strconv.Atoi(v)
	if err != nil || !s.validInternetPort(port) {
		s.log.Warn("ignoring invalid stored internet port", "value", v)
		return 0, nil
	}
	return port, nil
}

// noteAddressResultLocked records Connect's answer to a LAN address update;
// s.mu is locked.
func (s *Service) noteAddressResultLocked(res protocol.AddressResponse) {
	s.lanSupported = res.LANHostname != ""
	s.publicIP, s.active = res.PublicIP, res.PublicIP != ""
	s.publicCheck = res.PublicCheck
	s.internetErr = ""
}

// noteInternetFailure records a failed address update that asked for
// internet access. Only a definitive refusal (refusesInternet) means the
// name no longer points at a public IP Connect confirmed. On any other
// failure (rate limit, DNS provider, Connect's own outage, not reached)
// Connect changed nothing, so the last confirmed state stays and only the
// error is recorded.
func (s *Service) noteInternetFailure(req protocol.AddressRequest, err error) {
	if req.PublicPort == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.internetErr = ErrCodeAddress
	var ce *client.Error
	if errors.As(err, &ce) {
		if ce.Code != "" {
			s.internetErr = ce.Code
		}
		if refusesInternet(ce.Code) {
			s.active, s.publicIP, s.publicCheck = false, "", ""
		}
	}
}

// refusesInternet: Connect's codes that refuse the request itself, or the
// server (it no longer knows it, or the clock is off); a retry does not
// help.
func refusesInternet(code string) bool {
	switch code {
	case protocol.CodeNoPublicIP, protocol.CodeInvalidAddressRequest, protocol.CodeInvalidLANIP,
		protocol.CodeInvalidPort, protocol.CodeInvalidSignature, protocol.CodeForbidden, protocol.CodeServerBlocked:
		return true
	}
	return false
}

// Proof answers Connect's check of the public address (the proof route,
// protocol.ProofPath): the signature with the key this server registered
// over its id and Connect's nonce. It reveals nothing else. Errors:
// ErrNotRegistered, or an invalid nonce.
func (s *Service) Proof(nonce string) (string, error) {
	s.mu.RLock()
	priv, id := s.priv, s.id
	s.mu.RUnlock()
	if id == "" || priv == nil {
		return "", ErrNotRegistered
	}
	return protocol.SignProof(priv, id, nonce)
}

package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/connect"
)

// Why internet access is not available (internetJSON.Reason).
const (
	internetCustom             = "custom"              // an own address: the user's proxy handles the internet
	internetUnset              = "unset"               // no address is set up
	internetConnectUnsupported = "connect_unsupported" // Yomi Connect gave no LAN name (an older Connect)
	internetConnectNotReady    = "connect_not_ready"   // no address update at Yomi Connect has succeeded yet
)

// internetSettingKey is the setting connect.Service keeps the external
// port in. The API only deletes it, when leaving Connect mode.
const internetSettingKey = "internet_port"

// internetAdminKey is the setting of the admin switch: "1", or absent.
const internetAdminKey = "internet_admin"

// internetJSON is GET /admin/api/v1/internet.
type internetJSON struct {
	Available     bool   `json:"available"`
	Reason        string `json:"reason"` // "", or one of the internet* reasons
	Enabled       bool   `json:"enabled"`
	Port          int    `json:"port"`          // the external port; 0 while off
	SuggestedPort int    `json:"suggestedPort"` // the TV port, so the router passes it on unchanged
	InternalPort  int    `json:"internalPort"`  // the TV port the router forwards to
	LANIP         string `json:"lanIp"`         // the address the router forwards to
	PublicIP      string `json:"publicIp"`
	Hostname      string `json:"hostname"`
	WebURL        string `json:"webUrl"`
	Active        bool   `json:"active"`
	LastError     string `json:"lastError"`
	// PublicCheck is Yomi Connect's check that this server answers on the
	// public address ("ok", or why the name still points at the LAN IP;
	// "" from an older Connect or while off).
	PublicCheck string `json:"publicCheck"`
	// The links already given out; they start with WebURL, so they must be
	// shared again when a port other than the TV port changes it.
	OpenInvitations   int `json:"openInvitations"`
	OpenPasswordLinks int `json:"openPasswordLinks"`
	// The admin switch: the admin screen from outside. Available with an
	// own address and with Yomi Connect while internet access is on.
	AdminAvailable bool `json:"adminAvailable"`
	AdminEnabled   bool `json:"adminEnabled"`
	// AdminChangeable: the switch can be changed from this client (the
	// home network only; never in VPS mode).
	AdminChangeable bool `json:"adminChangeable"`
	// VPS: VPS mode, where internet access and the admin screen from
	// outside are fixed on.
	VPS bool `json:"vps"`
}

// internetReason is why internet access is not available, "" when it is.
func (a *API) internetReason() string {
	switch a.address().mode {
	case AddressCustom:
		return internetCustom
	case AddressUnset:
		return internetUnset
	}
	if a.cfg.Connect == nil || a.cfg.Connect.Status().Address == "" {
		return internetConnectNotReady
	}
	// In VPS mode there is no LAN name (a public-only address), so its
	// absence says nothing about Connect.
	if !a.cfg.VPS && !a.cfg.Connect.Internet().LANSupported {
		return internetConnectUnsupported
	}
	return ""
}

func (a *API) internetState(ctx context.Context, r *http.Request) (internetJSON, error) {
	s := internetJSON{SuggestedPort: a.cfg.Port, InternalPort: a.cfg.Port}
	s.Reason = a.internetReason()
	s.Available = s.Reason == ""
	if c := a.cfg.Connect; c != nil {
		in := c.Internet()
		s.Enabled, s.Port, s.Active, s.PublicIP, s.LastError = in.Port > 0, in.Port, in.Active, in.PublicIP, in.LastError
		s.PublicCheck = in.PublicCheck
		s.Hostname = c.Hostname()
		if host, _, err := net.SplitHostPort(c.Status().Address); err == nil {
			s.LANIP = host
		}
	}
	if a.cfg.WebURL != nil {
		s.WebURL = a.cfg.WebURL()
	}
	s.AdminAvailable = a.adminAvailable()
	s.AdminEnabled = a.internetAdmin.Load() || a.cfg.VPS
	s.AdminChangeable = !a.cfg.VPS && !a.outside(r)
	s.VPS = a.cfg.VPS
	var err error
	s.OpenInvitations, s.OpenPasswordLinks, err = a.users.OpenLinks(ctx)
	return s, err
}

// writeInternetUnavailable writes 409 internet_unavailable with the reason.
func writeInternetUnavailable(w http.ResponseWriter, reason string) {
	writeJSON(w, http.StatusConflict, struct {
		apierr.Body
		Reason string `json:"reason"`
	}{apierr.Body{Message: "internet access is not available (" + reason + ")", Code: apierr.CodeInternetUnavailable}, reason})
}

// writeVPSFixed writes 409 vps_fixed: internet access and the admin
// screen from outside cannot be changed in VPS mode.
func writeVPSFixed(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, apierr.CodeVPSFixed, "this setting is fixed on a VPS: internet access and the admin screen from outside are always on")
}

// validInternetPort: 1–65535.
func (a *API) validInternetPort(port int) bool {
	return port >= 1 && port <= 65535
}

// getInternet: GET /admin/api/v1/internet.
func (a *API) getInternet(w http.ResponseWriter, r *http.Request) {
	s, err := a.internetState(r.Context(), r)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// putInternet: PUT /admin/api/v1/internet {enabled, port}. Only in Connect
// mode once Connect gave a LAN name; never in VPS mode (409 vps_fixed).
func (a *API) putInternet(w http.ResponseWriter, r *http.Request) {
	if a.cfg.VPS {
		writeVPSFixed(w)
		return
	}
	var b struct {
		Enabled bool `json:"enabled"`
		Port    int  `json:"port"`
	}
	if !decode(w, r, &b) {
		return
	}
	// Under the address lock: leaving Connect mode cannot slip in between
	// the check and storing the port.
	a.addrMu.Lock()
	defer a.addrMu.Unlock()
	if reason := a.internetReason(); reason != "" {
		writeInternetUnavailable(w, reason)
		return
	}
	port := 0
	if b.Enabled {
		if !a.validInternetPort(b.Port) {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidInternetPort, "port must be 1 to 65535")
			return
		}
		port = b.Port
	}
	// Before internet access goes off: a failed clear then leaves it on.
	if !b.Enabled {
		if err := a.clearInternetAdmin(r.Context()); err != nil {
			a.internal(w, err)
			return
		}
	}
	if err := a.cfg.Connect.SetInternetPort(r.Context(), port); err != nil {
		if errors.Is(err, connect.ErrNotRegistered) {
			writeInternetUnavailable(w, internetConnectNotReady)
		} else {
			a.internal(w, err)
		}
		return
	}
	a.getInternet(w, r)
}

// checkInternet: POST /admin/api/v1/internet/check {port}. Whether port
// is reachable from the internet (outside) and through the public
// address from here (loopback, which TVs at home need).
func (a *API) checkInternet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Port int `json:"port"`
	}
	if !decode(w, r, &b) {
		return
	}
	if reason := a.internetReason(); reason != "" {
		writeInternetUnavailable(w, reason)
		return
	}
	if !a.validInternetPort(b.Port) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidInternetPort, "port must be 1 to 65535")
		return
	}
	res, err := a.cfg.Connect.CheckReachability(r.Context(), b.Port)
	switch {
	case errors.Is(err, connect.ErrTooMany):
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, err.Error())
	case errors.Is(err, connect.ErrUnavailable):
		writeError(w, http.StatusBadGateway, apierr.CodeConnectUnreachable, err.Error())
	case errors.Is(err, connect.ErrNotRegistered):
		writeInternetUnavailable(w, internetConnectNotReady)
	case err != nil:
		a.internal(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"publicIp": res.PublicIP, "outside": res.Outside, "loopback": res.Loopback})
	}
}

// adminAvailable: the admin switch can be turned on: with an own address,
// and with Yomi Connect while an internet port is set.
func (a *API) adminAvailable() bool { return a.internetOn() }

// clearInternetAdmin turns the admin switch off (a.addrMu is locked or the
// caller is otherwise serialised with the other writers).
func (a *API) clearInternetAdmin(ctx context.Context) error {
	if _, err := a.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, internetAdminKey); err != nil {
		return err
	}
	a.internetAdmin.Store(false)
	return nil
}

// putInternetAdmin: PUT /admin/api/v1/internet/admin {enabled}. Only from
// the home network (403 admin_lan_only); never in VPS mode (409
// vps_fixed). Answers as GET /internet.
func (a *API) putInternetAdmin(w http.ResponseWriter, r *http.Request) {
	if a.cfg.VPS {
		writeVPSFixed(w)
		return
	}
	if a.outside(r) {
		writeError(w, http.StatusForbidden, apierr.CodeAdminLANOnly, "the admin screen switch can only be changed from the home network")
		return
	}
	var b struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &b) {
		return
	}
	a.addrMu.Lock()
	defer a.addrMu.Unlock()
	if b.Enabled {
		if !a.adminAvailable() {
			writeError(w, http.StatusConflict, apierr.CodeInternetAdminUnavailable, "turn on internet access first")
			return
		}
		if err := a.setSetting(r.Context(), internetAdminKey, "1"); err != nil {
			a.internal(w, err)
			return
		}
		a.internetAdmin.Store(true)
	} else if err := a.clearInternetAdmin(r.Context()); err != nil {
		a.internal(w, err)
		return
	}
	a.getInternet(w, r)
}

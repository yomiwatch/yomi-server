package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
)

// setupLinkInterval is how often watchSetupLink checks whether the https
// name works.
const setupLinkInterval = 10 * time.Second

// vpsAddressMode is the address mode in VPS mode: set up from the first
// start, as if the owner had chosen it. stored is the mode
// resolveAddressMode gave, customURL the effective custom URL. A custom
// URL gives custom, unless the owner switched back to Connect; otherwise
// connect (custom without a URL is not set up, and unset has no place on
// a VPS).
func vpsAddressMode(stored, customURL string) string {
	if stored != httpapi.AddressConnect && customURL != "" {
		return httpapi.AddressCustom
	}
	return httpapi.AddressConnect
}

// setupLink is the one-time setup link for base (an https base address
// without a trailing slash).
func setupLink(base, token string) string {
	return base + "/admin/?setup=" + token
}

// What the setup link waits for (setupState.Wait).
const (
	waitCertificate = "certificate" // the certificate for the Yomi Connect name
	waitReachable   = "reachable"   // Yomi Connect's check that this server answers from the internet
	waitUnsupported = "unsupported" // Yomi Connect is too old for VPS hosting (vps_unsupported)
)

// setupState is the base address for the setup link once it works
// (Ready), or what it still waits for: Wait, with the port and Connect's
// last check of the public address (PublicCheck; "" when not known) while
// it waits for that check.
type setupState struct {
	Base        string
	Ready       bool
	Wait        string
	Port        int
	PublicCheck string
}

// vpsSetupState is the base address for the setup link and whether it
// works yet: the custom URL (your own proxy provides https), otherwise
// the Yomi Connect name once the certificate is there and Connect
// confirmed the name points at this server.
func vpsSetupState(customURL, hostname string, port int, st connect.ConnectStatus, in connect.InternetStatus) setupState {
	if customURL != "" {
		return setupState{Base: strings.TrimSuffix(customURL, "/"), Ready: true}
	}
	switch {
	case st.LastError == connect.ErrCodeVPSUnsupported:
		return setupState{Wait: waitUnsupported}
	case hostname == "" || st.CertificateExpiresAt == nil:
		return setupState{Wait: waitCertificate}
	case !in.Active:
		check := in.PublicCheck
		if check == "ok" {
			check = ""
		}
		return setupState{Wait: waitReachable, Port: port, PublicCheck: check}
	}
	return setupState{Base: httpsURL(hostname, port), Ready: true}
}

// watchSetupLink logs the one-time setup link once the https name works,
// checking state every interval. Until then it logs what it waits for,
// once per change: the certificate; Yomi Connect's check that this server
// answers from the internet (with the port, and the result of that check
// once known); or an older Yomi Connect that does not support VPS
// hosting. It stops after logging the link, as soon as there is no token
// (an administrator exists, or not in VPS mode), or when ctx is
// cancelled. The token appears in no other log line.
func watchSetupLink(ctx context.Context, log *slog.Logger, state func() setupState, token func() string, interval time.Duration) {
	var t *time.Ticker
	var last setupState
	for {
		tok := token()
		if tok == "" {
			return
		}
		st := state()
		if st.Ready {
			log.Info("setup link (valid until the first administrator exists)", "url", setupLink(st.Base, tok))
			return
		}
		if st != last {
			last = st
			logSetupWait(log, st)
		}
		if t == nil {
			t = time.NewTicker(interval)
			defer t.Stop()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// logSetupWait logs what the setup link waits for.
func logSetupWait(log *slog.Logger, st setupState) {
	switch st.Wait {
	case waitCertificate:
		log.Info("waiting for the certificate before showing the setup link")
	case waitReachable:
		attrs := []any{"port", st.Port}
		if st.PublicCheck != "" {
			attrs = append(attrs, "publicCheck", st.PublicCheck,
				"hint", fmt.Sprintf("open port %d (TCP) in the provider's firewall", st.Port))
		}
		log.Info("certificate obtained; waiting for Yomi Connect to reach this server from the internet before showing the setup link", attrs...)
	case waitUnsupported:
		log.Warn("Yomi Connect does not support VPS hosting yet; the setup link cannot be shown until it does (or use an SSH tunnel)",
			"code", connect.ErrCodeVPSUnsupported)
	}
}

package main

import (
	"context"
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

// vpsSetupBase is the base address for the setup link and whether it
// works yet: the custom URL (your own proxy provides https), otherwise
// the Yomi Connect name once the certificate is there and Connect
// confirmed the name points at this server.
func vpsSetupBase(customURL, hostname string, port int, st connect.ConnectStatus, in connect.InternetStatus) (string, bool) {
	if customURL != "" {
		return strings.TrimSuffix(customURL, "/"), true
	}
	if hostname == "" || st.CertificateExpiresAt == nil || !in.Active {
		return "", false
	}
	return httpsURL(hostname, port), true
}

// watchSetupLink logs the one-time setup link once the https name works
// (ready), checking every interval: first, once, that it waits for the
// certificate, then the link. It stops after logging the link, as soon
// as there is no token (an administrator exists, or not in VPS mode),
// or when ctx is cancelled. The token appears in no other log line.
func watchSetupLink(ctx context.Context, log *slog.Logger, ready func() (base string, ok bool), token func() string, interval time.Duration) {
	var t *time.Ticker
	waiting := false
	for {
		tok := token()
		if tok == "" {
			return
		}
		if base, ok := ready(); ok {
			log.Info("setup link (valid until the first administrator exists)", "url", setupLink(base, tok))
			return
		}
		if !waiting {
			log.Info("waiting for the certificate before showing the setup link")
			waiting = true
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

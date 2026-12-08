package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/yomiwatch/yomi-server/internal/lanannounce"
)

// announceInterval is how often watchAnnouncement checks whether what to
// announce has changed.
const announceInterval = 10 * time.Second

// announcement is what the server announces on the local network: the
// instance name (the server name), the https address and the https port.
type announcement struct {
	Name string
	URL  string
	Port int
}

// wantAnnouncement is what to announce, or false when nothing: the setting
// is off, this is a VPS (not on a home network), or there is no web address
// yet.
func wantAnnouncement(enabled, vps bool, name, webURL string, port int) (announcement, bool) {
	if !enabled || vps || webURL == "" {
		return announcement{}, false
	}
	return announcement{Name: name, URL: webURL, Port: port}, true
}

// txt is the TXT record of the announcement: the address and the version of
// this record, nothing else.
func (a announcement) txt() []string {
	return []string{"url=" + a.URL, "v=1"}
}

// maxTXTString is the longest "key=value" string a TXT record can hold (one
// length byte). A custom URL can be longer: host up to 253 bytes plus port.
const maxTXTString = 255

// check reports an announcement whose TXT strings do not fit a TXT record.
func (a announcement) check() error {
	for _, s := range a.txt() {
		if len(s) > maxTXTString {
			return fmt.Errorf("TXT string %q... is %d bytes, over the limit of %d", s[:8], len(s), maxTXTString)
		}
	}
	return nil
}

// responder announces one announcement at a time on the local network.
// Announce replaces what was announced before.
type responder interface {
	Announce(announcement) error
	Withdraw()
}

// lanResponder is the real responder: Bonjour through lanannounce.
type lanResponder struct{ *lanannounce.Responder }

func (r lanResponder) Announce(a announcement) error {
	if err := a.check(); err != nil {
		return err // reported once by watchAnnouncement; nothing is announced
	}
	return r.Responder.Announce(a.Name, a.URL, a.Port, a.txt())
}

// watchAnnouncement keeps r in step with want, checking at once and then
// every interval. It acts only when the value differs from what it last
// applied successfully. After an error it tries again on the next tick and
// logs only the first error after a success. When nothing is wanted any
// more, and when ctx is cancelled, it withdraws what it announced.
func watchAnnouncement(ctx context.Context, log *slog.Logger, want func() (announcement, bool), r responder, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	var applied *announcement // what was last announced successfully; nil after a failure
	live := false             // something may still be announced: set by a successful Announce, cleared by Withdraw
	failed := false
	for {
		if ctx.Err() != nil {
			// Checked here, not only in the select: a tick that is ready
			// together with ctx.Done may win the select.
			if live {
				r.Withdraw()
			}
			return
		}
		if a, ok := want(); !ok {
			if live {
				r.Withdraw()
				live = false
			}
			applied = nil
			failed = false
		} else if applied == nil || *applied != a {
			if err := r.Announce(a); err != nil {
				if !failed {
					log.Warn("could not announce this server on the local network", "err", err)
				}
				failed = true
				// What was announced before may be gone; try again with
				// whatever is wanted on the next tick.
				applied = nil
			} else {
				applied = &a
				live = true
				failed = false
			}
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

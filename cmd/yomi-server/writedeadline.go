package main

import (
	"net/http"
	"strings"
	"time"
)

// Write deadlines per request (writeWithin); variables for tests.
var (
	writeTimeout = 2 * time.Minute
	// longWriteTimeout: streams (an HLS segment to a slow viewer, a
	// subtitle that waits for its conversion of up to 15 minutes) and the
	// admin API (the hardware test, searches at subtitle providers).
	longWriteTimeout = 20 * time.Minute
)

// writeWithin gives every request a write deadline, so a client that reads
// its answer very slowly (or not at all) cannot hold a connection and its
// goroutine for ever. The servers have no WriteTimeout, which would be one
// limit for all: too short for streams, too long for the rest. Every
// request sets its own, so one never carries over to the next request on
// the same connection.
func writeWithin(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := writeTimeout
		if longWrite(r.URL.Path) {
			d = longWriteTimeout
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
		h.ServeHTTP(w, r)
	})
}

func longWrite(p string) bool {
	return strings.HasPrefix(p, "/api/v1/stream/") || strings.HasPrefix(p, "/admin/api/")
}

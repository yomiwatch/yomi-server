package main

import (
	"bytes"
	"io"
	"net/http"
	"time"
)

// maxRequestBody is the largest request body the API reads (the API's own
// JSON limit refuses more; one byte over is kept so it still sees that).
const maxRequestBody = 1 << 20

// bodyReadTimeout bounds reading a request body; a variable for tests.
var bodyReadTimeout = 30 * time.Second

// readBodyWithin reads a request's body completely, within bodyReadTimeout,
// before the handler runs. The servers have no ReadTimeout (it would also
// end long streams and subtitle waits), so without this a client could
// keep a connection and its goroutine forever by sending a body very
// slowly. After a complete body the read deadline is lifted again, so the
// handler may take as long as it needs. A body that does not arrive in time
// gets 408 and the connection is closed.
func readBodyWithin(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
			h.ServeHTTP(w, r)
			return
		}
		rc := http.NewResponseController(w)
		deadline := rc.SetReadDeadline(time.Now().Add(bodyReadTimeout)) == nil
		b, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody+1))
		if err != nil {
			w.Header().Set("Connection", "close")
			http.Error(w, "request body not received in time", http.StatusRequestTimeout)
			return
		}
		// A body over the limit keeps the deadline: the handler refuses it
		// right away, and the server's discarding of the rest stays bounded.
		if deadline && len(b) <= maxRequestBody {
			_ = rc.SetReadDeadline(time.Time{})
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		h.ServeHTTP(w, r)
	})
}

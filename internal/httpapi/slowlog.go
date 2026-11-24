package httpapi

import (
	"io"
	"net/http"
	"strings"
	"time"
)

// slowRequestAfter: requests that take longer are logged ("slow request").
var slowRequestAfter = 500 * time.Millisecond

// expectedSlowAfter is the threshold of the routes in expectedSlow.
var expectedSlowAfter = 10 * time.Second

// expectedSlow are routes that are slow by design: hashing a password
// (setup, sign-in, password changes, new administrators), the hardware
// test, and starting playback or selecting a profile with a PIN (waiting
// for ffmpeg, hashing the PIN).
var expectedSlow = map[string]bool{
	"POST /admin/api/v1/setup":                      true,
	"POST /admin/api/v1/login":                      true,
	"PUT /admin/api/v1/me/password":                 true,
	"POST /admin/api/v1/admins":                     true,
	"POST /admin/api/v1/admins/{id}/reset-password": true,
	"POST /admin/api/v1/hardware/test":              true,
	"POST /api/v1/play":                             true,
	"POST /api/v1/profiles/{id}/select":             true,
}

// slowThreshold is how long a request on route may take before it is logged.
func slowThreshold(route string) time.Duration {
	if expectedSlow[route] {
		return expectedSlowAfter
	}
	return slowRequestAfter
}

// statusRecorder remembers the status code a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// ReadFrom keeps the server's sendfile path for files (HLS segments).
func (s *statusRecorder) ReadFrom(src io.Reader) (int64, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return io.Copy(s.ResponseWriter, src)
}

// Flush passes flushes on (a type assertion on http.Flusher sees this).
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the connection (Flush,
// deadlines) through the recorder.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// logSlow logs every request that takes longer than slowRequestAfter with
// its route (the mux pattern, e.g. "GET /admin/api/v1/status"), path,
// status and duration, so a slow page shows up in the container log.
// Routes that are slow by design have their own threshold (expectedSlow).
// Streams, subtitles and images are left out: their time is mostly the
// transfer.
func (a *API) logSlow(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		d := time.Since(start)
		route := r.Pattern // set by the ServeMux on this request
		if route == "" {
			route = r.Method + " (no route)"
		}
		if d <= slowThreshold(route) {
			return
		}
		for _, skip := range []string{"/api/v1/stream/", "/api/v1/subtitles/", "/api/v1/images/"} {
			// The path too: a stream or subtitle path carries a token.
			if strings.Contains(route, skip) || strings.HasPrefix(r.URL.Path, skip) {
				return
			}
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		a.log.Warn("slow request", "route", route, "method", r.Method, "path", r.URL.Path,
			"status", status, "ms", d.Milliseconds())
	})
}

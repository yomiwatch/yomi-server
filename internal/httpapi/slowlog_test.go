package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) lines() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(s.b.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func slowLines(b *syncBuffer) []map[string]any {
	var out []map[string]any
	for _, m := range b.lines() {
		if m["msg"] == "slow request" {
			out = append(out, m)
		}
	}
	return out
}

// TestSlowRequestsLogged: a request slower than slowRequestAfter is logged
// with its route (the pattern, not the path with ids), so the container
// log shows which page was slow; quick requests are not logged.
func TestSlowRequestsLogged(t *testing.T) {
	var logs syncBuffer
	e := newEnv(t, func(c *Config) { c.Logger = slog.New(slog.NewJSONHandler(&logs, nil)) })
	e.status()
	if l := slowLines(&logs); len(l) != 0 {
		t.Fatalf("quick request logged: %v", l)
	}

	old := slowRequestAfter
	slowRequestAfter = -time.Nanosecond // every request is slow
	t.Cleanup(func() { slowRequestAfter = old })
	e.status()
	e.adminDo("GET", "/libraries/12345/x", nil) // unknown path: still logged, as the catch-all
	_, sesTok, _ := e.tvSession()
	e.do(e.tv, "GET", "/api/v1/home", nil, withBearer(sesTok))

	byRoute := map[string]map[string]any{}
	for _, m := range slowLines(&logs) {
		r, _ := m["route"].(string)
		byRoute[r] = m
	}
	st, ok := byRoute["GET /admin/api/v1/status"]
	if !ok {
		t.Fatalf("no slow-request line for /status; got %v", byRoute)
	}
	if st["status"] != float64(200) || st["ms"] == nil || st["path"] != "/admin/api/v1/status" {
		t.Fatalf("status line = %v", st)
	}
	if _, ok := byRoute["GET /api/v1/home"]; !ok {
		t.Fatalf("no slow-request line for the TV home; got %v", byRoute)
	}
}

// TestExpectedSlowRoutesHaveTheirOwnThreshold: hashing a password, the
// hardware test and starting playback are slow by design; they are only
// logged beyond expectedSlowAfter, so they do not drown the real problems.
func TestExpectedSlowRoutesHaveTheirOwnThreshold(t *testing.T) {
	var logs syncBuffer
	e := newEnv(t, func(c *Config) { c.Logger = slog.New(slog.NewJSONHandler(&logs, nil)) })
	e.setupAdmin()
	old, oldExp := slowRequestAfter, expectedSlowAfter
	slowRequestAfter = -time.Nanosecond
	t.Cleanup(func() { slowRequestAfter, expectedSlowAfter = old, oldExp })

	e.login("admin", "secret-password", false)
	e.adminDo("POST", "/hardware/test", map[string]any{})
	e.status()
	routes := map[string]bool{}
	for _, m := range slowLines(&logs) {
		routes[m["route"].(string)] = true
	}
	if routes["POST /admin/api/v1/login"] || routes["POST /admin/api/v1/hardware/test"] {
		t.Fatalf("expected-slow route logged below its threshold: %v", routes)
	}
	if !routes["GET /admin/api/v1/status"] {
		t.Fatalf("status not logged: %v", routes)
	}

	expectedSlowAfter = -time.Nanosecond
	e.login("admin", "secret-password", false)
	found := false
	for _, m := range slowLines(&logs) {
		found = found || m["route"] == "POST /admin/api/v1/login"
	}
	if !found {
		t.Fatal("login beyond its own threshold not logged")
	}
}

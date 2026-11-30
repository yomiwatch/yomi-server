package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/connect"
)

func TestVPSAddressMode(t *testing.T) {
	cases := []struct{ stored, customURL, want string }{
		{"unset", "", "connect"},
		{"unset", "https://x.example", "custom"},
		{"connect", "", "connect"},
		{"custom", "https://x.example", "custom"},
		{"custom", "", "connect"},                   // custom without a URL is not set up
		{"connect", "https://x.example", "connect"}, // the owner switched back to Connect
	}
	for _, c := range cases {
		if got := vpsAddressMode(c.stored, c.customURL); got != c.want {
			t.Errorf("vpsAddressMode(%q, %q) = %q, want %q", c.stored, c.customURL, got, c.want)
		}
	}
}

func TestSetupLink(t *testing.T) {
	if got, want := setupLink("https://abc.yomi.direct:8098", "T"), "https://abc.yomi.direct:8098/admin/?setup=T"; got != want {
		t.Fatalf("setupLink = %q, want %q", got, want)
	}
}

// syncBuffer is a bytes.Buffer safe for the watcher goroutine and the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

const (
	waitingLine = "waiting for the certificate before showing the setup link"
	linkLine    = "setup link (valid until the first administrator exists)"
)

func TestWatchSetupLinkWaitsForReady(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	var calls atomic.Int32
	ready := func() (string, bool) {
		if calls.Add(1) < 2 {
			return "", false
		}
		return "https://abc.yomi.direct:8098", true
	}
	done := make(chan struct{})
	go func() {
		watchSetupLink(context.Background(), log, ready, func() string { return "T" }, time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watchSetupLink did not return after logging the link")
	}
	out := logs.String()
	if n := strings.Count(out, waitingLine); n != 1 {
		t.Errorf("waiting line %d times, want 1:\n%s", n, out)
	}
	if n := strings.Count(out, linkLine); n != 1 {
		t.Errorf("link line %d times, want 1:\n%s", n, out)
	}
	if !strings.Contains(out, `"url":"https://abc.yomi.direct:8098/admin/?setup=T"`) {
		t.Errorf("no url attribute with the link:\n%s", out)
	}
}

func TestWatchSetupLinkReadyAtOnce(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	watchSetupLink(context.Background(), log, func() (string, bool) { return "https://x.example", true },
		func() string { return "T" }, time.Hour)
	out := logs.String()
	if strings.Contains(out, waitingLine) {
		t.Errorf("waiting line while ready:\n%s", out)
	}
	if strings.Count(out, linkLine) != 1 || !strings.Contains(out, "https://x.example/admin/?setup=T") {
		t.Errorf("link line missing:\n%s", out)
	}
}

func TestWatchSetupLinkStopsWithoutToken(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	var tok atomic.Value
	tok.Store("T")
	var calls atomic.Int32
	ready := func() (string, bool) {
		if calls.Add(1) == 3 {
			tok.Store("") // the first administrator was created meanwhile
		}
		return "", false
	}
	done := make(chan struct{})
	go func() {
		watchSetupLink(context.Background(), log, ready, func() string { return tok.Load().(string) }, time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watchSetupLink did not stop once the token was gone")
	}
	out := logs.String()
	if strings.Contains(out, linkLine) {
		t.Errorf("link logged without a token:\n%s", out)
	}
	if n := strings.Count(out, waitingLine); n != 1 {
		t.Errorf("waiting line %d times, want 1:\n%s", n, out)
	}
}

func TestWatchSetupLinkNoTokenLogsNothing(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	watchSetupLink(context.Background(), log, func() (string, bool) { return "https://x.example", true },
		func() string { return "" }, time.Hour)
	if out := logs.String(); out != "" {
		t.Errorf("logged without a token:\n%s", out)
	}
}

func TestWatchSetupLinkStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	done := make(chan struct{})
	go func() {
		watchSetupLink(ctx, log, func() (string, bool) { return "", false }, func() string { return "T" }, time.Hour)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watchSetupLink did not stop with the context")
	}
	if strings.Contains(logs.String(), "setup=T") || strings.Contains(logs.String(), `"T"`) {
		t.Errorf("token logged while not ready:\n%s", logs.String())
	}
}

func TestVPSSetupBase(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	cert := connect.ConnectStatus{CertificateExpiresAt: &exp}
	active := connect.InternetStatus{Active: true}
	cases := []struct {
		name      string
		customURL string
		hostname  string
		st        connect.ConnectStatus
		in        connect.InternetStatus
		want      string
		ok        bool
	}{
		{"custom URL", "https://yomi.example.com/", "", connect.ConnectStatus{}, connect.InternetStatus{}, "https://yomi.example.com", true},
		{"no certificate", "", "abc.yomi.direct", connect.ConnectStatus{}, active, "", false},
		{"name not active", "", "abc.yomi.direct", cert, connect.InternetStatus{}, "", false},
		{"no name", "", "", cert, active, "", false},
		{"ready", "", "abc.yomi.direct", cert, active, "https://abc.yomi.direct:8098", true},
	}
	for _, c := range cases {
		got, ok := vpsSetupBase(c.customURL, c.hostname, 8098, c.st, c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q, %v; want %q, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

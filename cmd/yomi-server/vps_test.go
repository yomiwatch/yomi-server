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
	waitingLine     = "waiting for the certificate before showing the setup link"
	linkLine        = "setup link (valid until the first administrator exists)"
	reachLine       = "certificate obtained; waiting for Yomi Connect to reach this server from the internet"
	unsupportedLine = "Yomi Connect does not support VPS hosting yet"
)

func TestWatchSetupLinkWaitsForReady(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	var calls atomic.Int32
	ready := func() setupState {
		if calls.Add(1) < 2 {
			return setupState{Wait: waitCertificate}
		}
		return setupState{Base: "https://abc.yomi.direct:8098", Ready: true}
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
	watchSetupLink(context.Background(), log, func() setupState { return setupState{Base: "https://x.example", Ready: true} },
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
	ready := func() setupState {
		if calls.Add(1) == 3 {
			tok.Store("") // the first administrator was created meanwhile
		}
		return setupState{Wait: waitCertificate}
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
	watchSetupLink(context.Background(), log, func() setupState { return setupState{Base: "https://x.example", Ready: true} },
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
		watchSetupLink(ctx, log, func() setupState { return setupState{Wait: waitCertificate} }, func() string { return "T" }, time.Hour)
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

func TestVPSSetupState(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	cert := connect.ConnectStatus{CertificateExpiresAt: &exp}
	active := connect.InternetStatus{Active: true}
	cases := []struct {
		name      string
		customURL string
		hostname  string
		st        connect.ConnectStatus
		in        connect.InternetStatus
		want      setupState
	}{
		{"custom URL", "https://yomi.example.com/", "", connect.ConnectStatus{}, connect.InternetStatus{}, setupState{Base: "https://yomi.example.com", Ready: true}},
		{"no certificate", "", "abc.yomi.direct", connect.ConnectStatus{}, active, setupState{Wait: waitCertificate}},
		{"name not active", "", "abc.yomi.direct", cert, connect.InternetStatus{}, setupState{Wait: waitReachable, Port: 8098}},
		{"name not active, check failed", "", "abc.yomi.direct", cert, connect.InternetStatus{PublicCheck: "timeout"}, setupState{Wait: waitReachable, Port: 8098, PublicCheck: "timeout"}},
		{"no name", "", "", cert, active, setupState{Wait: waitCertificate}},
		{"old Connect", "", "abc.yomi.direct", connect.ConnectStatus{LastError: connect.ErrCodeVPSUnsupported}, connect.InternetStatus{}, setupState{Wait: waitUnsupported}},
		{"ready", "", "abc.yomi.direct", cert, active, setupState{Base: "https://abc.yomi.direct:8098", Ready: true}},
	}
	for _, c := range cases {
		if got := vpsSetupState(c.customURL, c.hostname, 8098, c.st, c.in); got != c.want {
			t.Errorf("%s: got %+v; want %+v", c.name, got, c.want)
		}
	}
}

// Each waiting state is logged once, when it starts; a new result of
// Connect's check is logged again, with the hint about the firewall.
func TestWatchSetupLinkLogsEachStateOnce(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	states := []setupState{
		{Wait: waitCertificate},
		{Wait: waitCertificate},
		{Wait: waitReachable, Port: 8098},
		{Wait: waitReachable, Port: 8098, PublicCheck: "timeout"},
		{Wait: waitReachable, Port: 8098, PublicCheck: "timeout"},
		{Wait: waitUnsupported},
		{Wait: waitUnsupported},
		{Base: "https://abc.yomi.direct:8098", Ready: true},
	}
	var calls atomic.Int32
	ready := func() setupState { return states[min(int(calls.Add(1))-1, len(states)-1)] }
	watchSetupLink(context.Background(), log, ready, func() string { return "T" }, time.Millisecond)
	out := logs.String()
	for _, c := range []struct {
		line string
		n    int
	}{
		{waitingLine, 1},
		{reachLine, 2},
		{`"publicCheck":"timeout"`, 1},
		{"firewall", 1},
		{unsupportedLine, 1},
		{linkLine, 1},
	} {
		if got := strings.Count(out, c.line); got != c.n {
			t.Errorf("%q %d times, want %d:\n%s", c.line, got, c.n, out)
		}
	}
	if !strings.Contains(out, `"port":8098`) {
		t.Errorf("no port in the reachability line:\n%s", out)
	}
}

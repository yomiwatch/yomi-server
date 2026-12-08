package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWantAnnouncement(t *testing.T) {
	const url = "https://k7qm28.yomi.direct:8098"
	tests := []struct {
		name         string
		enabled, vps bool
		webURL       string
		want         announcement
		wantOK       bool
	}{
		{"enabled", true, false, url, announcement{Name: "Thuis", URL: url, Port: 8098}, true},
		{"disabled", false, false, url, announcement{}, false},
		{"vps", true, true, url, announcement{}, false},
		{"empty url", true, false, "", announcement{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := wantAnnouncement(tt.enabled, tt.vps, "Thuis", tt.webURL, 8098)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("got (%v, %v), want (%v, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestAnnouncementTXT(t *testing.T) {
	a := announcement{Name: "Thuis", URL: "https://k7qm28.yomi.direct:8098", Port: 8098}
	want := []string{"url=https://k7qm28.yomi.direct:8098", "v=1"}
	if got := a.txt(); !reflect.DeepEqual(got, want) {
		t.Errorf("txt() = %v, want %v", got, want)
	}
}

// fakeResponder records its calls; err, when set, makes Announce fail.
type fakeResponder struct {
	calls []string
	err   error
	// failName, when set, makes Announce fail for that name only.
	failName string
}

func (f *fakeResponder) Announce(a announcement) error {
	f.calls = append(f.calls, "Announce("+a.Name+")")
	if f.failName != "" && a.Name == f.failName {
		return errors.New("failed")
	}
	return f.err
}

func (f *fakeResponder) Withdraw() { f.calls = append(f.calls, "Withdraw()") }

// steppedWant returns the values in order, one per call, then repeats the
// last one extra more times. It cancels ctx on the final call, so the loop
// ends without sleeping and hoping: len(steps)+extra calls in total.
func steppedWant(cancel context.CancelFunc, steps []*announcement, extra int) func() (announcement, bool) {
	i := 0
	return func() (announcement, bool) {
		idx := i
		i++
		if idx >= len(steps)+extra-1 {
			cancel()
		}
		if idx >= len(steps) {
			idx = len(steps) - 1
		}
		if steps[idx] == nil {
			return announcement{}, false
		}
		return *steps[idx], true
	}
}

func TestWatchAnnouncementFollowsChanges(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	thuis := &announcement{Name: "Thuis", URL: "https://a.yomi.direct:1", Port: 1}
	huis := &announcement{Name: "Huis", URL: "https://a.yomi.direct:1", Port: 1}
	// Thuis, Thuis (unchanged), Huis, Huis (unchanged), off, off (unchanged).
	steps := []*announcement{thuis, thuis, huis, huis, nil, nil}
	r := &fakeResponder{}
	watchAnnouncement(ctx, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), steppedWant(cancel, steps, 1), r, time.Millisecond)
	want := []string{"Announce(Thuis)", "Announce(Huis)", "Withdraw()"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %v, want %v", r.calls, want)
	}
}

func TestWatchAnnouncementWithdrawsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &announcement{Name: "Thuis", URL: "https://a.yomi.direct:1", Port: 1}
	r := &fakeResponder{}
	watchAnnouncement(ctx, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), steppedWant(cancel, []*announcement{a}, 3), r, time.Millisecond)
	want := []string{"Announce(Thuis)", "Withdraw()"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %v, want %v", r.calls, want)
	}
}

func TestWatchAnnouncementLogsFailureOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &announcement{Name: "Thuis", URL: "https://a.yomi.direct:1", Port: 1}
	var buf bytes.Buffer
	r := &fakeResponder{err: errors.New("address already in use")}
	watchAnnouncement(ctx, slog.New(slog.NewTextHandler(&buf, nil)), steppedWant(cancel, []*announcement{a}, 4), r, time.Millisecond)
	if n := strings.Count(buf.String(), "level=WARN"); n != 1 {
		t.Errorf("%d warnings, want 1:\n%s", n, buf.String())
	}
	if len(r.calls) != 5 {
		t.Errorf("%d Announce calls, want 5 (one per tick): %v", len(r.calls), r.calls)
	}
	for _, c := range r.calls {
		if c != "Announce(Thuis)" {
			t.Errorf("unexpected call %s", c)
		}
	}
}

func TestWatchAnnouncementRetriesOldValueAfterFailedSwitch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &announcement{Name: "A", URL: "https://a.yomi.direct:1", Port: 1}
	b := &announcement{Name: "B", URL: "https://a.yomi.direct:1", Port: 1}
	r := &fakeResponder{failName: "B"}
	watchAnnouncement(ctx, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), steppedWant(cancel, []*announcement{a, b, a}, 0), r, time.Millisecond)
	want := []string{"Announce(A)", "Announce(B)", "Announce(A)", "Withdraw()"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %v, want %v", r.calls, want)
	}
}

func TestWatchAnnouncementWithdrawsAfterFailedSwitch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &announcement{Name: "A", URL: "https://a.yomi.direct:1", Port: 1}
	b := &announcement{Name: "B", URL: "https://a.yomi.direct:1", Port: 1}
	r := &fakeResponder{failName: "B"}
	watchAnnouncement(ctx, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), steppedWant(cancel, []*announcement{a, b, nil}, 0), r, time.Millisecond)
	want := []string{"Announce(A)", "Announce(B)", "Withdraw()"}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %v, want %v", r.calls, want)
	}
}

func TestAnnouncementCheckTXTLength(t *testing.T) {
	long := "https://" + strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 50) + ".example:8443"
	if err := (announcement{Name: "x", URL: "https://home.example", Port: 443}).check(); err != nil {
		t.Fatalf("short URL: %v", err)
	}
	if err := (announcement{Name: "x", URL: long, Port: 443}).check(); err == nil {
		t.Fatalf("URL of %d bytes: want an error", len(long))
	}
	exact := "https://" + strings.Repeat("a", 255-len("url=https://"))
	if err := (announcement{URL: exact}).check(); err != nil {
		t.Fatalf("exactly 255 bytes: %v", err)
	}
}

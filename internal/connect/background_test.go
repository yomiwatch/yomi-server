package connect

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
)

// StartBackground returns at once (even when Yomi Connect hangs), makes
// TLSConfig usable right away, registers in the background, and Wait
// returns once ctx is cancelled.
func TestStartBackground(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	release := make(chan struct{})
	e.fake.set(func(f *fakeConnect) { f.hold = release })
	s := e.service(Options{})
	var managed []string
	var mmu sync.Mutex
	s.manage = func(_ context.Context, _ *certmagic.Config, names []string) error {
		mmu.Lock()
		managed = append(managed, names...)
		mmu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	start := time.Now()
	if err := s.StartBackground(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second { // generous: the machine may be loaded
		t.Fatalf("StartBackground took %v", d)
	}
	if st := s.Status(); st.Registered || st.LastError != "" {
		t.Fatalf("status while starting = %+v", st)
	}
	if _, err := s.TLSConfig(ctx); err != nil {
		t.Fatalf("TLSConfig after StartBackground: %v", err)
	}
	close(release)
	waitFor(t, "registration", func() bool { return s.Status().Registered })
	waitFor(t, "certificate management", func() bool {
		mmu.Lock()
		defer mmu.Unlock()
		return slices.Equal(managed, []string{"srv1.s.yomi.watch", "*.srv1.s.yomi.watch"})
	})
	cancel()
	done := make(chan struct{})
	go func() { s.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Wait did not return after cancel")
	}
}

func TestStartBackgroundLocalError(t *testing.T) {
	e := newEnv(t)
	e.cfg.ConfigDir = "/dev/null/does-not-exist"
	if err := e.service(Options{}).StartBackground(t.Context()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestStoredID(t *testing.T) {
	dir := t.TempDir()
	if id, err := StoredID(dir); err != nil || id != "" {
		t.Fatalf("fresh: %q, %v", id, err)
	}
	if err := saveIdentity(dir, identity{id: "srv9"}); err != nil {
		t.Fatal(err)
	}
	if id, err := StoredID(dir); err != nil || id != "srv9" {
		t.Fatalf("stored: %q, %v", id, err)
	}
}

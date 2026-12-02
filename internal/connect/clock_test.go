package connect

import (
	"crypto/ed25519"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
)

// skewedClock is time.Now plus an offset that a test can change.
type skewedClock struct{ off atomic.Int64 }

func (c *skewedClock) now() time.Time      { return time.Now().Add(time.Duration(c.off.Load())) }
func (c *skewedClock) set(d time.Duration) { c.off.Store(int64(d)) }

// Connect refuses signatures from a clock that is more than
// protocol.MaxClockSkew off with invalid_signature; the status then says
// the clock is wrong, and by how much.
func TestWrongClockIsReported(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	var clk skewedClock
	s := e.service(Options{Now: clk.now, RetryMin: time.Hour})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "address", func() bool { return len(e.fake.snapshot().addresses) == 1 })

	for _, off := range []time.Duration{7 * time.Minute, -2 * time.Hour} {
		clk.set(off)
		if err := s.refreshConfig(t.Context()); err == nil {
			t.Fatalf("%v: expected an error", off)
		}
		st := s.Status()
		if st.LastError != ErrCodeClock || st.LastErrorDetail != protocol.CodeInvalidSignature {
			t.Fatalf("%v: %q / %q", off, st.LastError, st.LastErrorDetail)
		}
		if d := st.ClockOffset - off; d < -2*time.Second || d > 2*time.Second {
			t.Fatalf("clock offset %v, want about %v", st.ClockOffset, off)
		}
	}

	// A clock that is off, but within what Connect accepts, is no error.
	clk.set(2 * time.Minute)
	if err := s.refreshConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.LastError != "" || st.ClockOffset != 0 {
		t.Fatalf("after fixing the clock: %q, %v", st.LastError, st.ClockOffset)
	}

	// invalid_signature with a right clock stays an ordinary failure.
	e.fake.set(func(f *fakeConnect) { f.pub = nil })
	clk.set(0)
	s.refreshConfig(t.Context())
	if st := s.Status(); st.LastError != ErrCodeConfig || st.ClockOffset != 0 {
		t.Fatalf("right clock: %q, %v", st.LastError, st.ClockOffset)
	}
}

// A wrong clock never counts as Connect having removed the registration,
// also for one that never got an address.
func TestWrongClockKeepsRegistration(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	writeIdentity(t, e.cfg.ConfigDir, `{"id":"srv1","addressSet":false}`)
	priv, _, err := LoadOrCreateIdentity(e.cfg.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeConnect) { f.pub = priv.Public().(ed25519.PublicKey) })
	var clk skewedClock
	clk.set(10 * time.Minute)
	s := e.service(Options{Now: clk.now})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "refusals", func() bool { return e.fake.snapshot().rejected >= 2*rejectLimit })
	if n := e.fake.snapshot().registers; n != 0 {
		t.Fatalf("registered again (%d)", n)
	}
	if id, _ := StoredID(e.cfg.ConfigDir); id != "srv1" {
		t.Fatalf("stored id %q", id)
	}
	if st := s.Status(); st.LastError != ErrCodeClock {
		t.Fatalf("status %q", st.LastError)
	}
}

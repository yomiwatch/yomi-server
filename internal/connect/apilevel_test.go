package connect

import (
	"strconv"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/compat"
)

// Signed calls carry the API level, so Connect can refuse a server that is
// too old; its refusal shows as the server_too_old error, until a call works.
func TestAPILevelSentAndServerTooOld(t *testing.T) {
	e := newEnv(t)
	e.cfg.AdvertiseIP = "10.0.0.2"
	s := e.service(Options{RetryMin: time.Hour})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "address", func() bool { return len(e.fake.snapshot().addresses) == 1 })
	var level string
	e.fake.set(func(f *fakeConnect) { level = f.level })
	if level != strconv.Itoa(compat.APILevel) {
		t.Fatalf("level header %q, want %d", level, compat.APILevel)
	}

	e.fake.set(func(f *fakeConnect) { f.tooOld = true })
	if err := s.refreshConfig(t.Context()); err == nil {
		t.Fatal("expected an error")
	}
	if st := s.Status(); st.LastError != ErrCodeServerTooOld {
		t.Fatalf("last error %q", st.LastError)
	}

	e.fake.set(func(f *fakeConnect) { f.tooOld = false })
	if err := s.refreshConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.LastError != "" {
		t.Fatalf("after success: %q", st.LastError)
	}
}

package auth

import (
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTest(t *testing.T) (*Service, *sql.DB, *clock) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)}
	return New(d, c.now), d, c
}

// pairDevice pairs a device via a local code and returns the token.
func pairDevice(t *testing.T, s *Service, name string) (string, int64) {
	t.Helper()
	ctx := t.Context()
	code, _, err := s.RequestLocalCode(ctx, name, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, code, PairingTarget{HouseholdID: 1}); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Exchange(ctx, code, name, "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.AuthenticateToken(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	return tok, id.DeviceID
}

func addProfile(t *testing.T, d *sql.DB, name string) int64 {
	t.Helper()
	r, err := d.Exec(`INSERT INTO profiles(name) VALUES(?)`, name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

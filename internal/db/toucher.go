package db

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"
)

// touchTimeout bounds one background touch (the writer may be busy).
const touchTimeout = 30 * time.Second

// Toucher runs small best-effort writes, such as last-seen updates, in the
// background, so a read request never waits for the single writer
// connection. At most one write per key is pending; a Touch for a key that
// is still pending is dropped. A failed write is logged at debug level: the
// next Touch tries again.
type Toucher struct {
	db  *sql.DB
	log *slog.Logger

	mu      sync.Mutex
	pending map[string]bool
	wg      sync.WaitGroup
}

// NewToucher creates a Toucher writing to d; log nil is slog.Default().
func NewToucher(d *sql.DB, log *slog.Logger) *Toucher {
	if log == nil {
		log = slog.Default()
	}
	return &Toucher{db: d, log: log, pending: map[string]bool{}}
}

// Touch runs query with args in the background unless a write for key is
// still pending.
func (t *Toucher) Touch(key, query string, args ...any) {
	t.mu.Lock()
	if t.pending[key] {
		t.mu.Unlock()
		return
	}
	t.pending[key] = true
	t.wg.Add(1)
	t.mu.Unlock()
	go func() {
		defer t.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), touchTimeout)
		_, err := t.db.ExecContext(ctx, query, args...)
		cancel()
		t.mu.Lock()
		delete(t.pending, key)
		t.mu.Unlock()
		if err != nil {
			t.log.Debug("background touch failed", "key", key, "err", err)
		}
	}()
}

// Wait waits until the pending writes are done.
func (t *Toucher) Wait() { t.wg.Wait() }

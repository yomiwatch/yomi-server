package db

import (
	"context"
	"testing"
	"time"
)

// TestToucherDoesNotWait: Touch returns while the writer is busy; the
// write lands once it is free, and a second Touch for the same key while
// one is pending is dropped.
func TestToucherDoesNotWait(t *testing.T) {
	w, _ := openFile(t)
	tc := NewToucher(w, nil)
	tx, err := w.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		tc.Touch("k", `INSERT INTO settings(key, value) VALUES('k', 'a')`)
		tc.Touch("k", `INSERT INTO settings(key, value) VALUES('k', 'b')`) // pending: dropped
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Touch waited for the writer")
	}
	tx.Rollback()
	tc.Wait()
	var v string
	if err := w.QueryRow(`SELECT value FROM settings WHERE key = 'k'`).Scan(&v); err != nil || v != "a" {
		t.Fatalf("value = %q, %v; want a", v, err)
	}
}

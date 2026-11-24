package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// openFile opens a writer and a reader on a new database file.
func openFile(t *testing.T) (w, r *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "yomi.db")
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	r, err = OpenReader(path, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return w, r
}

func pragma(t *testing.T, d *sql.DB, name string) string {
	t.Helper()
	var v string
	if err := d.QueryRow(`PRAGMA ` + name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

func TestWriterPragmas(t *testing.T) {
	w, _ := openFile(t)
	for name, want := range map[string]string{
		"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000",
		"synchronous": "1", // NORMAL: safe in WAL mode, no fsync per commit
	} {
		if got := pragma(t, w, name); got != want {
			t.Errorf("writer %s = %s; want %s", name, got, want)
		}
	}
}

func TestReaderPragmasOnEveryConnection(t *testing.T) {
	_, r := openFile(t)
	ctx := context.Background()
	// Hold several connections at once, so each is a different one.
	var conns []*sql.Conn
	for range 4 {
		c, err := r.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	for i, c := range conns {
		for name, want := range map[string]string{"foreign_keys": "1", "busy_timeout": "5000", "query_only": "1", "journal_mode": "wal"} {
			var got string
			if err := c.QueryRowContext(ctx, `PRAGMA `+name).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("reader connection %d: %s = %s; want %s", i, name, got, want)
			}
		}
		c.Close()
	}
}

func TestReaderCannotWrite(t *testing.T) {
	_, r := openFile(t)
	if _, err := r.Exec(`INSERT INTO settings(key, value) VALUES('x', 'y')`); err == nil {
		t.Fatal("a write through the reader succeeded")
	}
}

// TestReaderNotBlockedByWriter: while the writer holds an open write
// transaction, reads go on (and see the last committed state); after the
// commit they see the change.
func TestReaderNotBlockedByWriter(t *testing.T) {
	w, r := openFile(t)
	ctx := context.Background()
	if _, err := w.Exec(`INSERT INTO settings(key, value) VALUES('k', 'old')`); err != nil {
		t.Fatal(err)
	}
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE settings SET value = 'new' WHERE key = 'k'`); err != nil {
		t.Fatal(err)
	}
	qctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var v string
	if err := r.QueryRowContext(qctx, `SELECT value FROM settings WHERE key = 'k'`).Scan(&v); err != nil {
		t.Fatalf("read during a write transaction: %v", err)
	}
	if v != "old" {
		t.Fatalf("read during the transaction = %q; want the committed %q", v, "old")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := r.QueryRow(`SELECT value FROM settings WHERE key = 'k'`).Scan(&v); err != nil || v != "new" {
		t.Fatalf("read after commit = %q, %v; want new", v, err)
	}
}

func TestReaderNeedsAFile(t *testing.T) {
	if _, err := OpenReader(":memory:", 2); err == nil {
		t.Fatal("OpenReader(:memory:) succeeded; an in-memory database has no shared file")
	}
}

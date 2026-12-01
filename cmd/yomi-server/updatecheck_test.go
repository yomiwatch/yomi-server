package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func TestUpdateCheckEnabled(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "y.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	set := func(v string) {
		if _, err := d.Exec(`INSERT INTO settings(key, value) VALUES('update_check', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, v); err != nil {
			t.Fatal(err)
		}
	}
	if !updateCheckEnabled(ctx, d) {
		t.Error("missing row must be on")
	}
	set("off")
	if updateCheckEnabled(ctx, d) {
		t.Error("off must be off")
	}
	set("whatever")
	if !updateCheckEnabled(ctx, d) {
		t.Error("other value must be on")
	}
	set("off")
	d.Close()
	if updateCheckEnabled(ctx, d) {
		t.Error("a query error must not turn the check on")
	}
	var _ *sql.DB = d
}

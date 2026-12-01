package main

import (
	"context"
	"database/sql"
	"errors"
)

// updateCheckEnabled reads setting update_check: "off" disables the check.
// Only a missing row means on; on a database error it stays off, so an
// owner's opt-out is never overridden.
func updateCheckEnabled(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) bool {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'update_check'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return true
	}
	return err == nil && v != "off"
}

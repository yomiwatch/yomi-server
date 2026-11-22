// Package db opens the SQLite database and runs migrations.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaV1 string

// schemaV2: approval and single use of pairing codes, session tokens.
//
//go:embed schema_v2.sql
var schemaV2 string

// schemaV3: time of the last playback failure (unix seconds).
//
//go:embed schema_v3.sql
var schemaV3 string

// schemaV4: English values for kinds, statuses and pairing sources (table
// rebuilds for the new CHECK constraints).
//
//go:embed schema_v4.sql
var schemaV4 string

// migrations[i] takes the schema from version i to version i+1.
// Append new migrations at the end; never change existing ones.
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4}

// Open opens (and migrates) the database at path. ":memory:" gives an
// in-memory database.
func Open(path string) (*sql.DB, error) {
	pragmas := "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	if path != ":memory:" {
		pragmas += "&_pragma=journal_mode(WAL)"
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	d, err := sql.Open("sqlite", path+sep+pragmas)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// One connection: needed for :memory: and avoids write conflicts.
	d.SetMaxOpenConns(1)
	if err := migrate(d); err != nil {
		d.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return d, nil
}

// migrate runs the missing migrations, each in its own transaction.
// Foreign keys are off while migrating, so a migration can rebuild a
// table (create, copy, drop, rename) without cascading deletes; before
// each commit PRAGMA foreign_key_check must come back empty.
func migrate(d *sql.DB) error {
	ctx := context.Background()
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var cur int
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&cur); err != nil {
		return err
	}
	if cur >= len(migrations) {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	for v := cur; v < len(migrations); v++ {
		if err := migrateOne(ctx, conn, v); err != nil {
			return err
		}
	}
	return nil
}

func migrateOne(ctx context.Context, conn *sql.Conn, v int) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, migrations[v]); err != nil {
		return fmt.Errorf("migration to version %d: %w", v+1, err)
	}
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	broken := rows.Next()
	rows.Close()
	if broken {
		return fmt.Errorf("migration to version %d: foreign key check failed", v+1)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version(version) VALUES(?)`, v+1); err != nil {
		return err
	}
	return tx.Commit()
}

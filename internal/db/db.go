// Package db opens the SQLite database and runs migrations.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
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

// schemaV5: admin accounts and sessions, households, age ratings, event log
// and last-scan info; the old admin password becomes the account "admin".
//
//go:embed schema_v5.sql
var schemaV5 string

// schemaV6: matched movies and series stuck at 'unrecognized' become 'ok'.
//
//go:embed schema_v6.sql
var schemaV6 string

// schemaV7: wider age CHECK constraints for the ratings of several
// countries (table rebuilds of items and profiles).
//
//go:embed schema_v7.sql
var schemaV7 string

// migrations[i] takes the schema from version i to version i+1.
// Append new migrations at the end; never change existing ones.
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7}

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
	var migErr error
	for v := cur; v < len(migrations) && migErr == nil; v++ {
		migErr = migrateOne(ctx, conn, v)
	}
	// Foreign keys back on, on every path; the connection is reused.
	if err := foreignKeysOn(ctx, conn); err != nil {
		return errors.Join(migErr, err)
	}
	return migErr
}

// foreignKeysOn turns foreign keys on and checks that they are on.
func foreignKeysOn(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("turn foreign keys back on: %w", err)
	}
	var on int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&on); err != nil {
		return fmt.Errorf("check foreign keys: %w", err)
	}
	if on != 1 {
		return errors.New("foreign keys are still off after migrating")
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
	if err := foreignKeyCheck(ctx, tx); err != nil {
		return fmt.Errorf("migration to version %d: %w", v+1, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version(version) VALUES(?)`, v+1); err != nil {
		return err
	}
	return tx.Commit()
}

// foreignKeyCheck runs PRAGMA foreign_key_check and returns an error naming
// the first offending row.
func foreignKeyCheck(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Err()
	}
	var table, parent string
	var rowid sql.NullInt64
	var fkid int
	if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
		return fmt.Errorf("foreign key check failed: %w", err)
	}
	return fmt.Errorf("foreign key check failed: %s rowid %d references a missing row in %s", table, rowid.Int64, parent)
}

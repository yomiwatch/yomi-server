// Package db opent de SQLite-database en voert migraties uit.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaV1 string

// schemaV2: goedkeuring en eenmalig gebruik van koppelcodes, sessietokens.
//
//go:embed schema_v2.sql
var schemaV2 string

// schemaV3: tijdstip van de laatste afspeelstoring (unix-seconden).
//
//go:embed schema_v3.sql
var schemaV3 string

// migrations[i] brengt het schema van versie i naar versie i+1.
// Voeg nieuwe migraties onderaan toe; pas bestaande nooit aan.
var migrations = []string{schemaV1, schemaV2, schemaV3}

// Open opent (en migreert) de database op path. ":memory:" geeft een
// database in het geheugen.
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
		return nil, fmt.Errorf("database openen: %w", err)
	}
	// Eén verbinding: nodig voor :memory: en voorkomt schrijfconflicten.
	d.SetMaxOpenConns(1)
	if err := migrate(d); err != nil {
		d.Close()
		return nil, fmt.Errorf("database migreren: %w", err)
	}
	return d, nil
}

func migrate(d *sql.DB) error {
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var cur int
	if err := d.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&cur); err != nil {
		return err
	}
	for v := cur; v < len(migrations); v++ {
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migratie naar versie %d: %w", v+1, err)
		}
		if _, err := tx.Exec(`DELETE FROM schema_version`); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(version) VALUES(?)`, v+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

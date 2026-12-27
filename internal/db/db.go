// Package db opens the SQLite database and runs migrations.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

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

// schemaV8: the TMDB source of each image (items.*_src).
//
//go:embed schema_v8.sql
var schemaV8 string

// schemaV9: wrong PINs per device and profile (pin_failures).
//
//go:embed schema_v9.sql
var schemaV9 string

// schemaV10: pairing codes bound to the TV that asked for them (secret_hash).
//
//go:embed schema_v10.sql
var schemaV10 string

// schemaV11: watcher accounts (users, sessions, invitations, password links),
// household_libraries and the kind/locked_profile_id/user_id device columns.
//
//go:embed schema_v11.sql
var schemaV11 string

// schemaV12: wrong PINs of browsers per user and profile (user_pin_failures),
// pairing with a profile lock and who paired a TV (pairing_codes.profile_id,
// claimed_by_user_id, devices.paired_by_user_id).
//
//go:embed schema_v12.sql
var schemaV12 string

// schemaV13: password confirmation of a browser session
// (user_sessions.confirmed_until).
//
//go:embed schema_v13.sql
var schemaV13 string

// schemaV14: nl-NL and NL stored for set-up servers without a metadata
// language or rating country (the fallbacks become en-US and US).
//
//go:embed schema_v14.sql
var schemaV14 string

// schemaV15: users can be server administrators and be made to change
// their password.
//
//go:embed schema_v15.sql
var schemaV15 string

// schemaV16: the administrator accounts are gone (admins, admin_sessions,
// users.created_by_admin, invitations.created_by_admin).
//
//go:embed schema_v16.sql
var schemaV16 string

// schemaV17: user_sessions.app marks the sessions of the native app.
//
//go:embed schema_v17.sql
var schemaV17 string

// schemaV18: the one-off upgrade tasks that have run (upgrade_tasks).
//
//go:embed schema_v18.sql
var schemaV18 string

// schemaV19: profiles.hide_spoilers.
//
//go:embed schema_v19.sql
var schemaV19 string

// schemaV20: TMDB collections (collections) and items.collection_id.
//
//go:embed schema_v20.sql
var schemaV20 string

// schemaV21: subtitles, subtitle_jobs, subtitle_orphans (with its trigger),
// files.sub_langs and files.video_width.
//
//go:embed schema_v21.sql
var schemaV21 string

// schemaV22: profiles.audio_language, subtitle_mode, subtitle_language and
// track_choices.
//
//go:embed schema_v22.sql
var schemaV22 string

// schemaV23: season and episode numbers set by hand (episode_numbers).
//
//go:embed schema_v23.sql
var schemaV23 string

// schemaV24: provider-neutral subtitles (provider, provider_ref) and the
// subtitle provider settings.
//
//go:embed schema_v24.sql
var schemaV24 string

// schemaV25: OpenSubtitles on by default.
//
//go:embed schema_v25.sql
var schemaV25 string

// schemaV26: fetch posters, logos and collection images once more, now
// chosen by language.
//
//go:embed schema_v26.sql
var schemaV26 string

// schemaV27: subtitles.check_note, why a subtitle stays unchecked.
//
//go:embed schema_v27.sql
var schemaV27 string

// schemaV28: items.original_language, the original language of a movie or
// series from TMDB; fetched once more for the matched titles.
//
//go:embed schema_v28.sql
var schemaV28 string

// schemaV29: genres from TMDB (genres, item_genres), items.kids_override
// and profiles.kids_only; fetched once more for the matched titles.
//
//go:embed schema_v29.sql
var schemaV29 string

// schemaV30: segments (intro, recap, credits, preview) per file and the
// lookups done per source.
//
//go:embed schema_v30.sql
var schemaV30 string

// schemaV31: picture_text, the ranges with text burned into the bottom of
// the picture per file.
//
//go:embed schema_v31.sql
var schemaV31 string

// schemaV32: a finished movie or episode has its position at the end.
//
//go:embed schema_v32.sql
var schemaV32 string

// schemaV33: image_focus, the focus point of a backdrop per image key.
//
//go:embed schema_v33.sql
var schemaV33 string

// schemaV34: trailers, the trailer files per movie or series, and
// items.trailer_key, the YouTube trailer from TMDB.
//
//go:embed schema_v34.sql
var schemaV34 string

// schemaV35: continue_hidden, what a profile removed from Continue watching.
//
//go:embed schema_v35.sql
var schemaV35 string

// migrations[i] takes the schema from version i to version i+1.
// Append new migrations at the end; never change existing ones.
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7, schemaV8, schemaV9, schemaV10, schemaV11, schemaV12, schemaV13, schemaV14, schemaV15, schemaV16, schemaV17, schemaV18, schemaV19, schemaV20, schemaV21, schemaV22, schemaV23, schemaV24, schemaV25, schemaV26, schemaV27, schemaV28, schemaV29, schemaV30, schemaV31, schemaV32, schemaV33, schemaV34, schemaV35}

// Open opens (and migrates) the database at path. ":memory:" gives an
// in-memory database. The returned handle is the only writer: it has one
// connection, so writes never conflict with each other; reads that must
// not wait behind writes go through OpenReader.
//
// Every connection gets busy_timeout and foreign_keys; a file database is
// in WAL mode with synchronous=NORMAL, which is safe in WAL mode (a power
// cut can lose the last commits, never corrupt the file) and saves an
// fsync per commit, which costs a lot on slow disks (Unraid's array).
func Open(path string) (*sql.DB, error) {
	d, _, err := OpenWithInfo(path)
	return d, err
}

// OpenWithInfo is Open, and also reports whether it created the database
// (there was no schema yet), so a new install can skip upgrade work.
func OpenWithInfo(path string) (d *sql.DB, created bool, err error) {
	pragmas := "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	if path != ":memory:" {
		pragmas += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	d, err = sql.Open("sqlite", withParams(path, pragmas))
	if err != nil {
		return nil, false, fmt.Errorf("open database: %w", err)
	}
	// One connection: needed for :memory: and avoids write conflicts.
	d.SetMaxOpenConns(1)
	var have int
	if err := d.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'schema_version'`).Scan(&have); err != nil {
		d.Close()
		return nil, false, fmt.Errorf("open database: %w", err)
	}
	if err := migrate(d, path); err != nil {
		d.Close()
		return nil, false, fmt.Errorf("migrate database: %w", err)
	}
	return d, have == 0, nil
}

// OpenReader opens up to conns read-only connections to the database file
// at path, which Open must have created (and migrated) first. In WAL mode
// these reads neither wait for nor block the writer: a read sees the last
// committed state. Every connection gets busy_timeout, foreign_keys and
// query_only, so a write through it fails instead of bypassing the
// single writer. An in-memory database cannot be shared this way.
func OpenReader(path string, conns int) (*sql.DB, error) {
	if path == ":memory:" || strings.Contains(path, "mode=memory") {
		return nil, errors.New("open read connections: an in-memory database has no file to share")
	}
	d, err := sql.Open("sqlite", withParams(path,
		"_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=query_only(1)"))
	if err != nil {
		return nil, fmt.Errorf("open read connections: %w", err)
	}
	conns = max(conns, 1)
	d.SetMaxOpenConns(conns)
	d.SetMaxIdleConns(conns)
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, fmt.Errorf("open read connections: %w", err)
	}
	return d, nil
}

func withParams(path, params string) string {
	if strings.Contains(path, "?") {
		return path + "&" + params
	}
	return path + "?" + params
}

// now is the clock for backup names; tests pin it.
var now = time.Now

// keepBackups is how many files in backups/ survive a pruning.
const keepBackups = 3

// NewerSchemaError says the database was written by a newer Yomi than this
// one: its schema version is higher than the migrations this build knows.
// Backup is the newest file in backups/ ("" when there is none), which a
// user can restore after installing the older version again.
type NewerSchemaError struct {
	Have, Know int
	Backup     string
}

func (e *NewerSchemaError) Error() string {
	s := fmt.Sprintf("database has schema version %d, this Yomi knows up to %d", e.Have, e.Know)
	if e.Backup != "" {
		s += "; newest backup: " + e.Backup
	}
	return s
}

// SchemaVersion returns the schema version of the database file at path,
// opened read-only; 0 when it has no schema_version table.
func SchemaVersion(path string) (int, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	d, err := sql.Open("sqlite", u.String())
	if err != nil {
		return 0, err
	}
	defer d.Close()
	var n int
	err = d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_version'`).Scan(&n)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	var v int
	if err := d.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

// backupName matches yomi-v<from>-<UTC yyyymmddThhmmssZ>.db.
var backupName = regexp.MustCompile(`^yomi-v(\d+)-(\d{8}T\d{6}Z)\.db$`)

// backupsOf lists the backup files in dir, oldest first (by the timestamp
// in the name, so v9 sorts before v10 of a later date).
func backupsOf(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		if backupName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return backupName.FindStringSubmatch(names[i])[2] < backupName.FindStringSubmatch(names[j])[2]
	})
	return names
}

// LatestVersion is the schema version this build migrates a database to.
func LatestVersion() int { return len(migrations) }

// Backups returns the paths of the backups in dir, oldest first.
func Backups(dir string) []string {
	names := backupsOf(dir)
	for i, n := range names {
		names[i] = filepath.Join(dir, n)
	}
	return names
}

// NewestBackup returns the path of the newest backup in dir, "" when none.
func NewestBackup(dir string) string {
	names := backupsOf(dir)
	if len(names) == 0 {
		return ""
	}
	return filepath.Join(dir, names[len(names)-1])
}

// BackupFor returns the path of the newest backup in dir that a binary
// knowing schema versions up to know can open (its v<from> is at most
// know), "" when there is none.
func BackupFor(dir string, know int) string {
	names := backupsOf(dir)
	for i := len(names) - 1; i >= 0; i-- {
		if from, _ := strconv.Atoi(backupName.FindStringSubmatch(names[i])[1]); from <= know {
			return filepath.Join(dir, names[i])
		}
	}
	return ""
}

// backupBefore copies the database to backups/ next to it (VACUUM INTO,
// a consistent snapshot) and keeps the newest keepBackups files. A failure
// is an error: the caller must not migrate without a backup.
func backupBefore(ctx context.Context, conn *sql.Conn, path string, from int) error {
	dir := filepath.Join(filepath.Dir(path), "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("backup before migrating: %w", err)
	}
	final := filepath.Join(dir, fmt.Sprintf("yomi-v%d-%s.db", from, now().UTC().Format("20060102T150405Z")))
	tmp := final + ".tmp"
	os.Remove(tmp)
	if _, err := conn.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("backup before migrating: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("backup before migrating: %w", err)
	}
	// Pruning is best effort: a leftover old file is harmless.
	// The new file is never pruned, even when a clock that is behind
	// makes it sort oldest: keep it plus the newest others.
	var others []string
	for _, n := range backupsOf(dir) {
		if n != filepath.Base(final) {
			others = append(others, n)
		}
	}
	for len(others) > keepBackups-1 {
		os.Remove(filepath.Join(dir, others[0]))
		others = others[1:]
	}
	return nil
}

// migrate runs the missing migrations, each in its own transaction.
// A database that already has data (version > 0) and lives in a file is
// copied to backups/ first; a database from a newer Yomi is refused.
// Foreign keys are off while migrating, so a migration can rebuild a
// table (create, copy, drop, rename) without cascading deletes; before
// each commit PRAGMA foreign_key_check must come back empty.
func migrate(d *sql.DB, path string) error {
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
	if cur > len(migrations) {
		return &NewerSchemaError{Have: cur, Know: len(migrations),
			Backup: BackupFor(filepath.Join(filepath.Dir(path), "backups"), len(migrations))}
	}
	if cur == len(migrations) {
		return nil
	}
	if cur > 0 && path != ":memory:" && !strings.Contains(path, "mode=memory") {
		if err := backupBefore(ctx, conn, path, cur); err != nil {
			return err
		}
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

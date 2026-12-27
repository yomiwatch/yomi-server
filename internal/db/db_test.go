package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func version(t *testing.T, d *sql.DB) (n, rows int) {
	t.Helper()
	if err := d.QueryRow(`SELECT COALESCE(MAX(version),0), COUNT(*) FROM schema_version`).Scan(&n, &rows); err != nil {
		t.Fatal(err)
	}
	return
}

func TestOpenCreatesTables(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, tbl := range []string{"settings", "libraries", "items", "files", "profiles", "devices", "progress", "favorites", "play_failures", "pairing_codes", "schema_version"} {
		var n int
		if err := d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s missing (n=%d, err=%v)", tbl, n, err)
		}
	}
}

func TestForeignKeysOn(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var fk int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, err=%v", fk, err)
	}
}

func TestReopenDoesNotMigrateAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES('a','b')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n, rows := version(t, d); n != len(migrations) || rows != 1 {
		t.Fatalf("version=%d rows=%d, want %d/1", n, rows, len(migrations))
	}
	var v string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key='a'`).Scan(&v); err != nil || v != "b" {
		t.Fatalf("data lost: %q %v", v, err)
	}
}

func TestDeleteSeriesCascades(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	stmts := []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'series','/media/s')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'series',1,'S')`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season) VALUES(2,'season',1,1,'S1',1)`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season,episode) VALUES(3,'episode',2,1,'E1',1,1)`,
		`INSERT INTO files(id,item_id,path,size,mtime) VALUES(1,3,'/media/s/e1.mkv',1,1)`,
		`INSERT INTO profiles(id,name) VALUES(1,'p')`,
		`INSERT INTO progress(profile_id,item_id,position_s,duration_s,updated_at) VALUES(1,3,1,2,3)`,
		`INSERT INTO favorites(profile_id,item_id,added_at) VALUES(1,3,3)`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if _, err := d.Exec(`DELETE FROM items WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"items", "files", "progress", "favorites"} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n)
		if n != 0 {
			t.Errorf("%s: %d rows left", tbl, n)
		}
	}
}

func TestMigrationV2PairingAndSessions(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	stmts := []string{
		`INSERT INTO devices(id,name,token_hash) VALUES(1,'tv','h1')`,
		`INSERT INTO profiles(id,name) VALUES(1,'p')`,
		`INSERT INTO pairing_codes(code,source,expires_at) VALUES('ABCDEF','local',1)`,
		`INSERT INTO session_tokens(token_hash,device_id,profile_id,created_at,last_seen) VALUES('s1',1,1,1,1)`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	var approved, used int
	if err := d.QueryRow(`SELECT approved, used FROM pairing_codes WHERE code='ABCDEF'`).Scan(&approved, &used); err != nil || approved != 0 || used != 0 {
		t.Fatalf("approved=%d used=%d err=%v", approved, used, err)
	}
	if _, err := d.Exec(`INSERT INTO session_tokens(token_hash,device_id,profile_id) VALUES('s1',1,1)`); err == nil {
		t.Fatal("duplicate token_hash allowed")
	}
	if _, err := d.Exec(`DELETE FROM devices WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM session_tokens`).Scan(&n)
	if n != 0 {
		t.Fatalf("session tokens not removed with device: %d", n)
	}
}

// openAt opens a database migrated only up to version n, for testing a
// later migration on existing data.
func openAt(t *testing.T, path string, n int) *sql.DB {
	t.Helper()
	d, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	d.SetMaxOpenConns(1)
	if _, err := d.Exec(`CREATE TABLE schema_version (version INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:n] {
		if _, err := d.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(`INSERT INTO schema_version(version) VALUES(?)`, n); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestMigrationV4EnglishValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 3)
	stmts := []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'films','/media/f'),(2,'series','/media/s')`,
		`INSERT INTO items(id,kind,library_id,title,sort_title,status) VALUES(1,'film',1,'Dune','dune','ok')`,
		`INSERT INTO items(id,kind,library_id,title,sort_title,status) VALUES(2,'film',1,'X','x','niet_herkend')`,
		`INSERT INTO items(id,kind,library_id,title,sort_title,status) VALUES(3,'serie',2,'Onbekend','onbekend','niet_herkend')`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,sort_title,season) VALUES(4,'seizoen',3,2,'Seizoen 2','seizoen 2',2)`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,sort_title,season,episode,status) VALUES(5,'aflevering',4,2,'Aflevering 7','aflevering 7',2,7,'probleem')`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,sort_title,season,episode,tmdb_id) VALUES(6,'aflevering',4,2,'Aflevering 8','aflevering 8',2,8,99)`,
		`INSERT INTO files(id,item_id,path,problem) VALUES(1,5,'/media/s/a.mkv','Bestand kon niet worden onderzocht: exit status 1')`,
		`INSERT INTO files(id,item_id,path,problem) VALUES(2,1,'/media/f/b.mkv','Geen videospoor gevonden')`,
		`INSERT INTO profiles(id,name) VALUES(1,'p')`,
		`INSERT INTO progress(profile_id,item_id,position_s,duration_s,updated_at) VALUES(1,5,1,2,3)`,
		`INSERT INTO favorites(profile_id,item_id,added_at) VALUES(1,1,3)`,
		`INSERT INTO devices(id,name,token_hash) VALUES(1,'tv','h1')`,
		`INSERT INTO pairing_codes(code,source,expires_at,device_id,approved,used) VALUES('ABCDEF','lokaal',9,1,1,1),('GHJKMN','connect',9,NULL,1,0)`,
	}
	for _, s := range stmts {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n, _ := version(t, d); n != len(migrations) {
		t.Fatalf("version = %d, want %d", n, len(migrations))
	}
	var libs string
	d.QueryRow(`SELECT group_concat(kind, ',') FROM (SELECT kind FROM libraries ORDER BY id)`).Scan(&libs)
	if libs != "movies,series" {
		t.Errorf("library kinds = %q", libs)
	}
	want := []string{
		"1 movie ok Dune dune",
		"2 movie unrecognized X x",
		"3 series unrecognized Unknown unknown",
		"4 season ok Season 2 season 2",
		"5 episode problem Episode 7 episode 7",
		"6 episode ok Aflevering 8 aflevering 8", // matched on TMDB: title kept
	}
	rows, err := d.Query(`SELECT id, kind, status, title, sort_title FROM items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var id int
		var kind, status, title, sortTitle string
		rows.Scan(&id, &kind, &status, &title, &sortTitle)
		got = append(got, fmt.Sprintf("%d %s %s %s %s", id, kind, status, title, sortTitle))
	}
	rows.Close()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("items:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var p1, p2 string
	d.QueryRow(`SELECT problem FROM files WHERE id = 1`).Scan(&p1)
	d.QueryRow(`SELECT problem FROM files WHERE id = 2`).Scan(&p2)
	if p1 != "File could not be probed: exit status 1" || p2 != "No video stream found" {
		t.Errorf("problems = %q, %q", p1, p2)
	}
	var src string
	var approved, used, dev int
	if err := d.QueryRow(`SELECT source, approved, used, device_id FROM pairing_codes WHERE code = 'ABCDEF'`).Scan(&src, &approved, &used, &dev); err != nil ||
		src != "local" || approved != 1 || used != 1 || dev != 1 {
		t.Errorf("pairing code: %q %d %d %d %v", src, approved, used, dev, err)
	}
	// The old values are rejected now.
	for _, s := range []string{
		`INSERT INTO libraries(kind,path) VALUES('films','/x')`,
		`INSERT INTO items(kind,library_id) VALUES('film',1)`,
		`INSERT INTO items(kind,library_id,status) VALUES('movie',1,'probleem')`,
		`INSERT INTO pairing_codes(code,source,expires_at) VALUES('PQRSTU','lokaal',1)`,
	} {
		if _, err := d.Exec(s); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
	// Foreign keys are on again and still cascade after the rebuild.
	var fk int
	if d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); fk != 1 {
		t.Fatalf("foreign_keys = %d", fk)
	}
	if _, err := d.Exec(`DELETE FROM libraries WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	for tbl, want := range map[string]int{"items": 2, "files": 1, "progress": 0, "favorites": 1} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n)
		if n != want {
			t.Errorf("%s: %d rows, want %d", tbl, n, want)
		}
	}
	if _, err := d.Exec(`DELETE FROM devices WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var devID sql.NullInt64
	d.QueryRow(`SELECT device_id FROM pairing_codes WHERE code = 'ABCDEF'`).Scan(&devID)
	if devID.Valid {
		t.Error("pairing_codes.device_id not set to NULL with the device")
	}
}

// The rebuild in migration 4 must keep the AUTOINCREMENT high-water mark,
// so ids of deleted rows are never handed out again.
func TestMigrationV4KeepsAutoincrement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 3)
	for _, s := range []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'films','/a'),(2,'series','/b'),(3,'films','/c')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'film',1,'A'),(2,'film',1,'B'),(3,'film',1,'C')`,
		`DELETE FROM items WHERE id = 3`,
		`DELETE FROM libraries WHERE id = 3`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, c := range []struct{ table, insert string }{
		{"libraries", `INSERT INTO libraries(kind,path) VALUES('movies','/d')`},
		{"items", `INSERT INTO items(kind,library_id,title) VALUES('movie',1,'D')`},
	} {
		res, err := d.Exec(c.insert)
		if err != nil {
			t.Fatal(err)
		}
		if id, _ := res.LastInsertId(); id != 4 {
			t.Errorf("%s: new id = %d, want 4 (deleted id reused)", c.table, id)
		}
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM sqlite_sequence WHERE name = ?`, c.table).Scan(&n)
		if n != 1 {
			t.Errorf("%s: %d sqlite_sequence rows, want 1", c.table, n)
		}
	}
	var stray int
	d.QueryRow(`SELECT COUNT(*) FROM sqlite_sequence WHERE name LIKE 'new_%'`).Scan(&stray)
	if stray != 0 {
		t.Errorf("%d sqlite_sequence rows left under new_ names", stray)
	}
}

// A migration that leaves a dangling foreign key is rolled back, and the
// error names the first offending table and rowid.
func TestMigrationForeignKeyCheckNamesRow(t *testing.T) {
	saved := migrations
	t.Cleanup(func() { migrations = saved })
	migrations = append(append([]string(nil), saved...), `INSERT INTO files(id, item_id, path) VALUES(77, 999, '/x')`)
	path := filepath.Join(t.TempDir(), "yomi.db")
	_, err := Open(path)
	if err == nil || !strings.Contains(err.Error(), "files") || !strings.Contains(err.Error(), "rowid 77") || !strings.Contains(err.Error(), "items") {
		t.Fatalf("err = %v, want it to name files rowid 77 -> items", err)
	}
	migrations = saved
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n)
	if v, _ := version(t, d); v != len(saved) || n != 0 {
		t.Fatalf("version %d, %d files: the broken migration was not rolled back", v, n)
	}
}

func TestMigrationV5FromV4(t *testing.T) {
	withMigrations(t, 15) // version 16 drops the admins
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 4)
	const hash = "pbkdf2-sha256$1$c2FsdA$a2V5"
	stmts := []string{
		`INSERT INTO settings(key,value) VALUES('admin_password','` + hash + `')`,
		`INSERT INTO profiles(id,name,color,is_admin) VALUES(1,'Anna','#F2B544',1),(2,'Bram','#8fb3f0',0)`,
		`INSERT INTO devices(id,name,token_hash) VALUES(1,'tv','h1')`,
		`INSERT INTO session_tokens(id,token_hash,device_id,profile_id,created_at,last_seen) VALUES(1,'s1',1,1,1,1)`,
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/media/f')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'movie',1,'Dune')`,
		`INSERT INTO favorites(profile_id,item_id,added_at) VALUES(1,1,3)`,
		`INSERT INTO progress(profile_id,item_id,position_s,duration_s,updated_at) VALUES(2,1,10,100,3)`,
		`INSERT INTO pairing_codes(code,source,expires_at) VALUES('ABCDEF','local',4102444800)`,
	}
	for _, s := range stmts {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n, _ := version(t, d); n != len(migrations) {
		t.Fatalf("version = %d, want %d", n, len(migrations))
	}
	var nAdmins int
	d.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&nAdmins)
	var user, gotHash string
	var mustChange int
	if err := d.QueryRow(`SELECT username, password_hash, must_change_password FROM admins`).Scan(&user, &gotHash, &mustChange); err != nil ||
		nAdmins != 1 || user != "admin" || gotHash != hash || mustChange != 0 {
		t.Errorf("admins: n=%d %q %q %d %v", nAdmins, user, gotHash, mustChange, err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'admin_password'`).Scan(&n)
	if n != 0 {
		t.Error("admin_password setting still present")
	}
	var onboarding string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key = 'onboarding_done'`).Scan(&onboarding); err != nil || onboarding != "true" {
		t.Errorf("onboarding_done = %q, %v", onboarding, err)
	}
	var hhID int
	var hhName string
	d.QueryRow(`SELECT COUNT(*) FROM households`).Scan(&n)
	if err := d.QueryRow(`SELECT id, name FROM households`).Scan(&hhID, &hhName); err != nil || n != 1 || hhID != 1 || hhName != "Home" {
		t.Errorf("households: n=%d %d %q %v", n, hhID, hhName, err)
	}
	var colors string
	d.QueryRow(`SELECT group_concat(household_id || ':' || color, ',') FROM (SELECT household_id, color FROM profiles ORDER BY id)`).Scan(&colors)
	if colors != "1:amber,1:blue" {
		t.Errorf("profiles = %q", colors)
	}
	var devHH int
	if err := d.QueryRow(`SELECT household_id FROM devices WHERE id = 1`).Scan(&devHH); err != nil || devHH != 1 {
		t.Errorf("device household = %d, %v", devHH, err)
	}
	for tbl, want := range map[string]int{"session_tokens": 1, "favorites": 1, "progress": 1, "pairing_codes": 1} {
		d.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n)
		if n != want {
			t.Errorf("%s: %d rows, want %d", tbl, n, want)
		}
	}
	rows, err := d.Query(`PRAGMA table_info(profiles)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "is_admin" {
			t.Error("profiles.is_admin still exists")
		}
	}
}

// An empty admin_password (the old "no password set yet") is not migrated:
// no "admin" with an empty hash, and setup is still pending.
func TestMigrationV5EmptyPassword(t *testing.T) {
	withMigrations(t, 15) // version 16 drops the admins
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 4)
	if _, err := old.Exec(`INSERT INTO settings(key,value) VALUES('admin_password','')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&n)
	if n != 0 {
		t.Errorf("%d admins from an empty password", n)
	}
	d.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'onboarding_done'`).Scan(&n)
	if n != 0 {
		t.Error("onboarding_done set from an empty password")
	}
	d.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'admin_password'`).Scan(&n)
	if n != 0 {
		t.Error("admin_password setting still present")
	}
}

func TestMigrationV5FreshInstall(t *testing.T) {
	withMigrations(t, 15) // version 16 drops the admins
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM admins`).Scan(&n)
	if n != 0 {
		t.Errorf("%d admins on a fresh install", n)
	}
	d.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'onboarding_done'`).Scan(&n)
	if n != 0 {
		t.Error("onboarding_done set on a fresh install")
	}
	var name string
	if err := d.QueryRow(`SELECT name FROM households WHERE id = 1`).Scan(&name); err != nil || name != "Home" {
		t.Errorf("household 1 = %q, %v", name, err)
	}
}

func TestMigrationV5Checks(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, s := range []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m')`,
		`INSERT INTO items(id,kind,library_id,title,rating,rating_override) VALUES(1,'movie',1,'A',12,0)`,
		`INSERT INTO profiles(id,name,max_age) VALUES(1,'p',16)`,
	} {
		if _, err := d.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	for _, s := range []string{
		`INSERT INTO items(kind,library_id,title,rating) VALUES('movie',1,'B',11)`,
		`INSERT INTO items(kind,library_id,title,rating_override) VALUES('movie',1,'B',11)`,
		`INSERT INTO profiles(name,max_age) VALUES('q',18)`,
		`DELETE FROM households WHERE id = 1`,
	} {
		if _, err := d.Exec(s); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
}

// Version 6 repairs movies and series that a rescan set back to
// 'unrecognized' although they were matched (tmdb_id set).
func TestMigrationV6MatchedItemsOK(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 5)
	stmts := []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/media/f'),(2,'series','/media/s')`,
		`INSERT INTO items(id,kind,library_id,title,tmdb_id,status) VALUES
			(1,'movie',1,'Matched, stuck',42,'unrecognized'),
			(2,'movie',1,'Unmatched',NULL,'unrecognized'),
			(3,'movie',1,'Matched, problem',43,'problem'),
			(4,'series',2,'Series, stuck',44,'unrecognized'),
			(5,'movie',1,'Fine',45,'ok')`,
	}
	for _, s := range stmts {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n, _ := version(t, d); n != len(migrations) {
		t.Fatalf("version = %d, want %d", n, len(migrations))
	}
	want := map[int]string{1: "ok", 2: "unrecognized", 3: "problem", 4: "ok", 5: "ok"}
	for id, st := range want {
		var got string
		if err := d.QueryRow(`SELECT status FROM items WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != st {
			t.Errorf("item %d: status %q, want %q", id, got, st)
		}
	}
}

// Version 7 widens the age CHECK constraints to the ages of all supported
// rating systems (tmdb.RatingAges); everything else stays as it was.
func TestMigrationV7WidensAges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 6)
	stmts := []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'series','/media/s')`,
		`INSERT INTO items(id,kind,library_id,title,sort_title,tmdb_id,rating,rating_override,poster) VALUES
			(1,'series',1,'S','s',7,16,NULL,'p1'),
			(2,'movie',1,'M','m',8,NULL,12,'')`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season) VALUES(3,'season',1,1,'Season 1',1)`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season,episode) VALUES(4,'episode',3,1,'E1',1,1)`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(9,'movie',1,'deleted')`,
		`DELETE FROM items WHERE id = 9`,
		`INSERT INTO files(id,item_id,path) VALUES(1,4,'/media/s/S/e1.mkv')`,
		`INSERT INTO households(id,name,created_at) VALUES(2,'Cabin',1)`,
		`INSERT INTO profiles(id,name,color,household_id,max_age) VALUES(1,'Anna','amber',2,14),(2,'Bram','',1,NULL)`,
		`INSERT INTO profiles(id,name) VALUES(5,'deleted')`,
		`DELETE FROM profiles WHERE id = 5`,
		`INSERT INTO favorites(profile_id,item_id,added_at) VALUES(1,2,3)`,
		`INSERT INTO progress(profile_id,item_id,position_s,duration_s,updated_at) VALUES(2,4,10,100,3)`,
	}
	for _, s := range stmts {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n, _ := version(t, d); n != len(migrations) {
		t.Fatalf("version = %d, want %d", n, len(migrations))
	}
	var got string
	d.QueryRow(`SELECT group_concat(id || ':' || COALESCE(rating, '-') || ':' || COALESCE(rating_override, '-') || ':' || COALESCE(parent_id, '-') || ':' || poster, ' ')
		FROM (SELECT * FROM items ORDER BY id)`).Scan(&got)
	if got != "1:16:-:-:p1 2:-:12:-: 3:-:-:1: 4:-:-:3:" {
		t.Fatalf("items %s", got)
	}
	d.QueryRow(`SELECT group_concat(id || ':' || name || ':' || color || ':' || household_id || ':' || COALESCE(max_age, '-'), ' ')
		FROM (SELECT * FROM profiles ORDER BY id)`).Scan(&got)
	if got != "1:Anna:amber:2:14 2:Bram::1:-" {
		t.Fatalf("profiles %s", got)
	}
	for _, s := range []string{
		`INSERT INTO items(kind,library_id,title,rating,rating_override) VALUES('movie',1,'A',13,17)`,
		`INSERT INTO items(kind,library_id,title,rating,rating_override) VALUES('movie',1,'B',7,15)`,
		`INSERT INTO items(kind,library_id,title,rating,rating_override) VALUES('movie',1,'C',8,10)`,
		`INSERT INTO profiles(name,max_age) VALUES('p',13)`,
		`INSERT INTO profiles(name,max_age) VALUES('q',17)`,
	} {
		if _, err := d.Exec(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{
		`INSERT INTO items(kind,library_id,title,rating) VALUES('movie',1,'X',11)`,
		`INSERT INTO items(kind,library_id,title,rating_override) VALUES('movie',1,'X',19)`,
		`INSERT INTO items(kind,library_id,title) VALUES('film',1,'X')`,
		`INSERT INTO profiles(name,max_age) VALUES('r',18)`,
		`INSERT INTO profiles(name,max_age) VALUES('r',0)`,
		`INSERT INTO profiles(name,household_id) VALUES('r',99)`,
		`INSERT INTO favorites(profile_id,item_id,added_at) VALUES(1,99,3)`,
	} {
		if _, err := d.Exec(s); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
	// AUTOINCREMENT high-water marks survive the rebuild.
	var item, prof int64
	d.QueryRow(`INSERT INTO items(kind,library_id,title) VALUES('movie',1,'new') RETURNING id`).Scan(&item)
	d.QueryRow(`INSERT INTO profiles(name) VALUES('new') RETURNING id`).Scan(&prof)
	if item <= 9 || prof <= 5 {
		t.Fatalf("new ids %d, %d reuse deleted ones", item, prof)
	}
	var idx int
	d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name IN
		('items_parent_id', 'items_library_id', 'items_tmdb_id', 'profiles_household_id')`).Scan(&idx)
	if idx != 4 {
		t.Fatalf("%d of 4 indexes", idx)
	}
	// Foreign keys into the rebuilt tables still cascade.
	if _, err := d.Exec(`DELETE FROM items WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT (SELECT COUNT(*) FROM items WHERE id IN (3, 4)) + (SELECT COUNT(*) FROM files) + (SELECT COUNT(*) FROM progress)`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows left after deleting the series", n)
	}
	if _, err := d.Exec(`DELETE FROM profiles WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	d.QueryRow(`SELECT COUNT(*) FROM favorites`).Scan(&n)
	if n != 0 {
		t.Fatal("favorites of a deleted profile left")
	}
	// Matched titles: their ratings are looked up again once (the US
	// fallback changed), for the stored rating country or NL.
	var marker string
	d.QueryRow(`SELECT value FROM settings WHERE key = 'rating_refetch'`).Scan(&marker)
	if marker != `{"country":"NL","after":0}` {
		t.Fatalf("rating_refetch = %q", marker)
	}
}

func TestMigrationV7RefetchMarker(t *testing.T) {
	for _, c := range []struct {
		name, setup, want string
	}{
		{"no matched titles", `INSERT INTO items(kind,library_id,title) VALUES('movie',1,'M')`, ""},
		{"stored country", `INSERT INTO items(kind,library_id,title,tmdb_id) VALUES('movie',1,'M',5);
			INSERT INTO settings(key,value) VALUES('rating_country','GB')`, `{"country":"GB","after":0}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "yomi.db")
			old := openAt(t, path, 6)
			if _, err := old.Exec(`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m');` + c.setup); err != nil {
				t.Fatal(err)
			}
			old.Close()
			d, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			var marker string
			d.QueryRow(`SELECT value FROM settings WHERE key = 'rating_refetch'`).Scan(&marker)
			if marker != c.want {
				t.Fatalf("rating_refetch = %q, want %q", marker, c.want)
			}
		})
	}
	// A fresh install has nothing to look up.
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'rating_refetch'`).Scan(&n)
	if n != 0 {
		t.Fatal("marker on a fresh install")
	}
}

// Version 8 adds the TMDB source of each image (empty for existing items).
func TestMigrationV8ImageSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 7)
	for _, s := range []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/media/f')`,
		`INSERT INTO items(id,kind,library_id,title,poster,logo) VALUES(1,'movie',1,'Old','abc.jpg','def.png')`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var poster, src string
	if err := d.QueryRow(`SELECT poster, poster_src || backdrop_src || logo_src || still_src FROM items WHERE id = 1`).Scan(&poster, &src); err != nil {
		t.Fatal(err)
	}
	if poster != "abc.jpg" || src != "" {
		t.Fatalf("poster %q sources %q", poster, src)
	}
}

func TestMigrationV11(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 10)
	stmts := []string{
		`INSERT INTO households(id,name,created_at) VALUES(2,'Other',1)`,
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/media/f'),(2,'series','/media/s')`,
		`INSERT INTO profiles(id,name,household_id) VALUES(1,'p',1)`,
		`INSERT INTO devices(id,name,token_hash) VALUES(1,'tv','h1')`,
	}
	for _, s := range stmts {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var n int
	d.QueryRow(`SELECT COUNT(*) FROM household_libraries`).Scan(&n)
	if n != 4 {
		t.Fatalf("household_libraries pairs = %d, want 4", n)
	}
	var kind string
	var locked, userID sql.NullInt64
	if err := d.QueryRow(`SELECT kind, locked_profile_id, user_id FROM devices WHERE id=1`).Scan(&kind, &locked, &userID); err != nil {
		t.Fatal(err)
	}
	if kind != "tv" || locked.Valid || userID.Valid {
		t.Fatalf("device = %q %v %v", kind, locked, userID)
	}

	if _, err := d.Exec(`INSERT INTO users(username,password_hash,household_id,profile_id,can_manage,created_at) VALUES('a','x',1,1,1,1)`); err == nil {
		t.Fatal("user with profile and can_manage=1 must violate the CHECK")
	}
	if _, err := d.Exec(`INSERT INTO users(username,password_hash,household_id,profile_id,can_manage,created_at) VALUES('a','x',1,1,0,1)`); err != nil {
		t.Fatal(err)
	}

	// Deleting a profile deletes the devices locked to it.
	if _, err := d.Exec(`UPDATE devices SET locked_profile_id=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM profiles WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	d.QueryRow(`SELECT COUNT(*) FROM devices WHERE id=1`).Scan(&n)
	if n != 0 {
		t.Fatal("device locked to a deleted profile must be deleted")
	}
}

func TestMigrationV12(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 11)
	for _, s := range []string{
		`INSERT INTO profiles(id,name,household_id) VALUES(1,'p',1)`,
		`INSERT INTO devices(id,name,token_hash) VALUES(1,'tv','h1')`,
		`INSERT INTO users(id,username,password_hash,household_id,created_at) VALUES(1,'a','x',1,1)`,
		`INSERT INTO pairing_codes(code,source,expires_at) VALUES('ABC234','local',1)`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var by, profile, claimedBy sql.NullInt64
	if err := d.QueryRow(`SELECT paired_by_user_id FROM devices WHERE id=1`).Scan(&by); err != nil || by.Valid {
		t.Fatalf("paired_by_user_id = %v, %v; want NULL (paired by an administrator)", by, err)
	}
	if err := d.QueryRow(`SELECT profile_id, claimed_by_user_id FROM pairing_codes`).Scan(&profile, &claimedBy); err != nil || profile.Valid || claimedBy.Valid {
		t.Fatalf("pairing code profile %v, claimed by %v, %v", profile, claimedBy, err)
	}
	if _, err := d.Exec(`INSERT INTO user_pin_failures(user_id,profile_id,failures) VALUES(1,1,3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM users WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM user_pin_failures`).Scan(&n)
	if n != 0 {
		t.Fatal("a user's PIN failures must go with the user")
	}
}

func TestMigrationV13(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 12)
	for _, s := range []string{
		`INSERT INTO devices(id,name,token_hash,kind) VALUES(1,'browser','h1','browser')`,
		`INSERT INTO users(id,username,password_hash,household_id,created_at) VALUES(1,'a','x',1,1)`,
		`INSERT INTO user_sessions(id,token_hash,user_id,device_id,created_at,last_seen_at) VALUES(1,'t1',1,1,1,1)`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var until int64
	if err := d.QueryRow(`SELECT confirmed_until FROM user_sessions WHERE id=1`).Scan(&until); err != nil || until != 0 {
		t.Fatalf("confirmed_until = %d, %v; want 0 (not confirmed)", until, err)
	}
}

// settingsOf returns the metadata language and rating country as stored
// ("-": not stored).
func settingsOf(t *testing.T, d *sql.DB) (lang, country string) {
	t.Helper()
	get := func(key string) string {
		v := "-"
		if err := d.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil && err != sql.ErrNoRows {
			t.Fatal(err)
		}
		return v
	}
	return get("metadata_language"), get("rating_country")
}

func TestMigrationV14SetUpServerKeepsDutch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 13)
	if _, err := old.Exec(`INSERT INTO admins(username,password_hash,created_at) VALUES('admin','x',1)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if lang, country := settingsOf(t, d); lang != "nl-NL" || country != "NL" {
		t.Fatalf("set-up server: %s, %s; want nl-NL, NL", lang, country)
	}
}

func TestMigrationV14KeepsStoredChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 13)
	for _, s := range []string{
		`INSERT INTO admins(username,password_hash,created_at) VALUES('admin','x',1)`,
		`INSERT INTO settings(key,value) VALUES('metadata_language','de-DE')`,
		`INSERT INTO settings(key,value) VALUES('rating_country','US')`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if lang, country := settingsOf(t, d); lang != "de-DE" || country != "US" {
		t.Fatalf("stored choice: %s, %s; want de-DE, US", lang, country)
	}
}

// An install from before version 5 with an admin password becomes a
// set-up server (v5) and keeps Dutch; one without a password is not set
// up yet and gets nothing (setup stores both settings).
func TestMigrationV14FromV4(t *testing.T) {
	for _, c := range []struct {
		password, lang, country string
	}{{"hash", "nl-NL", "NL"}, {"", "-", "-"}} {
		path := filepath.Join(t.TempDir(), "yomi.db")
		old := openAt(t, path, 4)
		if _, err := old.Exec(`INSERT INTO settings(key,value) VALUES('admin_password',?)`, c.password); err != nil {
			t.Fatal(err)
		}
		old.Close()
		d, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if lang, country := settingsOf(t, d); lang != c.lang || country != c.country {
			t.Errorf("password %q: %s, %s; want %s, %s", c.password, lang, country, c.lang, c.country)
		}
		d.Close()
	}
}

func TestMigrationV14NotSetUp(t *testing.T) {
	// A fresh database, and an existing one whose setup is still pending
	// (no administrator), even with libraries: setup stores the choice.
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if lang, country := settingsOf(t, d); lang != "-" || country != "-" {
		t.Fatalf("fresh install: %s, %s; want nothing stored", lang, country)
	}

	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 13)
	if _, err := old.Exec(`INSERT INTO libraries(kind,path) VALUES('movies','/media/movies')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if lang, country := settingsOf(t, d2); lang != "-" || country != "-" {
		t.Fatalf("not set up: %s, %s; want nothing stored", lang, country)
	}
}

func TestMigrationV15UserColumns(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var hh int64
	if err := d.QueryRow(`SELECT id FROM households LIMIT 1`).Scan(&hh); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users(username, password_hash, household_id, created_at) VALUES('a', 'x', ?, 0)`, hh); err != nil {
		t.Fatal(err)
	}
	var admin, must int
	if err := d.QueryRow(`SELECT is_admin, must_change_password FROM users WHERE username = 'a'`).Scan(&admin, &must); err != nil {
		t.Fatal(err)
	}
	if admin != 0 || must != 0 {
		t.Fatalf("defaults = %d, %d", admin, must)
	}
	if _, err := d.Exec(`UPDATE users SET is_admin = 2`); err == nil {
		t.Fatal("is_admin = 2 accepted")
	}
}

// withMigrations makes Open migrate only up to version n (for tests of an
// old migration whose tables a later one drops).
func withMigrations(t *testing.T, n int) {
	t.Helper()
	saved := migrations
	migrations = saved[:n]
	t.Cleanup(func() { migrations = saved })
}

func TestMigrationV16DropsAdmins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 15)
	for _, s := range []string{
		`INSERT INTO admins(id,username,password_hash,created_at) VALUES(1,'root','x',1)`,
		`INSERT INTO admin_sessions(token_hash,admin_id,created_at,last_seen_at) VALUES('t',1,1,1)`,
		`INSERT INTO profiles(id,name,household_id) VALUES(5,'Kid',1)`,
		`INSERT INTO users(id,username,password_hash,household_id,profile_id,can_manage,created_at,last_login_at,created_by_admin,is_admin,must_change_password)
		 VALUES(3,'anna','h1',1,NULL,1,10,11,1,1,1)`,
		`INSERT INTO users(id,username,password_hash,household_id,profile_id,can_manage,created_at,created_by_user)
		 VALUES(4,'kid','h2',1,5,0,12,3)`,
		`INSERT INTO invitations(id,token_hash,label,household_id,profile_id,can_manage,created_by_admin,created_at,expires_at)
		 VALUES(7,'i1','by admin',1,5,0,1,1,2)`,
		`INSERT INTO invitations(id,token_hash,label,new_household_name,can_manage,created_by_user,created_at,expires_at,used_at,user_id)
		 VALUES(8,'i2','by anna','Other',1,3,1,2,3,4)`,
		`INSERT INTO invitation_libraries(invitation_id,library_id) SELECT 8, id FROM libraries`,
		`INSERT INTO users(id,username,password_hash,household_id,created_at) VALUES(9,'gone','h',1,1)`,
		`DELETE FROM users WHERE id = 9`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, tbl := range []string{"admins", "admin_sessions"} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl).Scan(&n)
		if n != 0 {
			t.Errorf("table %s still exists", tbl)
		}
	}
	for _, tbl := range []string{"users", "invitations"} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'created_by_admin'`, tbl).Scan(&n)
		if n != 0 {
			t.Errorf("%s.created_by_admin still exists", tbl)
		}
	}
	var users string
	d.QueryRow(`SELECT group_concat(id||':'||username||':'||password_hash||':'||household_id||':'||COALESCE(profile_id,'-')||':'||can_manage||':'||created_at||':'||COALESCE(last_login_at,'-')||':'||COALESCE(created_by_user,'-')||':'||is_admin||':'||must_change_password, ' ')
		FROM (SELECT * FROM users ORDER BY id)`).Scan(&users)
	if want := "3:anna:h1:1:-:1:10:11:-:1:1 4:kid:h2:1:5:0:12:-:3:0:0"; users != want {
		t.Errorf("users = %q, want %q", users, want)
	}
	var invs string
	d.QueryRow(`SELECT group_concat(id||':'||label||':'||COALESCE(household_id,'-')||':'||new_household_name||':'||COALESCE(profile_id,'-')||':'||can_manage||':'||COALESCE(created_by_user,'-')||':'||COALESCE(used_at,'-')||':'||COALESCE(user_id,'-'), ' ')
		FROM (SELECT * FROM invitations ORDER BY id)`).Scan(&invs)
	if want := "7:by admin:1::5:0:-:-:- 8:by anna:-:Other:-:1:3:3:4"; invs != want {
		t.Errorf("invitations = %q, want %q", invs, want)
	}
	var libs int
	d.QueryRow(`SELECT COUNT(*) FROM invitation_libraries WHERE invitation_id = 8`).Scan(&libs)
	var nlibs int
	d.QueryRow(`SELECT COUNT(*) FROM libraries`).Scan(&nlibs)
	if libs != nlibs {
		t.Errorf("invitation libraries = %d, want %d", libs, nlibs)
	}
	// AUTOINCREMENT high-water marks: the id of deleted user 9 must not
	// come back.
	var seq int64
	d.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name = 'users'`).Scan(&seq)
	if seq != 9 {
		t.Errorf("users sequence = %d", seq)
	}
	// Checks, triggers, indexes and foreign keys are still there.
	for _, s := range []string{
		`UPDATE users SET profile_id = 5 WHERE id = 3`,                                                                    // admin trigger
		`INSERT INTO users(username,password_hash,household_id,profile_id,can_manage,created_at) VALUES('x','h',1,5,1,1)`, // CHECK
		`UPDATE users SET is_admin = 2 WHERE id = 4`,
		`INSERT INTO users(username,password_hash,household_id,created_at) VALUES('anna','h',1,1)`, // UNIQUE
		`INSERT INTO invitations(token_hash,household_id,new_household_name,created_at,expires_at) VALUES('i3',1,'x',1,2)`,
		`INSERT INTO invitations(token_hash,household_id,created_at,expires_at) VALUES('i3',99,1,2)`, // FK
	} {
		if _, err := d.Exec(s); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
	for _, idx := range []string{"users_household_id", "users_profile_id"} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&n)
		if n != 1 {
			t.Errorf("index %s missing", idx)
		}
	}
	for _, trg := range []string{"users_admin_no_profile_insert", "users_admin_no_profile_update"} {
		var n int
		d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name = ?`, trg).Scan(&n)
		if n != 1 {
			t.Errorf("trigger %s missing", trg)
		}
	}
	// Deleting a user still cascades and sets null where it did.
	if _, err := d.Exec(`DELETE FROM users WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM invitations WHERE id = 8`).Scan(&n)
	if n != 0 {
		t.Error("invitation of a deleted creator kept (created_by_user cascades)")
	}
	var by sql.NullInt64
	d.QueryRow(`SELECT created_by_user FROM users WHERE id = 4`).Scan(&by)
	if by.Valid {
		t.Errorf("created_by_user = %v after its creator was deleted", by)
	}
}

func TestMigrationV17AppSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 16)
	for _, s := range []string{
		`INSERT INTO users(id,username,password_hash,household_id,can_manage,created_at) VALUES(3,'anna','h1',1,0,10)`,
		`INSERT INTO devices(id,name,token_hash,kind,household_id,user_id) VALUES(11,'Browser','b1','browser',1,3)`,
		`INSERT INTO devices(id,name,token_hash,kind,household_id,user_id) VALUES(12,'Browser','b2','browser',1,3)`,
		`INSERT INTO user_sessions(token_hash,user_id,device_id,created_at,last_seen_at,stay_signed_in) VALUES('s1',3,11,5,6,1)`,
		`INSERT INTO user_sessions(token_hash,user_id,device_id,created_at,last_seen_at,stay_signed_in) VALUES('s2',3,12,7,8,0)`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var rows string
	d.QueryRow(`SELECT group_concat(token_hash||':'||app||':'||stay_signed_in||':'||created_at||':'||last_seen_at, ' ')
		FROM (SELECT * FROM user_sessions ORDER BY id)`).Scan(&rows)
	if want := "s1:0:1:5:6 s2:0:0:7:8"; rows != want {
		t.Errorf("sessions = %q, want %q", rows, want)
	}
	if _, err := d.Exec(`UPDATE user_sessions SET app = 1 WHERE token_hash = 's2'`); err != nil {
		t.Errorf("app = 1 refused: %v", err)
	}
	if _, err := d.Exec(`UPDATE user_sessions SET app = 2 WHERE token_hash = 's1'`); err == nil {
		t.Error("app = 2 accepted")
	}
}

// oldDB creates a database file at version len(migrations)-1 and closes it.
func oldDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "yomi.db")
	d := openAt(t, path, len(migrations)-1)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func backupNames(t *testing.T, path string) []string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Join(filepath.Dir(path), "backups"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func TestMigrateWritesBackupFirst(t *testing.T) {
	path := oldDB(t)
	n := len(migrations)
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	names := backupNames(t, path)
	re := regexp.MustCompile(fmt.Sprintf(`^yomi-v%d-\d{8}T\d{6}Z\.db$`, n-1))
	if len(names) != 1 || !re.MatchString(names[0]) {
		t.Fatalf("backups = %v", names)
	}
	v, err := SchemaVersion(filepath.Join(filepath.Dir(path), "backups", names[0]))
	if err != nil || v != n-1 {
		t.Fatalf("backup version = %d, %v; want %d", v, err, n-1)
	}
	if v, _ := SchemaVersion(path); v != n {
		t.Fatalf("database version = %d, want %d", v, n)
	}
}

func TestMigrateNoBackupForNewDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "backups")); !os.IsNotExist(err) {
		t.Fatalf("backups dir exists for a new database: %v", err)
	}
}

func TestMigrateKeepsThreeBackups(t *testing.T) {
	path := oldDB(t)
	dir := filepath.Join(filepath.Dir(path), "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := []string{
		"yomi-v1-20240101T000000Z.db", "yomi-v2-20240102T000000Z.db",
		"yomi-v3-20240103T000000Z.db", "yomi-v4-20240104T000000Z.db",
	}
	for _, n := range old {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	names := backupNames(t, path)
	if len(names) != 3 {
		t.Fatalf("backups = %v, want 3", names)
	}
	for _, n := range names {
		if n == old[0] || n == old[1] {
			t.Fatalf("oldest backup %s kept: %v", n, names)
		}
	}
}

func TestMigrateBackupFailureLeavesDatabaseUntouched(t *testing.T) {
	path := oldDB(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "backups"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Open(path)
	if err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("err = %v, want one mentioning backup", err)
	}
	if v, _ := SchemaVersion(path); v != len(migrations)-1 {
		t.Fatalf("version = %d, want %d", v, len(migrations)-1)
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	d := openAt(t, path, len(migrations))
	if _, err := d.Exec(`UPDATE schema_version SET version = ?`, len(migrations)+1); err != nil {
		t.Fatal(err)
	}
	d.Close()
	dir := filepath.Join(filepath.Dir(path), "backups")
	writeBackups(t, dir, "yomi-v1-20240101T000000Z.db", "yomi-v2-20240201T000000Z.db")
	_, err := Open(path)
	var nse *NewerSchemaError
	if !errors.As(err, &nse) {
		t.Fatalf("err = %v, want *NewerSchemaError", err)
	}
	if nse.Have != len(migrations)+1 || nse.Know != len(migrations) {
		t.Fatalf("have/know = %d/%d", nse.Have, nse.Know)
	}
	if filepath.Base(nse.Backup) != "yomi-v2-20240201T000000Z.db" {
		t.Fatalf("backup = %q", nse.Backup)
	}
	if nse.Error() == "" {
		t.Fatal("empty error text")
	}
}

func TestMigrateBackupNameUsesPinnedClock(t *testing.T) {
	path := oldDB(t)
	saved := now
	now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	t.Cleanup(func() { now = saved })
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	want := fmt.Sprintf("yomi-v%d-20260102T030405Z.db", len(migrations)-1)
	if names := backupNames(t, path); len(names) != 1 || names[0] != want {
		t.Fatalf("backups = %v, want %s", names, want)
	}
}

// writeBackups creates dir and the named dummy backup files in it.
func writeBackups(t *testing.T, dir string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateKeepsNewBackupWithClockBehind(t *testing.T) {
	path := oldDB(t)
	dir := filepath.Join(filepath.Dir(path), "backups")
	writeBackups(t, dir, "yomi-v1-20260101T000000Z.db", "yomi-v2-20260102T000000Z.db", "yomi-v3-20260103T000000Z.db")
	saved := now
	now = func() time.Time { return time.Unix(0, 0) }
	t.Cleanup(func() { now = saved })
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	want := fmt.Sprintf("yomi-v%d-19700101T000000Z.db", len(migrations)-1)
	names := backupNames(t, path)
	found := false
	for _, n := range names {
		found = found || n == want
	}
	if !found || len(names) != 3 {
		t.Fatalf("backups = %v, want 3 including %s", names, want)
	}
}

func TestBackupFor(t *testing.T) {
	dir := t.TempDir()
	if got := BackupFor(dir, 17); got != "" {
		t.Fatalf("empty dir: %q", got)
	}
	writeBackups(t, dir, "yomi-v17-20260101T000000Z.db", "yomi-v18-20260201T000000Z.db")
	if got := filepath.Base(BackupFor(dir, 17)); got != "yomi-v17-20260101T000000Z.db" {
		t.Fatalf("know 17: %q", got)
	}
	if got := BackupFor(dir, 16); got != "" {
		t.Fatalf("know 16: %q", got)
	}
	if got := filepath.Base(NewestBackup(dir)); got != "yomi-v18-20260201T000000Z.db" {
		t.Fatalf("newest: %q", got)
	}
}

func TestOpenNewerSchemaNamesOpenableBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	d := openAt(t, path, len(migrations))
	if _, err := d.Exec(`UPDATE schema_version SET version = ?`, len(migrations)+1); err != nil {
		t.Fatal(err)
	}
	d.Close()
	k := len(migrations)
	writeBackups(t, filepath.Join(filepath.Dir(path), "backups"),
		fmt.Sprintf("yomi-v%d-20260101T000000Z.db", k),
		fmt.Sprintf("yomi-v%d-20260201T000000Z.db", k+1))
	_, err := Open(path)
	var nse *NewerSchemaError
	if !errors.As(err, &nse) || filepath.Base(nse.Backup) != fmt.Sprintf("yomi-v%d-20260101T000000Z.db", k) {
		t.Fatalf("err = %v", err)
	}
}

func TestSchemaVersionWithoutTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`CREATE TABLE t (a INTEGER)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if v, err := SchemaVersion(path); err != nil || v != 0 {
		t.Fatalf("v = %d, err = %v", v, err)
	}
}

func TestSchemaVersionMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope.db")
	if _, err := SchemaVersion(path); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file was created: %v", err)
	}
}

func TestOpenWithInfoCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	d, created, err := OpenWithInfo(path)
	if err != nil || !created {
		t.Fatalf("first open: created=%v err=%v", created, err)
	}
	d.Close()
	d, created, err = OpenWithInfo(path)
	if err != nil || created {
		t.Fatalf("second open: created=%v err=%v", created, err)
	}
	d.Close()
}

func TestLatestVersion(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n, _ := version(t, d); n != LatestVersion() {
		t.Fatalf("LatestVersion() = %d, a new database has %d", LatestVersion(), n)
	}
}

func TestBackups(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"yomi-v10-20261102T000000Z.db", "yomi-v9-20261101T000000Z.db", "other.db", "yomi-v11-20261103T000000Z.db.tmp"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	got := Backups(dir)
	want := []string{filepath.Join(dir, "yomi-v9-20261101T000000Z.db"), filepath.Join(dir, "yomi-v10-20261102T000000Z.db")}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Backups = %v, want %v", got, want)
	}
	if got := Backups(filepath.Join(dir, "missing")); len(got) != 0 {
		t.Fatalf("Backups of a missing folder = %v", got)
	}
}

// Version 19: profiles.hide_spoilers, on for existing and new profiles.
func TestMigrationV19HideSpoilers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 18)
	if _, err := old.Exec(`INSERT INTO profiles(id,name) VALUES(5,'Anna')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var v int
	if err := d.QueryRow(`SELECT hide_spoilers FROM profiles WHERE id = 5`).Scan(&v); err != nil || v != 1 {
		t.Fatalf("existing profile: hide_spoilers = %d, %v", v, err)
	}
	if _, err := d.Exec(`INSERT INTO profiles(id,name) VALUES(6,'Bob')`); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT hide_spoilers FROM profiles WHERE id = 6`).Scan(&v); err != nil || v != 1 {
		t.Fatalf("new profile: hide_spoilers = %d, %v", v, err)
	}
}

// Version 20: TMDB collections (collections) and items.collection_id; deleting
// a collection unlinks its movies.
func TestMigrationV20Collections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 19)
	if _, err := old.Exec(`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m');
		INSERT INTO items(id,kind,library_id,title) VALUES(7,'movie',1,'Alien')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var cid sql.NullInt64
	if err := d.QueryRow(`SELECT collection_id FROM items WHERE id = 7`).Scan(&cid); err != nil || cid.Valid {
		t.Fatalf("existing movie: collection_id = %v, %v", cid, err)
	}
	if _, err := d.Exec(`INSERT INTO collections(id,tmdb_id,name,overview,poster,poster_src,backdrop,backdrop_src)
		VALUES(3,8091,'Alien Collection','',' p','u','b','v')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO collections(tmdb_id,name) VALUES(8091,'dup')`); err == nil {
		t.Fatal("a second collection with the same tmdb_id was accepted")
	}
	if _, err := d.Exec(`UPDATE items SET collection_id = 3 WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM collections WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT collection_id FROM items WHERE id = 7`).Scan(&cid); err != nil || cid.Valid {
		t.Fatalf("after deleting the collection: collection_id = %v, %v", cid, err)
	}
}

// Version 21: subtitles and subtitle_jobs; both follow their file on delete.
func TestMigrationV21Subtitles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 20)
	if _, err := old.Exec(`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m');
		INSERT INTO items(id,kind,library_id,title) VALUES(7,'movie',1,'Alien');
		INSERT INTO files(id,item_id,path,size,mtime) VALUES(9,7,'/m/Alien.mkv',1,1)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO subtitles(file_id,kind,path,language) VALUES(9,'sidecar','/m/Alien.nl.srt','nl')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO subtitles(file_id,kind,path) VALUES(9,'sidecar','/m/Alien.nl.srt')`); err == nil {
		t.Fatal("duplicate path accepted")
	}
	if _, err := d.Exec(`INSERT INTO subtitles(file_id,kind,path) VALUES(9,'bogus','/m/x.srt')`); err == nil {
		t.Fatal("unknown kind accepted")
	}
	var status string
	if err := d.QueryRow(`SELECT status FROM subtitles WHERE path = '/m/Alien.nl.srt'`).Scan(&status); err != nil || status != "unchecked" {
		t.Fatalf("default status = %q, %v", status, err)
	}
	if _, err := d.Exec(`INSERT INTO subtitle_jobs(file_id,language) VALUES(9,'nl')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO subtitle_jobs(file_id,language) VALUES(9,'nl')`); err == nil {
		t.Fatal("duplicate job accepted")
	}
	if _, err := d.Exec(`DELETE FROM files WHERE id = 9`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT (SELECT COUNT(*) FROM subtitles) + (SELECT COUNT(*) FROM subtitle_jobs)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left after deleting the file: %d, %v", n, err)
	}
}

// Version 21 also: a deleted record of a file Yomi wrote leaves its path
// and fingerprint in subtitle_orphans, also when the media file's delete
// cascades; files get sub_langs and video_width (NULL until read).
func TestMigrationV21OrphansAndFileColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 20)
	if _, err := old.Exec(`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m');
		INSERT INTO items(id,kind,library_id,title) VALUES(7,'movie',1,'Alien');
		INSERT INTO files(id,item_id,path,size,mtime) VALUES(9,7,'/m/Alien.mkv',1,1)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var langs sql.NullString
	var width sql.NullInt64
	if err := d.QueryRow(`SELECT sub_langs, video_width FROM files WHERE id = 9`).Scan(&langs, &width); err != nil || langs.Valid || width.Valid {
		t.Fatalf("existing file: sub_langs %v video_width %v, %v", langs, width, err)
	}
	if _, err := d.Exec(`INSERT INTO subtitles(file_id,kind,path,language,written_by_yomi,fingerprint) VALUES(9,'download','/m/Alien.nl.srt','nl',1,'3:5');
		INSERT INTO subtitles(file_id,kind,path,language) VALUES(9,'sidecar','/m/Alien.en.srt','en')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM files WHERE id = 9`); err != nil {
		t.Fatal(err)
	}
	rows, err := d.Query(`SELECT path, fingerprint FROM subtitle_orphans`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var p, fp string
		rows.Scan(&p, &fp)
		got = append(got, p+" "+fp)
	}
	if len(got) != 1 || got[0] != "/m/Alien.nl.srt 3:5" {
		t.Fatalf("orphans %v (only Yomi's file, with its fingerprint)", got)
	}
}

// Version 22: profile language settings and track_choices.
func TestMigrationV22ProfileLanguages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 21)
	if _, err := old.Exec(`INSERT INTO profiles(id,name) VALUES(1,'Anna')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var a, m, s string
	if err := d.QueryRow(`SELECT audio_language, subtitle_mode, subtitle_language FROM profiles WHERE id = 1`).Scan(&a, &m, &s); err != nil || a != "" || m != "off" || s != "" {
		t.Fatalf("defaults = %q %q %q, %v", a, m, s, err)
	}
	if _, err := d.Exec(`UPDATE profiles SET subtitle_mode = 'sometimes' WHERE id = 1`); err == nil {
		t.Fatal("unknown subtitle_mode accepted")
	}
	if _, err := d.Exec(`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m');
		INSERT INTO items(id,kind,library_id,title) VALUES(7,'movie',1,'Alien');
		INSERT INTO track_choices(profile_id,title_id,audio_language,subtitle_language,updated_at) VALUES(1,7,'nl','',5)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM items WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM track_choices`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("track_choices after item delete = %d, %v", n, err)
	}
}

// Version 23: episode_numbers, keyed by path.
func TestMigrationV23EpisodeNumbers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	openAt(t, path, 22).Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO episode_numbers(path, season, episode) VALUES('/tv/a.mkv', 1, 5)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO episode_numbers(path, season, episode) VALUES('/tv/a.mkv', 1, 6)`); err == nil {
		t.Fatal("second number for one path accepted")
	}
	if _, err := d.Exec(`INSERT INTO episode_numbers(path, season, episode) VALUES('/tv/b.mkv', 1, 0)`); err == nil {
		t.Fatal("episode 0 accepted")
	}
}

// Version 24: provider-neutral subtitle columns and settings.
func TestMigrateV24Subtitles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 23)
	for _, q := range []string{
		`INSERT INTO libraries(id,kind,path) VALUES(1,'movies','/m')`,
		`INSERT INTO items(id,kind,library_id,title) VALUES(7,'movie',1,'Alien')`,
		`INSERT INTO files(id,item_id,path) VALUES(1,7,'/m/a.mkv')`,
		`INSERT INTO subtitles(file_id,kind,path,opensubtitles_file_id) VALUES(1,'download','/m/a.nl.srt',42)`,
		`INSERT INTO subtitles(file_id,kind,path) VALUES(1,'sidecar','/m/a.en.srt')`,
		`INSERT INTO subtitle_jobs(file_id,language,rejected) VALUES(1,'nl','[7,8]')`,
		`INSERT INTO subtitle_jobs(file_id,language,rejected) VALUES(1,'en','[]')`,
		`INSERT INTO settings(key,value) VALUES('opensubtitles_api_key','k'),('opensubtitles_username','u'),('subtitle_quota_state','{"day":"x"}')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	str := func(q string, args ...any) string {
		t.Helper()
		var s string
		if err := d.QueryRow(q, args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	if p, r := str(`SELECT provider FROM subtitles WHERE kind='download'`), str(`SELECT provider_ref FROM subtitles WHERE kind='download'`); p != "opensubtitles" || r != "42" {
		t.Errorf("download = %q %q", p, r)
	}
	if p, r := str(`SELECT provider FROM subtitles WHERE kind='sidecar'`), str(`SELECT provider_ref FROM subtitles WHERE kind='sidecar'`); p != "" || r != "" {
		t.Errorf("sidecar = %q %q", p, r)
	}
	if got := str(`SELECT rejected FROM subtitle_jobs WHERE language='nl'`); got != `["opensubtitles:7","opensubtitles:8"]` {
		t.Errorf("rejected = %s", got)
	}
	if got := str(`SELECT rejected FROM subtitle_jobs WHERE language='en'`); got != `[]` {
		t.Errorf("empty rejected = %s", got)
	}
	if got := str(`SELECT value FROM settings WHERE key='subtitle_providers'`); got != `[{"id":"opensubtitles","enabled":true}]` {
		t.Errorf("providers = %s", got)
	}
	if got := str(`SELECT value FROM settings WHERE key='subtitle_quota.opensubtitles'`); got != `{"day":"x"}` {
		t.Errorf("quota = %s", got)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM settings WHERE key IN ('opensubtitles_api_key','subtitle_quota_state')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("leftover settings = %d, %v", n, err)
	}
	if _, err := d.Exec(`SELECT opensubtitles_file_id FROM subtitles`); err == nil {
		t.Error("opensubtitles_file_id still there")
	}
}

// The providers row and the login marker follow the stored key and user.
// Whatever v24 stored (on only with a key and a user name), v25 turns
// OpenSubtitles on: it works without an account.
func TestMigrateProvidersRowOn(t *testing.T) {
	for _, c := range []struct {
		key, user string
		enabled   bool
	}{
		{"k", "u", true},
		{"k", "", true},
		{"", "u", true},
		{"", "", true},
	} {
		path := filepath.Join(t.TempDir(), "yomi.db")
		old := openAt(t, path, 23)
		if c.key != "" {
			if _, err := old.Exec(`INSERT INTO settings(key,value) VALUES('opensubtitles_api_key',?)`, c.key); err != nil {
				t.Fatal(err)
			}
		}
		if c.user != "" {
			if _, err := old.Exec(`INSERT INTO settings(key,value) VALUES('opensubtitles_username',?)`, c.user); err != nil {
				t.Fatal(err)
			}
		}
		old.Close()
		d, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v string
		want := fmt.Sprintf(`[{"id":"opensubtitles","enabled":%t}]`, c.enabled)
		if err := d.QueryRow(`SELECT value FROM settings WHERE key='subtitle_providers'`).Scan(&v); err != nil || v != want {
			t.Errorf("%+v: providers = %q, %v", c, v, err)
		}
		d.Close()
	}
}

// v26 starts the metadata re-fetch over (posters and collection images by
// language), but only on a server with matched titles or collections.
func TestMigrateRefetchImages(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup string
		want  string
	}{
		{"empty library", ``, ""},
		{"a matched movie", `INSERT INTO items(kind, library_id, title, sort_title, tmdb_id, added_at)
			VALUES('movie', (SELECT id FROM libraries), 'Alien', 'alien', 348, 0)`, `{"language":"","after":0}`},
		{"an unfinished re-fetch starts over", `INSERT INTO items(kind, library_id, title, sort_title, tmdb_id, added_at)
			VALUES('movie', (SELECT id FROM libraries), 'Alien', 'alien', 348, 0);
			INSERT INTO settings(key, value) VALUES('metadata_refetch', '{"language":"nl-NL","after":40}')`, `{"language":"","after":0}`},
	} {
		path := filepath.Join(t.TempDir(), "yomi.db")
		old := openAt(t, path, 25)
		if _, err := old.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/films')`); err != nil {
			t.Fatal(err)
		}
		if c.setup != "" {
			if _, err := old.Exec(c.setup); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		old.Close()
		d, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v string
		err = d.QueryRow(`SELECT value FROM settings WHERE key = 'metadata_refetch'`).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			v, err = "", nil
		}
		if err != nil || v != c.want {
			t.Errorf("%s: marker %q, %v; want %q", c.name, v, err, c.want)
		}
		d.Close()
	}
}

// v27 adds subtitles.check_note and has the unchecked sidecars and downloads
// checked once more; decided ones keep their check.
func TestMigrateSubtitleCheckNote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 26)
	for _, q := range []string{
		`INSERT INTO libraries(id, kind, path) VALUES(1, 'movies', '/m')`,
		`INSERT INTO items(id, kind, library_id, title, sort_title, added_at) VALUES(1, 'movie', 1, 'A', 'a', 0)`,
		`INSERT INTO files(id, item_id, path) VALUES(9, 1, '/m/a.mkv')`,
		`INSERT INTO subtitles(file_id, kind, path, language, status, checked_mtime) VALUES(9, 'sidecar', '/m/a.nl.srt', 'nl', 'unchecked', 50)`,
		`INSERT INTO subtitles(file_id, kind, path, language, status, checked_mtime) VALUES(9, 'sidecar', '/m/a.en.srt', 'en', 'in_sync', 60)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	rows, err := d.Query(`SELECT language, checked_mtime, check_note FROM subtitles ORDER BY language`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var l, note string
		var m int64
		if err := rows.Scan(&l, &m, &note); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s:%d:%q", l, m, note))
	}
	if want := []string{`en:60:""`, `nl:0:""`}; !slices.Equal(got, want) {
		t.Fatalf("subtitles %v, want %v", got, want)
	}
}

func TestMigrationV32FinishedAtTheEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 31)
	for _, s := range []string{
		`INSERT INTO libraries(id, kind, path) VALUES(1, 'movies', '/m')`,
		`INSERT INTO items(id, kind, library_id, title) VALUES(1, 'movie', 1, 'A'), (2, 'movie', 1, 'B'), (3, 'movie', 1, 'C'), (4, 'movie', 1, 'D'), (5, 'movie', 1, 'E')`,
		`INSERT INTO profiles(id, name) VALUES(1, 'P')`,
		// finished at 95 %, at credits (85 %), watched again to 30 %, in progress, marked without a duration
		`INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at) VALUES
			(1, 1, 950, 1000, 1, 1), (1, 2, 850, 1000, 1, 1), (1, 3, 300, 1000, 1, 1), (1, 4, 400, 1000, 0, 1), (1, 5, 0, 0, 1, 1)`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for item, want := range map[int]float64{1: 1000, 2: 1000, 3: 300, 4: 400, 5: 0} {
		var pos float64
		if err := d.QueryRow(`SELECT position_s FROM progress WHERE item_id = ?`, item).Scan(&pos); err != nil || pos != want {
			t.Errorf("item %d: position %v, %v; want %v", item, pos, err, want)
		}
	}
}

func TestMigrationV34Trailers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yomi.db")
	old := openAt(t, path, 33)
	for _, s := range []string{
		`INSERT INTO libraries(id, kind, path) VALUES(1, 'movies', '/m')`,
		`INSERT INTO items(id, kind, library_id, title) VALUES(1, 'movie', 1, 'A')`,
	} {
		if _, err := old.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var key sql.NullString
	if err := d.QueryRow(`SELECT trailer_key FROM items WHERE id = 1`).Scan(&key); err != nil || key.Valid {
		t.Fatalf("trailer_key = %v, %v; want NULL", key, err)
	}
	if _, err := d.Exec(`INSERT INTO trailers(item_id, path) VALUES(1, '/m/A/trailer.mkv')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO trailers(item_id, path) VALUES(1, '/m/A/trailer.mkv')`); err == nil {
		t.Fatal("duplicate path accepted")
	}
	var size, mtime int64
	var probe, problem string
	if err := d.QueryRow(`SELECT size, mtime, probe_json, problem FROM trailers WHERE item_id = 1`).Scan(&size, &mtime, &probe, &problem); err != nil || size != 0 || mtime != 0 || probe != "" || problem != "" {
		t.Fatalf("defaults %d %d %q %q, %v", size, mtime, probe, problem, err)
	}
	if _, err := d.Exec(`DELETE FROM items WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM trailers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("trailers after item delete: %d, %v", n, err)
	}
}

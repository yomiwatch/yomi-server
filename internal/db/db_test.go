package db

import (
	"database/sql"
	"path/filepath"
	"testing"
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
			t.Errorf("tabel %s ontbreekt (n=%d, err=%v)", tbl, n, err)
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
	if n, rows := version(t, d); n != 1 || rows != 1 {
		t.Fatalf("versie=%d rijen=%d, verwacht 1/1", n, rows)
	}
	var v string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key='a'`).Scan(&v); err != nil || v != "b" {
		t.Fatalf("data verloren: %q %v", v, err)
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
		`INSERT INTO items(id,kind,library_id,title) VALUES(1,'serie',1,'S')`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season) VALUES(2,'seizoen',1,1,'S1',1)`,
		`INSERT INTO items(id,kind,parent_id,library_id,title,season,episode) VALUES(3,'aflevering',2,1,'E1',1,1)`,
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
			t.Errorf("%s: %d rijen over", tbl, n)
		}
	}
}

package library

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "yomi.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for _, q := range []string{
		`INSERT INTO libraries(kind, path) VALUES('movies', '/a')`,
		`INSERT INTO libraries(kind, path) VALUES('movies', '/b')`,
		`INSERT INTO profiles(name) VALUES('p1')`,
		`INSERT INTO profiles(name) VALUES('p2')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func movie(t *testing.T, d *sql.DB, lib int64, tmdb any, status string, addedAt int64, file string) int64 {
	t.Helper()
	r, err := d.Exec(`INSERT INTO items(kind, library_id, title, sort_title, tmdb_id, status, added_at)
		VALUES('movie', ?, 'Big Buck Bunny', 'big buck bunny', ?, ?, ?)`, lib, tmdb, status, addedAt)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	if _, err := d.Exec(`INSERT INTO files(item_id, path) VALUES(?, ?)`, id, file); err != nil {
		t.Fatal(err)
	}
	return id
}

func count(t *testing.T, d *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMergeMovieVersions(t *testing.T) {
	d := testDB(t)
	a := movie(t, d, 1, 10, "ok", 200, "/a/1080.mkv")
	b := movie(t, d, 1, 10, "ok", 100, "/a/2160.mkv")
	d.Exec(`UPDATE items SET rating_override = 12 WHERE id = ?`, b)
	d.Exec(`INSERT INTO events(at, kind, item_id, data_json) VALUES(1, 'items_added', ?, '{}')`, b)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// profile 1: survivor not watched, other watched. profile 2: positions 100 vs 900.
	mustExec(`INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at) VALUES(1, ?, 50, 100, 0, 5)`, a)
	mustExec(`INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at) VALUES(1, ?, 100, 100, 1, 3)`, b)
	mustExec(`INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at) VALUES(2, ?, 100, 1000, 0, 7)`, a)
	mustExec(`INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at) VALUES(2, ?, 900, 1000, 0, 9)`, b)
	mustExec(`INSERT INTO favorites(profile_id, item_id, added_at) VALUES(1, ?, 40)`, a)
	mustExec(`INSERT INTO favorites(profile_id, item_id, added_at) VALUES(1, ?, 20)`, b)
	mustExec(`INSERT INTO favorites(profile_id, item_id, added_at) VALUES(2, ?, 30)`, b)

	got, err := MergeMovieVersions(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ItemID != a || got[0].LibraryID != 1 || got[0].Versions != 2 || got[0].Title != "Big Buck Bunny" {
		t.Fatalf("merged = %+v", got)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM items WHERE id = ?`, b); n != 0 {
		t.Fatal("other item still there")
	}
	if n := count(t, d, `SELECT COUNT(*) FROM files WHERE item_id = ?`, a); n != 2 {
		t.Fatalf("files = %d", n)
	}
	var watched int
	var pos float64
	var upd int64
	d.QueryRow(`SELECT watched, position_s, updated_at FROM progress WHERE profile_id = 1 AND item_id = ?`, a).Scan(&watched, &pos, &upd)
	if watched != 1 || upd != 5 {
		t.Fatalf("p1 progress watched=%d upd=%d", watched, upd)
	}
	d.QueryRow(`SELECT watched, position_s, updated_at FROM progress WHERE profile_id = 2 AND item_id = ?`, a).Scan(&watched, &pos, &upd)
	if watched != 0 || pos != 900 || upd != 9 {
		t.Fatalf("p2 progress watched=%d pos=%v upd=%d", watched, pos, upd)
	}
	var added int64
	d.QueryRow(`SELECT added_at FROM favorites WHERE profile_id = 1 AND item_id = ?`, a).Scan(&added)
	if added != 20 || count(t, d, `SELECT COUNT(*) FROM favorites WHERE item_id = ?`, a) != 2 {
		t.Fatalf("favorites added_at=%d", added)
	}
	var ro sql.NullInt64
	var at int64
	d.QueryRow(`SELECT rating_override, added_at FROM items WHERE id = ?`, a).Scan(&ro, &at)
	if ro.Int64 != 12 || at != 100 {
		t.Fatalf("override=%v added_at=%d", ro, at)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM events WHERE item_id IS NULL AND kind = 'items_added'`); n != 1 {
		t.Fatal("event should keep its row with a null item")
	}
	// Idempotent.
	if got, _ := MergeMovieVersions(context.Background(), d); len(got) != 0 {
		t.Fatalf("second run merged %+v", got)
	}
}

func TestMergeLeavesOthersAlone(t *testing.T) {
	d := testDB(t)
	movie(t, d, 1, 10, "ok", 1, "/a/1.mkv")
	movie(t, d, 2, 10, "ok", 1, "/b/1.mkv")           // other library
	movie(t, d, 1, 20, "unrecognized", 1, "/a/2.mkv") // unrecognized
	movie(t, d, 1, 20, "unrecognized", 1, "/a/3.mkv")
	movie(t, d, 1, nil, "ok", 1, "/a/4.mkv") // no tmdb id
	movie(t, d, 1, nil, "ok", 1, "/a/5.mkv")
	got, err := MergeMovieVersions(context.Background(), d)
	if err != nil || len(got) != 0 {
		t.Fatalf("merged %+v, err %v", got, err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM items`); n != 6 {
		t.Fatalf("items = %d", n)
	}
}

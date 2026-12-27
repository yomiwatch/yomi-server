package library

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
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
	a := movie(t, d, 1, 10, "ok", 200, "/a/Big Buck Bunny (2008)/Big Buck Bunny (2008) 1080p.mkv")
	b := movie(t, d, 1, 10, "ok", 100, "/a/Big Buck Bunny 2008 2160p/bbb.mkv")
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

	bFile := count(t, d, `SELECT id FROM files WHERE item_id = ?`, b)
	got, err := MergeMovieVersions(context.Background(), d, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].From) != 1 || got[0].From[0].ItemID != b ||
		len(got[0].From[0].FileIDs) != 1 || got[0].From[0].FileIDs[0] != int64(bFile) {
		t.Fatalf("merged from = %+v", got)
	}
	if m := Moved(got); len(m) != 1 || m[b] != a {
		t.Fatalf("moved = %v", m)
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
	if got, _ := MergeMovieVersions(context.Background(), d, 0); len(got) != 0 {
		t.Fatalf("second run merged %+v", got)
	}
}

func TestMergeLeavesOthersAlone(t *testing.T) {
	d := testDB(t)
	movie(t, d, 1, 10, "ok", 1, "/a/Film (2001) 1.mkv")
	movie(t, d, 2, 10, "ok", 1, "/b/Film (2001) 1.mkv")           // other library
	movie(t, d, 1, 20, "unrecognized", 1, "/a/Film (2001) 2.mkv") // unrecognized
	movie(t, d, 1, 20, "unrecognized", 1, "/a/Film (2001) 3.mkv")
	movie(t, d, 1, nil, "ok", 1, "/a/Film (2001) 4.mkv") // no tmdb id
	movie(t, d, 1, nil, "ok", 1, "/a/Film (2001) 5.mkv")
	got, err := MergeMovieVersions(context.Background(), d, 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("merged %+v, err %v", got, err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM items`); n != 6 {
		t.Fatalf("items = %d", n)
	}
}

// Automatically only movies whose file names carry the same, known year
// merge: a remake TMDB mixed up or a name without a year stays apart.
func TestMergeAutoComparesYears(t *testing.T) {
	d := testDB(t)
	a := movie(t, d, 1, 10, "ok", 1, "/a/Dune (1984).mkv")
	movie(t, d, 1, 10, "ok", 1, "/a/Dune (2021).mkv")
	c := movie(t, d, 1, 10, "ok", 1, "/a/Dune (1984) 2160p.mkv")
	movie(t, d, 1, 10, "ok", 1, "/a/Dune.mkv") // no year
	movie(t, d, 1, 30, "ok", 1, "/a/Other.mkv")
	movie(t, d, 1, 30, "ok", 1, "/a/Other 2160p.mkv")
	got, err := MergeMovieVersions(context.Background(), d, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ItemID != a || got[0].From[0].ItemID != c {
		t.Fatalf("merged = %+v", got)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM items`); n != 5 {
		t.Fatalf("items = %d, want 5", n)
	}
}

// A manual match merges the item's group whatever the years say, and
// leaves other groups alone.
func TestMergeManualIgnoresYears(t *testing.T) {
	d := testDB(t)
	a := movie(t, d, 1, 10, "ok", 1, "/a/Dune (1984).mkv")
	b := movie(t, d, 1, 10, "ok", 1, "/a/Dune.mkv")
	movie(t, d, 1, 30, "ok", 1, "/a/Other.mkv")
	movie(t, d, 1, 30, "ok", 1, "/a/Other 2160p.mkv")
	got, err := MergeMovieVersions(context.Background(), d, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ItemID != a || got[0].Versions != 2 {
		t.Fatalf("merged = %+v", got)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM items`); n != 3 {
		t.Fatalf("items = %d, want 3", n)
	}
}

// The survivor's status follows its files afterwards: a broken survivor
// with a good version from the other movie is no longer a problem.
func TestMergeRecomputesStatus(t *testing.T) {
	d := testDB(t)
	a := movie(t, d, 1, 10, "problem", 1, "/a/Film (2001) 1080p.mkv")
	d.Exec(`UPDATE files SET problem = 'broken' WHERE item_id = ?`, a)
	movie(t, d, 1, 10, "ok", 1, "/a/Film (2001) 2160p.mkv")
	if _, err := MergeMovieVersions(context.Background(), d, 0); err != nil {
		t.Fatal(err)
	}
	var status string
	d.QueryRow(`SELECT status FROM items WHERE id = ?`, a).Scan(&status)
	if status != "ok" {
		t.Fatalf("status = %q, want ok", status)
	}
}

// A group that fails does not stop the others; the error is returned.
func TestMergeFailingGroupContinues(t *testing.T) {
	d := testDB(t)
	movie(t, d, 1, 10, "ok", 1, "/a/Film (2001) 1.mkv")
	bad := movie(t, d, 1, 10, "ok", 1, "/a/Film (2001) 2.mkv")
	good := movie(t, d, 1, 20, "ok", 1, "/a/Other (2002) 1.mkv")
	movie(t, d, 1, 20, "ok", 1, "/a/Other (2002) 2.mkv")
	if _, err := d.Exec(`CREATE TRIGGER no_delete BEFORE DELETE ON items WHEN old.id = ` +
		itoa(bad) + ` BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	got, err := MergeMovieVersions(context.Background(), d, 0)
	if err == nil {
		t.Fatal("want an error")
	}
	if len(got) != 1 || got[0].ItemID != good {
		t.Fatalf("merged = %+v", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Track choices move to the surviving movie; when both versions have one
// for a profile, the newer wins.
func TestMergeKeepsTrackChoices(t *testing.T) {
	d := testDB(t)
	a := movie(t, d, 1, 10, "ok", 200, "/a/Film (2001)/Film (2001) 1080p.mkv")
	b := movie(t, d, 1, 10, "ok", 100, "/a/Film (2001) 2160p/f.mkv")
	c := movie(t, d, 1, 10, "ok", 300, "/a/Film (2001) 720p/f.mkv")
	for _, q := range []struct {
		profile, item int64
		audio         string
		at            int64
	}{
		{1, a, "en", 5}, {1, b, "ja", 9}, // p1: the other's is newer
		{2, a, "nl", 9}, {2, b, "de", 5}, // p2: the survivor's is newer
		{2, c, "fr", 1}, // p2: older still
	} {
		if _, err := d.Exec(`INSERT INTO track_choices(profile_id, title_id, audio_language, subtitle_language, updated_at)
			VALUES(?, ?, ?, 'en', ?)`, q.profile, q.item, q.audio, q.at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := MergeMovieVersions(context.Background(), d, 0)
	if err != nil || len(got) != 1 || got[0].ItemID != a {
		t.Fatalf("merged %+v, err %v", got, err)
	}
	audio := func(profile int64) (string, int64) {
		t.Helper()
		var s string
		var at int64
		if err := d.QueryRow(`SELECT audio_language, updated_at FROM track_choices WHERE profile_id = ? AND title_id = ?`, profile, a).Scan(&s, &at); err != nil {
			t.Fatal(err)
		}
		return s, at
	}
	if s, at := audio(1); s != "ja" || at != 9 {
		t.Fatalf("p1 = %s %d", s, at)
	}
	if s, at := audio(2); s != "nl" || at != 9 {
		t.Fatalf("p2 = %s %d", s, at)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM track_choices`); n != 2 {
		t.Fatalf("rows = %d", n)
	}
}

func TestMergeKeepsContinueHidden(t *testing.T) {
	d := testDB(t)
	a := movie(t, d, 1, 10, "ok", 200, "/a/Big Buck Bunny (2008)/Big Buck Bunny (2008) 1080p.mkv")
	b := movie(t, d, 1, 10, "ok", 100, "/a/Big Buck Bunny 2008 2160p/bbb.mkv")
	for _, q := range []struct {
		profile, item, at int64
	}{{1, b, 50}, {2, a, 30}, {2, b, 40}} {
		if _, err := d.Exec(`INSERT INTO continue_hidden(profile_id, item_id, hidden_at) VALUES(?, ?, ?)`, q.profile, q.item, q.at); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := MergeMovieVersions(context.Background(), d, 0); err != nil {
		t.Fatal(err)
	}
	for profile, want := range map[int64]int{1: 50, 2: 40} {
		var at int
		if err := d.QueryRow(`SELECT hidden_at FROM continue_hidden WHERE profile_id = ? AND item_id = ?`, profile, a).Scan(&at); err != nil || at != want {
			t.Fatalf("profile %d: hidden_at = %d, %v; want %d", profile, at, err, want)
		}
	}
}

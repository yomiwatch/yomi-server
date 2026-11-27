package events

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/scan"
)

func testLog(t *testing.T) (*Log, *sql.DB, *time.Time) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	return New(d, func() time.Time { return now }), d, &now
}

func TestLogKeepsNewest500(t *testing.T) {
	l, d, _ := testLog(t)
	ctx := context.Background()
	for i := range 510 {
		if err := l.Add(ctx, Event{Kind: "hardware_tested", Data: map[string]any{"n": i}}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 500 {
		t.Fatalf("events = %d, want 500", n)
	}
	list, err := l.List(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 200 || list[0].Data["n"] != float64(509) {
		t.Fatalf("newest = %v (len %d), want n 509", list[0].Data, len(list))
	}
	var oldest int
	if err := d.QueryRow(`SELECT json_extract(data_json, '$.n') FROM events ORDER BY id LIMIT 1`).Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if oldest != 10 {
		t.Fatalf("oldest kept = %d, want 10 (0-9 gone)", oldest)
	}
}

func TestListOrder(t *testing.T) {
	l, d, now := testLog(t)
	ctx := context.Background()
	r, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/movies')`)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := r.LastInsertId()
	if err := l.Add(ctx, Event{Kind: "admin_granted", Data: map[string]any{"username": "bob"}}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	if err := l.Add(ctx, Event{Kind: "scan_failed", LibraryID: &lib, Data: map[string]any{"code": "scan_failed"}}); err != nil {
		t.Fatal(err)
	}
	if err := l.Add(ctx, Event{Kind: "hardware_tested"}); err != nil {
		t.Fatal(err)
	}
	list, err := l.List(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Kind != "hardware_tested" || list[1].Kind != "scan_failed" {
		t.Fatalf("list = %+v, want hardware_tested, scan_failed", list)
	}
	if list[0].Data == nil || len(list[0].Data) != 0 {
		t.Fatalf("data without fields = %v, want {}", list[0].Data)
	}
	if list[1].LibraryID == nil || *list[1].LibraryID != lib || list[1].ItemID != nil || list[1].DeviceID != nil {
		t.Fatalf("ids = %+v", list[1])
	}
	if !list[1].At.Equal(now.UTC()) || list[1].At.Location() != time.UTC {
		t.Fatalf("at = %v, want %v UTC", list[1].At, *now)
	}
	all, err := l.List(ctx, 0) // out of range: clamped to at least 1
	if err != nil || len(all) != 1 {
		t.Fatalf("limit 0: %d events, err %v", len(all), err)
	}
	all, err = l.List(ctx, 1000)
	if err != nil || len(all) != 3 || all[2].Kind != "admin_granted" || all[2].Data["username"] != "bob" {
		t.Fatalf("all = %+v, err %v", all, err)
	}
}

func addItem(t *testing.T, d *sql.DB, kind string, parent any, lib int64, title, status string, addedAt int64, file string) int64 {
	t.Helper()
	r, err := d.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, status, added_at) VALUES(?, ?, ?, ?, lower(?), ?, ?)`,
		kind, parent, lib, title, title, status, addedAt)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	if file != "" {
		if _, err := d.Exec(`INSERT INTO files(item_id, path) VALUES(?, ?)`, id, file); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestRecordScanTitle(t *testing.T) {
	l, d, now := testLog(t)
	ctx := context.Background()
	r, _ := d.Exec(`INSERT INTO libraries(kind, path) VALUES('series', '/media/series')`)
	lib, _ := r.LastInsertId()
	start := *now
	at := start.Unix()
	addItem(t, d, "movie", nil, lib, "Old", "ok", at-100, "/media/old.mkv")

	latest := func() Event {
		t.Helper()
		list, err := l.List(ctx, 1)
		if err != nil || len(list) != 1 {
			t.Fatalf("list: %v %v", list, err)
		}
		return list[0]
	}

	// One new movie: its title.
	addItem(t, d, "movie", nil, lib, "Alien", "ok", at, "/media/alien.mkv")
	if _, err := l.RecordScan(ctx, lib, start, scan.Result{Added: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if e := latest(); e.Kind != "items_added" || e.Data["count"] != float64(1) || e.Data["title"] != "Alien" || *e.LibraryID != lib {
		t.Fatalf("one movie: %+v", e)
	}

	// Episodes of one series: the series title.
	*now = now.Add(time.Hour)
	start = *now
	at = start.Unix()
	series := addItem(t, d, "series", nil, lib, "Dark", "ok", at, "")
	season := addItem(t, d, "season", series, lib, "Season 1", "ok", at, "")
	addItem(t, d, "episode", season, lib, "Episode 1", "ok", at, "/media/dark/1.mkv")
	addItem(t, d, "episode", season, lib, "Episode 2", "ok", at, "/media/dark/2.mkv")
	if _, err := l.RecordScan(ctx, lib, start, scan.Result{Added: 2}, nil); err != nil {
		t.Fatal(err)
	}
	if e := latest(); e.Data["count"] != float64(2) || e.Data["title"] != "Dark" {
		t.Fatalf("one series: %+v", e)
	}

	// Two series: no title.
	*now = now.Add(time.Hour)
	start = *now
	at = start.Unix()
	addItem(t, d, "episode", season, lib, "Episode 3", "ok", at, "/media/dark/3.mkv")
	other := addItem(t, d, "series", nil, lib, "Lost", "ok", at, "")
	sn := addItem(t, d, "season", other, lib, "Season 1", "ok", at, "")
	addItem(t, d, "episode", sn, lib, "Episode 1", "ok", at, "/media/lost/1.mkv")
	if _, err := l.RecordScan(ctx, lib, start, scan.Result{Added: 2}, nil); err != nil {
		t.Fatal(err)
	}
	if e := latest(); e.Data["count"] != float64(2) || e.Data["title"] != nil {
		t.Fatalf("two series: %+v", e)
	}

	// Nothing added: no event; a failed scan: scan_failed.
	*now = now.Add(time.Hour)
	if _, err := l.RecordScan(ctx, lib, *now, scan.Result{Updated: 4}, nil); err != nil {
		t.Fatal(err)
	}
	if e := latest(); e.Data["count"] != float64(2) {
		t.Fatalf("nothing added gave an event: %+v", e)
	}
	if _, err := l.RecordScan(ctx, lib, *now, scan.Result{}, errors.New("folder is empty")); err != nil {
		t.Fatal(err)
	}
	if e := latest(); e.Kind != "scan_failed" || e.Data["code"] != "scan_failed" || *e.LibraryID != lib {
		t.Fatalf("failed scan: %+v", e)
	}
	// A cancelled scan (shutting down) is not a failure.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := l.RecordScan(cctx, lib, *now, scan.Result{}, context.Canceled); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'scan_failed'`).Scan(&n)
	if n != 1 {
		t.Fatalf("scan_failed events = %d, want 1", n)
	}
}

// A scan that waited for an earlier scan of the same library (started
// before it) only reports its own res.Added newest items.
func TestRecordScanSkipsEarlierScan(t *testing.T) {
	l, d, now := testLog(t)
	ctx := context.Background()
	r, _ := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/movies')`)
	lib, _ := r.LastInsertId()
	start := *now
	at := start.Unix()
	// Added by the earlier scan, after start.
	addItem(t, d, "movie", nil, lib, "x1", "unrecognized", at, "/media/x1.mkv")
	addItem(t, d, "movie", nil, lib, "x2", "unrecognized", at, "/media/x2.mkv")
	// Added by this scan.
	addItem(t, d, "movie", nil, lib, "Alien", "ok", at, "/media/alien.mkv")
	s, err := l.RecordScan(ctx, lib, start, scan.Result{Added: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.RecordUnrecognized(ctx, s); err != nil {
		t.Fatal(err)
	}
	list, err := l.List(ctx, 10)
	if err != nil || len(list) != 1 || list[0].Data["title"] != "Alien" {
		t.Fatalf("events = %+v, err %v; want only items_added Alien", list, err)
	}
}

// Unrecognized items are written by RecordUnrecognized (after TMDB
// enrichment), once per item, with the reason: the scanner could not parse
// the name, or TMDB found no match.
func TestUnrecognizedReasons(t *testing.T) {
	l, d, now := testLog(t)
	ctx := context.Background()
	r, _ := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/movies')`)
	lib, _ := r.LastInsertId()
	at := now.Unix()
	byName := addItem(t, d, "movie", nil, lib, "xq_77", "unrecognized", at, "/media/movies/xq_77.mkv")
	noMatch := addItem(t, d, "movie", nil, lib, "film", "ok", at, "/media/movies/film_2019_final.mkv")
	ok := addItem(t, d, "movie", nil, lib, "Alien", "ok", at, "/media/movies/Alien (1979).mkv")
	s, err := l.RecordScan(ctx, lib, *now, scan.Result{Added: 3}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := l.List(ctx, 10); len(list) != 1 || list[0].Kind != "items_added" {
		t.Fatalf("after the scan: %+v, want only items_added", list)
	}
	// TMDB enrichment finds nothing for "film".
	d.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, noMatch)
	if err := l.RecordUnrecognized(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := l.RecordUnrecognized(ctx, nil); err != nil { // nothing to do
		t.Fatal(err)
	}
	list, err := l.List(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]map[string]any{}
	for _, e := range list {
		if e.Kind != "unrecognized" {
			continue
		}
		if _, dup := got[*e.ItemID]; dup {
			t.Fatalf("two events for item %d: %+v", *e.ItemID, list)
		}
		got[*e.ItemID] = e.Data
	}
	if len(got) != 2 || got[ok] != nil {
		t.Fatalf("unrecognized events = %v", got)
	}
	if got[byName]["reason"] != "name" || got[byName]["path"] != "/media/movies/xq_77.mkv" {
		t.Errorf("by name = %v", got[byName])
	}
	if got[noMatch]["reason"] != "no_match" || got[noMatch]["path"] != "/media/movies/film_2019_final.mkv" {
		t.Errorf("no match = %v", got[noMatch])
	}
}

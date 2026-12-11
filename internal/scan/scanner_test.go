package scan

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

type fakeProber struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeProber) probe(ctx context.Context, path string) (probe.Info, []byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, path)
	f.mu.Unlock()
	base := filepath.Base(path)
	switch {
	case strings.Contains(base, "broken"):
		return probe.Info{}, nil, errors.New("ffprobe: timed out")
	case strings.Contains(base, "sound"):
		return probe.Info{Audio: []probe.Audio{{Codec: "aac"}}}, []byte(`{"streams":[]}`), nil
	}
	return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{"streams":[{"codec_name":"h264"}]}`), nil
}

func (f *fakeProber) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

var fixedNow = time.Unix(1_800_000_000, 0)

type env struct {
	t    *testing.T
	db   *sql.DB
	root string
	fp   *fakeProber
	s    *Scanner
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	fp := &fakeProber{}
	return &env{t: t, db: d, root: t.TempDir(), fp: fp, s: New(d, fp.probe, func() time.Time { return fixedNow })}
}

func (e *env) library(kind, sub string) int64 {
	e.t.Helper()
	p := filepath.Join(e.root, sub)
	if err := os.MkdirAll(p, 0o755); err != nil {
		e.t.Fatal(err)
	}
	res, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES(?, ?)`, kind, p)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (e *env) write(rel string, content string) string {
	e.t.Helper()
	p := filepath.Join(e.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) scan(lib int64) Result {
	e.t.Helper()
	r, err := e.s.ScanLibrary(context.Background(), lib)
	if err != nil {
		e.t.Fatalf("ScanLibrary: %v", err)
	}
	return r
}

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
	return n
}

type itemRow struct {
	id, parent       int64
	kind, title      string
	status           string
	year, season, ep sql.NullInt64
	addedAt          int64
}

func (e *env) items() []itemRow {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT id, COALESCE(parent_id, 0), kind, title, status, year, season, episode, added_at FROM items ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []itemRow
	for rows.Next() {
		var r itemRow
		if err := rows.Scan(&r.id, &r.parent, &r.kind, &r.title, &r.status, &r.year, &r.season, &r.ep, &r.addedAt); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func find(items []itemRow, kind string) []itemRow {
	var out []itemRow
	for _, it := range items {
		if it.kind == kind {
			out = append(out, it)
		}
	}
	return out
}

func TestScanMovieAndEpisodeHierarchy(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	series := e.library("series", "series")
	e.write("movies/Dune (2021)/Dune.2021.2160p.mkv", "a")
	e.write("series/Breaking Bad/Season 01/Breaking.Bad.S01E02.mkv", "b")
	e.write("movies/notes.txt", "x")
	e.write("movies/.hidden/Secret (2000).mkv", "x")
	e.write("movies/._Dune.mkv", "x")

	if r := e.scan(movies); r != (Result{Added: 1}) {
		t.Fatalf("movies: %+v", r)
	}
	if r := e.scan(series); r != (Result{Added: 1}) {
		t.Fatalf("series: %+v", r)
	}
	items := e.items()
	fs := find(items, "movie")
	if len(fs) != 1 || fs[0].title != "Dune" || fs[0].year.Int64 != 2021 || fs[0].status != "ok" || fs[0].parent != 0 {
		t.Fatalf("movie: %+v", fs)
	}
	if fs[0].addedAt != fixedNow.Unix() {
		t.Errorf("added_at = %d", fs[0].addedAt)
	}
	sr, sz, af := find(items, "series"), find(items, "season"), find(items, "episode")
	if len(sr) != 1 || len(sz) != 1 || len(af) != 1 {
		t.Fatalf("hierarchy: %+v", items)
	}
	if sr[0].title != "Breaking Bad" || sr[0].parent != 0 {
		t.Errorf("series: %+v", sr[0])
	}
	if sz[0].parent != sr[0].id || sz[0].season.Int64 != 1 {
		t.Errorf("season: %+v", sz[0])
	}
	if af[0].parent != sz[0].id || af[0].season.Int64 != 1 || af[0].ep.Int64 != 2 || af[0].status != "ok" {
		t.Errorf("episode: %+v", af[0])
	}
	var itemID int64
	var probeJSON, problem string
	var size, mtime int64
	if err := e.db.QueryRow(`SELECT item_id, probe_json, problem, size, mtime FROM files WHERE path LIKE '%S01E02.mkv'`).Scan(&itemID, &probeJSON, &problem, &size, &mtime); err != nil {
		t.Fatal(err)
	}
	if itemID != af[0].id || probeJSON == "" || problem != "" || size != 1 || mtime == 0 {
		t.Errorf("file: item=%d probe=%q problem=%q size=%d mtime=%d", itemID, probeJSON, problem, size, mtime)
	}
}

func TestRescanWithoutChanges(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	e.write("movies/Alien (1979).MKV", "a")
	if r := e.scan(movies); r.Added != 2 {
		t.Fatalf("first scan: %+v", r)
	}
	n := e.fp.count()
	if r := e.scan(movies); r != (Result{}) {
		t.Fatalf("second scan: %+v", r)
	}
	if e.fp.count() != n {
		t.Errorf("probed again without a change")
	}
	if c := e.count(`SELECT COUNT(*) FROM items`); c != 2 {
		t.Errorf("items = %d", c)
	}
}

func TestChangedFileIsReprobed(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	p := e.write("movies/Dune (2021).mkv", "a")
	e.scan(movies)
	if err := os.WriteFile(p, []byte("bigger"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(movies); r != (Result{Updated: 1}) {
		t.Fatalf("after change: %+v", r)
	}
	if e.fp.count() != 2 {
		t.Errorf("probe calls = %d", e.fp.count())
	}
	if c := e.count(`SELECT size FROM files`); c != 6 {
		t.Errorf("size = %d", c)
	}
	// Only mtime changed.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(movies); r != (Result{Updated: 1}) {
		t.Fatalf("after mtime: %+v", r)
	}
	if c := e.count(`SELECT mtime FROM files`); int64(c) != later.Unix() {
		t.Errorf("mtime = %d", c)
	}
}

func TestRemovedFilesAndEmptyItems(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	series := e.library("series", "series")
	f := e.write("movies/Dune (2021).mkv", "a")
	e1 := e.write("series/Show/Season 1/Show.S01E01.mkv", "a")
	e2 := e.write("series/Show/Season 2/Show.S02E01.mkv", "a")
	e.write("movies/Alien (1979).mkv", "a")
	e.write("series/Other/Other.S01E01.mkv", "a")
	e.scan(movies)
	e.scan(series)

	os.Remove(f)
	if r := e.scan(movies); r != (Result{Removed: 1}) {
		t.Fatalf("movies: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind='movie'`); c != 1 {
		t.Errorf("movie not removed")
	}

	os.Remove(e2)
	if r := e.scan(series); r != (Result{Removed: 1}) {
		t.Fatalf("series: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind='season' AND parent_id = (SELECT id FROM items WHERE title='Show')`); c != 1 {
		t.Errorf("seasons = %d, want 1", c)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind='series' AND title='Show'`); c != 1 {
		t.Errorf("series disappeared")
	}

	os.Remove(e1)
	e.scan(series)
	if c := e.count(`SELECT COUNT(*) FROM items WHERE library_id = ?`, series); c != 3 {
		t.Errorf("items left (only Other expected): %+v", e.items())
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE title = 'Show'`); c != 0 {
		t.Errorf("series Show not removed")
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 2 {
		t.Errorf("files left")
	}
}

func TestProbeErrorContinues(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Broken (2000)/broken.mkv", "a")
	e.write("movies/Dune (2021).mkv", "a")
	e.write("movies/Alien (1979).mp4", "a")
	r := e.scan(movies)
	if r != (Result{Added: 3, Problems: 1}) {
		t.Fatalf("%+v", r)
	}
	var status, problem string
	if err := e.db.QueryRow(`SELECT i.status, f.problem FROM files f JOIN items i ON i.id=f.item_id WHERE f.path LIKE '%broken.mkv'`).Scan(&status, &problem); err != nil {
		t.Fatal(err)
	}
	if status != "problem" || problem == "" {
		t.Errorf("status=%q problem=%q", status, problem)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE status='ok'`); c != 2 {
		t.Errorf("ok items = %d", c)
	}
}

func TestNoVideoStreamIsProblem(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Only sound (2001).mkv", "a")
	if r := e.scan(movies); r != (Result{Added: 1, Problems: 1}) {
		t.Fatalf("%+v", r)
	}
	var status, problem string
	if err := e.db.QueryRow(`SELECT i.status, f.problem FROM files f JOIN items i ON i.id=f.item_id`).Scan(&status, &problem); err != nil {
		t.Fatal(err)
	}
	if status != "problem" || !strings.Contains(problem, "video") {
		t.Errorf("status=%q problem=%q", status, problem)
	}
}

func TestUnrecognisedEpisodeUnderPlaceholder(t *testing.T) {
	e := newEnv(t)
	series := e.library("series", "series")
	e.write("series/Clutter/extra.mkv", "a")
	e.write("series/loose.mkv", "a")
	if r := e.scan(series); r.Added != 2 {
		t.Fatalf("%+v", r)
	}
	items := e.items()
	sr := find(items, "series")
	if len(sr) != 2 {
		t.Fatalf("series: %+v", items)
	}
	titles := map[string]itemRow{}
	for _, s := range sr {
		titles[s.title] = s
		if s.status != "unrecognized" {
			t.Errorf("series %q status %q", s.title, s.status)
		}
	}
	if _, ok := titles["Clutter"]; !ok {
		t.Errorf("no series Clutter: %+v", sr)
	}
	if _, ok := titles[UnknownSeriesTitle]; !ok {
		t.Errorf("no series Unknown: %+v", sr)
	}
	for _, s := range find(items, "season") {
		if s.season.Int64 != 0 {
			t.Errorf("season %+v", s)
		}
	}
	for _, a := range find(items, "episode") {
		if a.status != "unrecognized" || a.ep.Int64 != 0 || a.title == "" {
			t.Errorf("episode %+v", a)
		}
	}
	if r := e.scan(series); r != (Result{}) {
		t.Fatalf("second scan: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items`); c != len(items) {
		t.Errorf("items %d -> %d", len(items), c)
	}
}

func TestHierarchyCreatedOnce(t *testing.T) {
	e := newEnv(t)
	series := e.library("series", "series")
	e.write("series/Show/Season 1/Show.S01E01.mkv", "a")
	e.write("series/Show/Season 1/show.s01e02.mkv", "a")
	e.scan(series)
	// Second scan with a new episode and a second version of E01.
	e.write("series/Show/Season 1/Show.S01E03.mkv", "a")
	e.write("series/Show/Season 1/Show.S01E01.720p.mp4", "a")
	if r := e.scan(series); r != (Result{Added: 2}) {
		t.Fatalf("%+v", r)
	}
	items := e.items()
	if n := len(find(items, "series")); n != 1 {
		t.Errorf("series = %d", n)
	}
	if n := len(find(items, "season")); n != 1 {
		t.Errorf("seasons = %d", n)
	}
	if n := len(find(items, "episode")); n != 3 {
		t.Errorf("episodes = %d", n)
	}
	if c := e.count(`SELECT COUNT(*) FROM files f JOIN items i ON i.id=f.item_id WHERE i.episode=1`); c != 2 {
		t.Errorf("files for E01 = %d", c)
	}
}

func TestMissingLibraryRootKeepsFiles(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	e.scan(movies)
	os.RemoveAll(filepath.Join(e.root, "movies"))
	if _, err := e.s.ScanLibrary(context.Background(), movies); err == nil {
		t.Fatal("expected an error for a missing folder")
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 1 {
		t.Errorf("files removed for a missing folder")
	}
	if _, err := e.s.ScanLibrary(context.Background(), 999); err == nil {
		t.Error("expected an error for an unknown library")
	}
}

func TestProgress(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	root, root2 := t.TempDir(), t.TempDir()
	for _, n := range []string{"A (2001).mkv", "B (2002).mkv"} {
		os.WriteFile(filepath.Join(root, n), []byte("a"), 0o644)
	}
	os.WriteFile(filepath.Join(root2, "C (2003).mkv"), []byte("a"), 0o644)
	res, _ := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, root)
	lib, _ := res.LastInsertId()
	res, _ = d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, root2)
	lib2, _ := res.LastInsertId()

	var s *Scanner
	var mu sync.Mutex
	var seen []Progress
	release := make(chan struct{})
	prober := func(ctx context.Context, path string) (probe.Info, []byte, error) {
		if filepath.Dir(path) == root {
			mu.Lock()
			seen = append(seen, s.Progress()[lib])
			mu.Unlock()
			<-release
		}
		return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{}`), nil
	}
	s = New(d, prober, time.Now)
	done := make(chan error, 2)
	go func() { _, err := s.ScanLibrary(context.Background(), lib); done <- err }()
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(seen) == 1 })
	// A second scan waits for the first one: queued.
	go func() { _, err := s.ScanLibrary(context.Background(), lib2); done <- err }()
	waitFor(t, func() bool { return s.Progress()[lib2] == Progress{Phase: PhaseQueued} })
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	want := []Progress{{PhaseProbing, 0, 2}, {PhaseProbing, 1, 2}}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Errorf("progress during scan: %v, want %v", seen, want)
	}
	if len(s.Progress()) != 0 {
		t.Errorf("progress not cleared after scan: %v", s.Progress())
	}
}

func TestWalkReportsFoundFiles(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a.mkv", "notes.txt", "sub/b.mp4", "sub/c.avi", ".hid/d.mkv"} {
		p := filepath.Join(root, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("a"), 0o644)
	}
	var counts []int
	found, err := walk(root, "", func(n int) { counts = append(counts, n) })
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 3 || fmt.Sprint(counts) != "[1 2 3]" {
		t.Fatalf("found %d files, counts %v", len(found), counts)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSymlinkedLibraryRoot(t *testing.T) {
	e := newEnv(t)
	e.write("real/Dune (2021).mkv", "a")
	e.write("real/Alien (1979).mkv", "a")
	link := filepath.Join(e.root, "movies")
	if err := os.Symlink(filepath.Join(e.root, "real"), link); err != nil {
		t.Fatal(err)
	}
	res, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, link)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := res.LastInsertId()
	if r := e.scan(lib); r != (Result{Added: 2}) {
		t.Fatalf("first scan: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE path LIKE ?`, link+string(filepath.Separator)+"%"); c != 2 {
		t.Errorf("paths not under the configured folder: %d", c)
	}
	if r := e.scan(lib); r != (Result{}) {
		t.Fatalf("second scan: %+v", r)
	}
	// Another target with the same files: no remove + add.
	e.write("copy/Dune (2021).mkv", "a")
	e.write("copy/Alien (1979).mkv", "a")
	for _, n := range []string{"Dune (2021).mkv", "Alien (1979).mkv"} {
		fi, _ := os.Stat(filepath.Join(e.root, "real", n))
		os.Chtimes(filepath.Join(e.root, "copy", n), fi.ModTime(), fi.ModTime())
	}
	os.Remove(link)
	if err := os.Symlink(filepath.Join(e.root, "copy"), link); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(lib); r != (Result{}) {
		t.Fatalf("after new target: %+v", r)
	}
}

func TestRootIsNotADirectory(t *testing.T) {
	e := newEnv(t)
	p := e.write("file.mkv", "a")
	res, _ := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, p)
	lib, _ := res.LastInsertId()
	if _, err := e.s.ScanLibrary(context.Background(), lib); err == nil {
		t.Fatal("expected an error if the folder is a file")
	}
}

func TestEmptyRootWithKnownFilesKeepsFiles(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	f := e.write("movies/Dune (2021).mkv", "a")
	e.scan(movies)
	os.Remove(f)
	_, err := e.s.ScanLibrary(context.Background(), movies)
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected an error about an empty folder, got %v", err)
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 1 {
		t.Errorf("files removed for an empty folder")
	}
	// A new, empty library is not an error.
	empty := e.library("movies", "empty")
	if r := e.scan(empty); r != (Result{}) {
		t.Errorf("empty library: %+v", r)
	}
}

func TestProblemFileIsReprobed(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	fail := true
	e.s = New(e.db, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		if fail {
			return probe.Info{}, nil, errors.New("disk is spinning up")
		}
		return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{}`), nil
	}, func() time.Time { return fixedNow })
	if r := e.scan(movies); r != (Result{Added: 1, Problems: 1}) {
		t.Fatalf("first scan: %+v", r)
	}
	fail = false
	if r := e.scan(movies); r != (Result{Updated: 1}) {
		t.Fatalf("second scan: %+v", r)
	}
	var status, problem string
	if err := e.db.QueryRow(`SELECT i.status, f.problem FROM files f JOIN items i ON i.id=f.item_id`).Scan(&status, &problem); err != nil {
		t.Fatal(err)
	}
	if status != "ok" || problem != "" {
		t.Errorf("status=%q problem=%q", status, problem)
	}
	if r := e.scan(movies); r != (Result{}) {
		t.Fatalf("third scan: %+v", r)
	}
}

// A movie whose name was not understood but that was matched since (a
// manual match gives it a tmdb_id and status 'ok') stays matched when its
// file changes or its file problem clears: the base status 'unrecognized'
// from the file name no longer applies.
func TestMatchedItemStaysMatchedOnRescan(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	p := e.write("movies/__.mkv", "a")
	e.scan(movies)
	if st := find(e.items(), "movie")[0].status; st != "unrecognized" {
		t.Fatalf("precondition: status %q, want unrecognized (pick a name the parser cannot read)", st)
	}
	if _, err := e.db.Exec(`UPDATE items SET tmdb_id = 42, status = 'ok' WHERE kind = 'movie'`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("bigger"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(movies); r != (Result{Updated: 1}) {
		t.Fatalf("after change: %+v", r)
	}
	if st := find(e.items(), "movie")[0].status; st != "ok" {
		t.Fatalf("after change: status %q, want ok (the item is matched)", st)
	}
	// Unmatched items still fall back to the base status.
	if _, err := e.db.Exec(`UPDATE items SET tmdb_id = NULL WHERE kind = 'movie'`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("bigger still"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.scan(movies)
	if st := find(e.items(), "movie")[0].status; st != "unrecognized" {
		t.Fatalf("unmatched: status %q, want unrecognized", st)
	}
}

// The same for a matched item whose file problem clears: it returns to
// 'ok', not to the 'unrecognized' of its file name.
func TestMatchedItemReturnsToOKWhenProblemClears(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/__.mkv", "a")
	fail := true
	e.s = New(e.db, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		if fail {
			return probe.Info{}, nil, errors.New("disk is spinning up")
		}
		return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{}`), nil
	}, func() time.Time { return fixedNow })
	e.scan(movies)
	if st := find(e.items(), "movie")[0].status; st != "problem" {
		t.Fatalf("precondition: status %q, want problem", st)
	}
	// Matched by hand while the problem is there: the status stays 'problem'.
	if _, err := e.db.Exec(`UPDATE items SET tmdb_id = 42 WHERE kind = 'movie'`); err != nil {
		t.Fatal(err)
	}
	fail = false
	if r := e.scan(movies); r != (Result{Updated: 1}) {
		t.Fatalf("second scan: %+v", r)
	}
	if st := find(e.items(), "movie")[0].status; st != "ok" {
		t.Fatalf("after the problem cleared: status %q, want ok (the item is matched)", st)
	}
}

func TestSymlinkedFilesStayInsideMediaDir(t *testing.T) {
	e := newEnv(t)
	media := filepath.Join(e.root, "media")
	e.s.SetMediaDir(media)
	movies := e.library("movies", "media/movies")
	e.write("media/movies/Dune (2021).mkv", "a")
	e.write("media/downloads/Alien (1979).mkv", "a")
	outside := e.write("secret/Heat (1995).mkv", "a")
	// Inside the media folder (another folder there): followed.
	if err := os.Symlink(filepath.Join(media, "downloads", "Alien (1979).mkv"), filepath.Join(media, "movies", "Alien (1979).mkv")); err != nil {
		t.Fatal(err)
	}
	// Outside it: skipped, also through a relative link.
	if err := os.Symlink(outside, filepath.Join(media, "movies", "Heat (1995).mkv")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../secret/Heat (1995).mkv", filepath.Join(media, "movies", "Heat 2 (1995).mkv")); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(movies); r != (Result{Added: 2}) {
		t.Fatalf("scan: %+v, want the two files inside the media folder", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE path LIKE '%Heat%'`); c != 0 {
		t.Fatalf("%d files outside the media folder scanned", c)
	}
}

func TestSymlinkedFilesWithoutMediaDirStayInsideRoot(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	outside := e.write("elsewhere/Heat (1995).mkv", "a")
	if err := os.Symlink(outside, filepath.Join(e.root, "movies", "Heat (1995).mkv")); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(movies); r != (Result{Added: 1}) {
		t.Fatalf("scan: %+v", r)
	}
}

func TestLibraryRootRepointedOutsideMediaDir(t *testing.T) {
	e := newEnv(t)
	media := filepath.Join(e.root, "media")
	e.s.SetMediaDir(media)
	e.write("media/real/Dune (2021).mkv", "a")
	e.write("outside/Heat (1995).mkv", "a")
	link := filepath.Join(media, "movies")
	if err := os.Symlink(filepath.Join(media, "real"), link); err != nil {
		t.Fatal(err)
	}
	res, _ := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, link)
	lib, _ := res.LastInsertId()
	if r := e.scan(lib); r != (Result{Added: 1}) {
		t.Fatalf("scan: %+v", r)
	}
	// The folder is replaced by a link out of the media folder: refused.
	os.Remove(link)
	if err := os.Symlink(filepath.Join(e.root, "outside"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ScanLibrary(context.Background(), lib); err == nil {
		t.Fatal("a library root outside the media folder was scanned")
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE path LIKE '%Heat%'`); c != 0 {
		t.Fatal("a file outside the media folder was added")
	}
}

func (e *env) filesPerMovie() []int {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT (SELECT COUNT(*) FROM files f WHERE f.item_id = i.id) FROM items i WHERE kind = 'movie' ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func TestMovieFilesInOneFolderBecomeVersions(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Big Buck Bunny (2008)/Big Buck Bunny (2008) 1080p.mkv", "a")
	p2 := e.write("movies/Big Buck Bunny (2008)/Big Buck Bunny (2008) 2160p HDR.mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("files per movie = %v, want [2]", got)
	}

	// A rescan creates nothing and moves nothing.
	before := e.count(`SELECT item_id FROM files WHERE path = ?`, p2)
	if r := e.scan(movies); r != (Result{}) {
		t.Fatalf("rescan: %+v", r)
	}
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("after rescan = %v, want [2]", got)
	}
	if after := e.count(`SELECT item_id FROM files WHERE path = ?`, p2); after != before {
		t.Fatalf("file moved from item %d to %d", before, after)
	}

	// Removing one version keeps the item with the other file.
	if err := os.Remove(p2); err != nil {
		t.Fatal(err)
	}
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("after removal = %v, want [1]", got)
	}
}

func TestSameMovieInDifferentFoldersStaysSeparate(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/A/Dune (2021).mkv", "a")
	e.write("movies/B/Dune (2021).mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 2 {
		t.Fatalf("files per movie = %v, want two items", got)
	}
}

func TestDifferentMoviesInOneFolderStaySeparate(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/All/Dune (2021).mkv", "a")
	e.write("movies/All/Heat (1995).mkv", "b")
	e.write("movies/All/Heat (2022).mkv", "c")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 3 {
		t.Fatalf("files per movie = %v, want three items", got)
	}
}

func TestUnrecognisedMovieFilesNeverGroup(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Misc/__.mkv", "a")
	e.write("movies/Misc/_ _.mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 2 {
		t.Fatalf("files per movie = %v, want two items", got)
	}
}

func TestMovieWithoutYearGroupsByFolder(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Solaris/Solaris 1080p.mkv", "a")
	e.write("movies/Solaris/Solaris 720p.mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("files per movie = %v, want [2]", got)
	}
}

// Enrichment rewrites items.title; grouping must not depend on it.
func TestGroupingSurvivesEnrichedTitle(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Big Buck Bunny (2008)/Big Buck Bunny (2008) 1080p.mkv", "a")
	e.scan(movies)
	if _, err := e.db.Exec(`UPDATE items SET title = 'Grote Konijn', year = 2009 WHERE kind = 'movie'`); err != nil {
		t.Fatal(err)
	}
	e.write("movies/Big Buck Bunny (2008)/Big Buck Bunny (2008) 2160p HDR.mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("files per movie = %v, want [2]", got)
	}
}

// movieStatus returns the status of the only movie.
func (e *env) movieStatus() string {
	e.t.Helper()
	ms := find(e.items(), "movie")
	if len(ms) != 1 {
		e.t.Fatalf("movies = %+v, want one", ms)
	}
	return ms[0].status
}

// A broken version does not make the movie a problem while another version
// plays: it stays 'ok', so enrichment (which skips 'problem') matches it.
// Only when no version plays is the movie a problem.
func TestBrokenVersionDoesNotBlockMatching(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Film (2001)/Film (2001) 1080p broken.mkv", "a") // scanned first
	good := e.write("movies/Film (2001)/Film (2001) 2160p.mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("files per movie = %v, want [2]", got)
	}
	if st := e.movieStatus(); st != "ok" {
		t.Fatalf("status = %q, want ok", st)
	}
	// The good version gone: nothing plays.
	if err := os.Remove(good); err != nil {
		t.Fatal(err)
	}
	e.scan(movies)
	if st := e.movieStatus(); st != "problem" {
		t.Fatalf("status with only the broken version = %q, want problem", st)
	}
}

// Versions group whatever the case of the title in their names.
func TestVersionTitlesCompareCaseInsensitively(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021)/Dune (2021) 1080p.mkv", "a")
	e.write("movies/Dune (2021)/DUNE (2021) 2160p.mkv", "b")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("files per movie = %v, want [2]", got)
	}
}

// Only files directly in the same folder are versions; LIKE wildcards in
// a folder name match nothing else, and a subfolder is another folder.
func TestVersionFolderMatchIsExact(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/100%_Film (2001)/Film (2001) 1080p.mkv", "a")
	e.write("movies/100%_Film (2001)/Film (2001) 2160p.mkv", "b")
	e.write("movies/100%_Film (2001)/extra/Film (2001).mkv", "c")
	e.write("movies/100xxFilm (2001)/Film (2001).mkv", "d")
	e.scan(movies)
	if got := e.filesPerMovie(); len(got) != 3 || got[0] != 2 || got[1] != 1 || got[2] != 1 {
		t.Fatalf("files per movie = %v, want [2 1 1]", got)
	}
}

func TestScanDiscoversSidecars(t *testing.T) {
	e := newEnv(t)
	lib := e.library("movies", "m")
	video := e.write("m/Alien (1979)/Alien (1979).mkv", "v")
	e.write("m/Alien (1979)/Alien (1979).nl.srt", "s")
	e.write("m/Alien (1979)/Alien (1979) Extended.en.srt", "s")
	e.scan(lib)
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE kind = 'sidecar' AND language = 'nl'`); n != 1 {
		t.Fatalf("sidecars after the first scan = %d, want 1", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitles`); n != 1 {
		t.Fatalf("subtitles = %d, want 1 (the other video's sidecar must not match)", n)
	}

	// A sidecar that appears later is found while the video is unchanged.
	probes := e.fp.count()
	e.write("m/Alien (1979)/Alien (1979).en.forced.srt", "s")
	e.scan(lib)
	if e.fp.count() != probes {
		t.Fatal("the video was probed again")
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE forced = 1 AND language = 'en'`); n != 1 {
		t.Fatalf("late sidecar not found")
	}

	// And a removed one disappears.
	if err := os.Remove(filepath.Join(filepath.Dir(video), "Alien (1979).nl.srt")); err != nil {
		t.Fatal(err)
	}
	e.scan(lib)
	if n := e.count(`SELECT COUNT(*) FROM subtitles`); n != 1 {
		t.Fatalf("subtitles after removal = %d, want 1", n)
	}
}

// A video replaced at the same path keeps its file id, but every check of
// its subtitles was against the old video: they are checked again, the
// corrected copies go (through the orphan list: fingerprint-safe), and the
// back-off ends.
func TestReplacedVideoResetsItsSubtitleChecks(t *testing.T) {
	e := newEnv(t)
	lib := e.library("movies", "m")
	e.write("m/Alien (1979)/Alien (1979).mkv", "v")
	side := e.write("m/Alien (1979)/Alien (1979).nl.srt", "s")
	sideDE := e.write("m/Alien (1979)/Alien (1979).de.srt", "s")
	e.scan(lib)
	mtime := func(p string) int64 {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.ModTime().Unix()
	}
	var fid, nl int64
	e.db.QueryRow(`SELECT id FROM files`).Scan(&fid)
	e.db.QueryRow(`SELECT id FROM subtitles WHERE language = 'nl'`).Scan(&nl)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`UPDATE subtitles SET status = 'corrected', checked_mtime = ?, score = 0.9, correction = '{}' WHERE language = 'nl'`, mtime(side))
	mustExec(`UPDATE subtitles SET status = 'rejected', checked_mtime = ? WHERE language = 'de'`, mtime(sideDE))
	mustExec(`INSERT INTO subtitles(file_id, kind, path, language, written_by_yomi, origin_id, status, checked_mtime, fingerprint)
		VALUES(?, 'corrected', '/cfg/subtitles/1/nl.corrected.srt', 'nl', 1, ?, 'in_sync', 5, '1:2')`, fid, nl)
	mustExec(`INSERT INTO subtitles(file_id, kind, path, language, written_by_yomi, provider, provider_ref, status, score, checked_mtime, fingerprint)
		VALUES(?, 'download', '/cfg/subtitles/1/en.srt', 'en', 1, 'opensubtitles', '7', 'in_sync', 0.9, 5, '3:4')`, fid)
	mustExec(`INSERT INTO subtitle_jobs(file_id, language, next_try, rejected) VALUES(?, 'fr', 999, '["opensubtitles:1"]')`, fid)
	mustExec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain) VALUES(?, 'theintrodb', 'intro', 10, 60, 1)`, fid)
	mustExec(`INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, 'theintrodb', 5, 'found')`, fid)

	// Unchanged video: nothing is reset.
	e.scan(lib)
	if n := e.count(`SELECT COUNT(*) FROM segment_lookups`); n != 1 {
		t.Fatal("segments reset without a change")
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE checked_mtime = 0`); n != 0 {
		t.Fatalf("%d reset without a change", n)
	}

	e.write("m/Alien (1979)/Alien (1979).mkv", "a new encode")
	e.scan(lib)
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE kind IN ('sidecar', 'download') AND status = 'unchecked'
		AND checked_mtime = 0 AND score IS NULL AND correction = ''`); n != 2 {
		t.Errorf("reset subtitles = %d, want 2", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE language = 'de' AND status = 'rejected'`); n != 1 {
		t.Error("a rejected sidecar was un-rejected")
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE kind = 'corrected'`); n != 0 {
		t.Error("corrected copy kept")
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitle_orphans WHERE path = '/cfg/subtitles/1/nl.corrected.srt' AND fingerprint = '1:2'`); n != 1 {
		t.Error("corrected copy not handed to the orphan sweep")
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitle_jobs WHERE next_try = 0 AND rejected = '["opensubtitles:1"]'`); n != 1 {
		t.Error("back-off not ended")
	}
	if n := e.count(`SELECT COUNT(*) FROM segments`) + e.count(`SELECT COUNT(*) FROM segment_lookups`); n != 0 {
		t.Error("segments of the old video kept")
	}
	if n := e.count(`SELECT COUNT(*) FROM files WHERE id = ?`, fid); n != 1 {
		t.Fatal("file id changed")
	}
}

func TestScanSidecarsNoWritesWhenUnchanged(t *testing.T) {
	e := newEnv(t)
	lib := e.library("movies", "m")
	e.write("m/Alien (1979)/Alien (1979).mkv", "v")
	e.write("m/Alien (1979)/Alien (1979).nl.srt", "s")
	e.scan(lib)
	var before, after int
	e.db.QueryRow(`SELECT total_changes()`).Scan(&before)
	e.scan(lib)
	e.db.QueryRow(`SELECT total_changes()`).Scan(&after)
	if after != before {
		t.Fatalf("rescan of an unchanged library wrote %d rows", after-before)
	}
}

func TestScanSidecarSymlinkConfinement(t *testing.T) {
	e := newEnv(t)
	lib := e.library("movies", "media/m")
	e.s.SetMediaDir(filepath.Join(e.root, "media"))
	outside := e.write("secret/other.srt", "s")
	inside := e.write("media/real.srt", "s")
	e.write("media/m/A/A.mkv", "v")
	if err := os.Symlink(outside, filepath.Join(e.root, "media/m/A/A.nl.srt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(inside, filepath.Join(e.root, "media/m/A/A.en.srt")); err != nil {
		t.Fatal(err)
	}
	e.scan(lib)
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE language = 'nl'`); n != 0 {
		t.Error("a sidecar symlinked outside the media folder was recorded")
	}
	if n := e.count(`SELECT COUNT(*) FROM subtitles WHERE language = 'en'`); n != 1 {
		t.Error("a sidecar symlinked inside the media folder was not recorded")
	}
}

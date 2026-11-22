package scan

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flowan/yomi-server/internal/db"
	"github.com/flowan/yomi-server/internal/probe"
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
	case strings.Contains(base, "kapot"):
		return probe.Info{}, nil, errors.New("ffprobe: time-out")
	case strings.Contains(base, "geluid"):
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
	films := e.library("films", "films")
	series := e.library("series", "series")
	e.write("films/Dune (2021)/Dune.2021.2160p.mkv", "a")
	e.write("series/Breaking Bad/Season 01/Breaking.Bad.S01E02.mkv", "b")
	e.write("films/notities.txt", "x")
	e.write("films/.verborgen/Geheim (2000).mkv", "x")
	e.write("films/._Dune.mkv", "x")

	if r := e.scan(films); r != (Result{Added: 1}) {
		t.Fatalf("films: %+v", r)
	}
	if r := e.scan(series); r != (Result{Added: 1}) {
		t.Fatalf("series: %+v", r)
	}
	items := e.items()
	fs := find(items, "film")
	if len(fs) != 1 || fs[0].title != "Dune" || fs[0].year.Int64 != 2021 || fs[0].status != "ok" || fs[0].parent != 0 {
		t.Fatalf("film: %+v", fs)
	}
	if fs[0].addedAt != fixedNow.Unix() {
		t.Errorf("added_at = %d", fs[0].addedAt)
	}
	sr, sz, af := find(items, "serie"), find(items, "seizoen"), find(items, "aflevering")
	if len(sr) != 1 || len(sz) != 1 || len(af) != 1 {
		t.Fatalf("hiërarchie: %+v", items)
	}
	if sr[0].title != "Breaking Bad" || sr[0].parent != 0 {
		t.Errorf("serie: %+v", sr[0])
	}
	if sz[0].parent != sr[0].id || sz[0].season.Int64 != 1 {
		t.Errorf("seizoen: %+v", sz[0])
	}
	if af[0].parent != sz[0].id || af[0].season.Int64 != 1 || af[0].ep.Int64 != 2 || af[0].status != "ok" {
		t.Errorf("aflevering: %+v", af[0])
	}
	var itemID int64
	var probeJSON, problem string
	var size, mtime int64
	if err := e.db.QueryRow(`SELECT item_id, probe_json, problem, size, mtime FROM files WHERE path LIKE '%S01E02.mkv'`).Scan(&itemID, &probeJSON, &problem, &size, &mtime); err != nil {
		t.Fatal(err)
	}
	if itemID != af[0].id || probeJSON == "" || problem != "" || size != 1 || mtime == 0 {
		t.Errorf("bestand: item=%d probe=%q problem=%q size=%d mtime=%d", itemID, probeJSON, problem, size, mtime)
	}
}

func TestRescanWithoutChanges(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	e.write("films/Dune (2021).mkv", "a")
	e.write("films/Alien (1979).MKV", "a")
	if r := e.scan(films); r.Added != 2 {
		t.Fatalf("eerste scan: %+v", r)
	}
	n := e.fp.count()
	if r := e.scan(films); r != (Result{}) {
		t.Fatalf("tweede scan: %+v", r)
	}
	if e.fp.count() != n {
		t.Errorf("opnieuw geprobed zonder wijziging")
	}
	if c := e.count(`SELECT COUNT(*) FROM items`); c != 2 {
		t.Errorf("items = %d", c)
	}
}

func TestChangedFileIsReprobed(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	p := e.write("films/Dune (2021).mkv", "a")
	e.scan(films)
	if err := os.WriteFile(p, []byte("groter"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(films); r != (Result{Updated: 1}) {
		t.Fatalf("na wijziging: %+v", r)
	}
	if e.fp.count() != 2 {
		t.Errorf("probe-aanroepen = %d", e.fp.count())
	}
	if c := e.count(`SELECT size FROM files`); c != 6 {
		t.Errorf("size = %d", c)
	}
	// Alleen mtime gewijzigd.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(films); r != (Result{Updated: 1}) {
		t.Fatalf("na mtime: %+v", r)
	}
	if c := e.count(`SELECT mtime FROM files`); int64(c) != later.Unix() {
		t.Errorf("mtime = %d", c)
	}
}

func TestRemovedFilesAndEmptyItems(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	series := e.library("series", "series")
	f := e.write("films/Dune (2021).mkv", "a")
	e1 := e.write("series/Show/Season 1/Show.S01E01.mkv", "a")
	e2 := e.write("series/Show/Season 2/Show.S02E01.mkv", "a")
	e.write("films/Alien (1979).mkv", "a")
	e.write("series/Ander/Ander.S01E01.mkv", "a")
	e.scan(films)
	e.scan(series)

	os.Remove(f)
	if r := e.scan(films); r != (Result{Removed: 1}) {
		t.Fatalf("films: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind='film'`); c != 1 {
		t.Errorf("film niet verwijderd")
	}

	os.Remove(e2)
	if r := e.scan(series); r != (Result{Removed: 1}) {
		t.Fatalf("series: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind='seizoen' AND parent_id = (SELECT id FROM items WHERE title='Show')`); c != 1 {
		t.Errorf("seizoenen = %d, want 1", c)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind='serie' AND title='Show'`); c != 1 {
		t.Errorf("serie verdwenen")
	}

	os.Remove(e1)
	e.scan(series)
	if c := e.count(`SELECT COUNT(*) FROM items WHERE library_id = ?`, series); c != 3 {
		t.Errorf("items over (alleen Ander verwacht): %+v", e.items())
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE title = 'Show'`); c != 0 {
		t.Errorf("serie Show niet opgeruimd")
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 2 {
		t.Errorf("bestanden over")
	}
}

func TestProbeErrorContinues(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	e.write("films/Kapot (2000)/kapot.mkv", "a")
	e.write("films/Dune (2021).mkv", "a")
	e.write("films/Alien (1979).mp4", "a")
	r := e.scan(films)
	if r != (Result{Added: 3, Problems: 1}) {
		t.Fatalf("%+v", r)
	}
	var status, problem string
	if err := e.db.QueryRow(`SELECT i.status, f.problem FROM files f JOIN items i ON i.id=f.item_id WHERE f.path LIKE '%kapot.mkv'`).Scan(&status, &problem); err != nil {
		t.Fatal(err)
	}
	if status != "probleem" || problem == "" {
		t.Errorf("status=%q problem=%q", status, problem)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE status='ok'`); c != 2 {
		t.Errorf("ok-items = %d", c)
	}
}

func TestNoVideoStreamIsProblem(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	e.write("films/Alleen geluid (2001).mkv", "a")
	if r := e.scan(films); r != (Result{Added: 1, Problems: 1}) {
		t.Fatalf("%+v", r)
	}
	var status, problem string
	if err := e.db.QueryRow(`SELECT i.status, f.problem FROM files f JOIN items i ON i.id=f.item_id`).Scan(&status, &problem); err != nil {
		t.Fatal(err)
	}
	if status != "probleem" || !strings.Contains(problem, "video") {
		t.Errorf("status=%q problem=%q", status, problem)
	}
}

func TestUnrecognisedEpisodeUnderPlaceholder(t *testing.T) {
	e := newEnv(t)
	series := e.library("series", "series")
	e.write("series/Rommel/extra.mkv", "a")
	e.write("series/los.mkv", "a")
	if r := e.scan(series); r.Added != 2 {
		t.Fatalf("%+v", r)
	}
	items := e.items()
	sr := find(items, "serie")
	if len(sr) != 2 {
		t.Fatalf("series: %+v", items)
	}
	titles := map[string]itemRow{}
	for _, s := range sr {
		titles[s.title] = s
		if s.status != "niet_herkend" {
			t.Errorf("serie %q status %q", s.title, s.status)
		}
	}
	if _, ok := titles["Rommel"]; !ok {
		t.Errorf("geen serie Rommel: %+v", sr)
	}
	if _, ok := titles["Onbekend"]; !ok {
		t.Errorf("geen serie Onbekend: %+v", sr)
	}
	for _, s := range find(items, "seizoen") {
		if s.season.Int64 != 0 {
			t.Errorf("seizoen %+v", s)
		}
	}
	for _, a := range find(items, "aflevering") {
		if a.status != "niet_herkend" || a.ep.Int64 != 0 || a.title == "" {
			t.Errorf("aflevering %+v", a)
		}
	}
	if r := e.scan(series); r != (Result{}) {
		t.Fatalf("tweede scan: %+v", r)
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
	// Tweede scan met een nieuwe aflevering en een tweede versie van E01.
	e.write("series/Show/Season 1/Show.S01E03.mkv", "a")
	e.write("series/Show/Season 1/Show.S01E01.720p.mp4", "a")
	if r := e.scan(series); r != (Result{Added: 2}) {
		t.Fatalf("%+v", r)
	}
	items := e.items()
	if n := len(find(items, "serie")); n != 1 {
		t.Errorf("series = %d", n)
	}
	if n := len(find(items, "seizoen")); n != 1 {
		t.Errorf("seizoenen = %d", n)
	}
	if n := len(find(items, "aflevering")); n != 3 {
		t.Errorf("afleveringen = %d", n)
	}
	if c := e.count(`SELECT COUNT(*) FROM files f JOIN items i ON i.id=f.item_id WHERE i.episode=1`); c != 2 {
		t.Errorf("bestanden voor E01 = %d", c)
	}
}

func TestMissingLibraryRootKeepsFiles(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	e.write("films/Dune (2021).mkv", "a")
	e.scan(films)
	os.RemoveAll(filepath.Join(e.root, "films"))
	if _, err := e.s.ScanLibrary(context.Background(), films); err == nil {
		t.Fatal("verwacht fout bij ontbrekende map")
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 1 {
		t.Errorf("bestanden verwijderd bij ontbrekende map")
	}
	if _, err := e.s.ScanLibrary(context.Background(), 999); err == nil {
		t.Error("verwacht fout bij onbekende bibliotheek")
	}
}

func TestProgress(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	root := t.TempDir()
	for _, n := range []string{"A (2001).mkv", "B (2002).mkv"} {
		os.WriteFile(filepath.Join(root, n), []byte("a"), 0o644)
	}
	res, _ := d.Exec(`INSERT INTO libraries(kind, path) VALUES('films', ?)`, root)
	lib, _ := res.LastInsertId()

	var s *Scanner
	var seen []float64
	prober := func(ctx context.Context, path string) (probe.Info, []byte, error) {
		seen = append(seen, s.Progress()[lib])
		return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{}`), nil
	}
	s = New(d, prober, time.Now)
	if _, err := s.ScanLibrary(context.Background(), lib); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != 0 || seen[1] != 0.5 {
		t.Errorf("voortgang tijdens scan: %v", seen)
	}
	if _, ok := s.Progress()[lib]; ok {
		t.Error("voortgang niet verwijderd na scan")
	}
}

func TestSymlinkedLibraryRoot(t *testing.T) {
	e := newEnv(t)
	e.write("echt/Dune (2021).mkv", "a")
	e.write("echt/Alien (1979).mkv", "a")
	link := filepath.Join(e.root, "films")
	if err := os.Symlink(filepath.Join(e.root, "echt"), link); err != nil {
		t.Fatal(err)
	}
	res, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('films', ?)`, link)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := res.LastInsertId()
	if r := e.scan(lib); r != (Result{Added: 2}) {
		t.Fatalf("eerste scan: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE path LIKE ?`, link+string(filepath.Separator)+"%"); c != 2 {
		t.Errorf("paden niet onder geconfigureerde map: %d", c)
	}
	if r := e.scan(lib); r != (Result{}) {
		t.Fatalf("tweede scan: %+v", r)
	}
	// Ander doel met dezelfde bestanden: geen verwijderen + toevoegen.
	e.write("kopie/Dune (2021).mkv", "a")
	e.write("kopie/Alien (1979).mkv", "a")
	for _, n := range []string{"Dune (2021).mkv", "Alien (1979).mkv"} {
		fi, _ := os.Stat(filepath.Join(e.root, "echt", n))
		os.Chtimes(filepath.Join(e.root, "kopie", n), fi.ModTime(), fi.ModTime())
	}
	os.Remove(link)
	if err := os.Symlink(filepath.Join(e.root, "kopie"), link); err != nil {
		t.Fatal(err)
	}
	if r := e.scan(lib); r != (Result{}) {
		t.Fatalf("na nieuw doel: %+v", r)
	}
}

func TestRootIsNotADirectory(t *testing.T) {
	e := newEnv(t)
	p := e.write("bestand.mkv", "a")
	res, _ := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('films', ?)`, p)
	lib, _ := res.LastInsertId()
	if _, err := e.s.ScanLibrary(context.Background(), lib); err == nil {
		t.Fatal("verwacht fout als map een bestand is")
	}
}

func TestEmptyRootWithKnownFilesKeepsFiles(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	f := e.write("films/Dune (2021).mkv", "a")
	e.scan(films)
	os.Remove(f)
	_, err := e.s.ScanLibrary(context.Background(), films)
	if err == nil || !strings.Contains(err.Error(), "leeg") {
		t.Fatalf("verwacht fout over lege map, kreeg %v", err)
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 1 {
		t.Errorf("bestanden verwijderd bij lege map")
	}
	// Een nieuwe, lege bibliotheek is geen fout.
	leeg := e.library("films", "leeg")
	if r := e.scan(leeg); r != (Result{}) {
		t.Errorf("lege bibliotheek: %+v", r)
	}
}

func TestProblemFileIsReprobed(t *testing.T) {
	e := newEnv(t)
	films := e.library("films", "films")
	e.write("films/Dune (2021).mkv", "a")
	fail := true
	e.s = New(e.db, func(ctx context.Context, path string) (probe.Info, []byte, error) {
		if fail {
			return probe.Info{}, nil, errors.New("schijf start op")
		}
		return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{}`), nil
	}, func() time.Time { return fixedNow })
	if r := e.scan(films); r != (Result{Added: 1, Problems: 1}) {
		t.Fatalf("eerste scan: %+v", r)
	}
	fail = false
	if r := e.scan(films); r != (Result{Updated: 1}) {
		t.Fatalf("tweede scan: %+v", r)
	}
	var status, problem string
	if err := e.db.QueryRow(`SELECT i.status, f.problem FROM files f JOIN items i ON i.id=f.item_id`).Scan(&status, &problem); err != nil {
		t.Fatal(err)
	}
	if status != "ok" || problem != "" {
		t.Errorf("status=%q problem=%q", status, problem)
	}
	if r := e.scan(films); r != (Result{}) {
		t.Fatalf("derde scan: %+v", r)
	}
}

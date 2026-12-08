package scan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func (e *env) scanTitle(id int64) Result {
	e.t.Helper()
	r, err := e.s.ScanTitle(context.Background(), id)
	if err != nil {
		e.t.Fatalf("ScanTitle: %v", err)
	}
	return r
}

func (e *env) itemID(title string) int64 {
	e.t.Helper()
	var id int64
	if err := e.db.QueryRow(`SELECT id FROM items WHERE title = ?`, title).Scan(&id); err != nil {
		e.t.Fatalf("item %q: %v", title, err)
	}
	return id
}

func TestScanTitleMovieInItsFolder(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	dune := e.write("movies/Dune (2021)/Dune (2021).mkv", "a")
	e.write("movies/Alien (1979)/Alien (1979).mkv", "a")
	e.scan(movies)
	probes := e.fp.count()

	// Changed, a new version next to it, and a new file elsewhere.
	e.write("movies/Dune (2021)/Dune (2021).mkv", "changed")
	e.write("movies/Dune (2021)/Dune (2021) 4K.mkv", "a")
	e.write("movies/Dune (2021)/Extras/Dune (2021) Trailer.mkv", "a")
	e.write("movies/Alien (1979)/Alien (1979).mkv", "changed")
	e.write("movies/Heat (1995)/Heat (1995).mkv", "a")

	if r := e.scanTitle(e.itemID("Dune")); r != (Result{Added: 1, Updated: 1}) {
		t.Fatalf("result = %+v", r)
	}
	if n := e.fp.count() - probes; n != 2 {
		t.Errorf("probed %d files, want 2", n)
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE item_id = ?`, e.itemID("Dune")); c != 2 {
		t.Errorf("Dune has %d files, want 2 (the 4K version joined it)", c)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE title IN ('Heat', 'Dune (2021) Trailer')`); c != 0 {
		t.Errorf("files outside the title's folder were added")
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE path = ? AND size = 7`, dune); c != 1 {
		t.Errorf("changed file not updated")
	}

	os.RemoveAll(filepath.Join(e.root, "movies/Dune (2021)"))
	if r := e.scanTitle(e.itemID("Dune")); r != (Result{Removed: 2}) {
		t.Fatalf("after removing the folder: %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE title = 'Dune'`); c != 0 {
		t.Errorf("Dune not removed")
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE title = 'Alien'`); c != 1 {
		t.Errorf("Alien was touched")
	}
}

func TestScanTitleMovieInLibraryRootAddsNothing(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	e.write("movies/Alien (1979).mkv", "a")
	e.scan(movies)

	e.write("movies/Dune (2021).mkv", "changed")
	e.write("movies/Alien (1979).mkv", "changed")
	e.write("movies/Heat (1995).mkv", "a")
	if r := e.scanTitle(e.itemID("Dune")); r != (Result{Updated: 1}) {
		t.Fatalf("result = %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind = 'movie'`); c != 2 {
		t.Errorf("movies = %d, want 2", c)
	}
}

func TestScanTitleSeries(t *testing.T) {
	e := newEnv(t)
	series := e.library("series", "series")
	e.write("series/Show/Season 1/Show.S01E01.mkv", "a")
	gone := e.write("series/Show/Season 1/Show.S01E02.mkv", "a")
	e.write("series/Other/Other.S01E01.mkv", "a")
	e.scan(series)

	os.Remove(gone)
	e.write("series/Show/Season 2/Show.S02E01.mkv", "a")
	e.write("series/Other/Other.S01E02.mkv", "a")
	if r := e.scanTitle(e.itemID("Show")); r != (Result{Added: 1, Removed: 1}) {
		t.Fatalf("result = %+v", r)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind = 'season' AND parent_id = ?`, e.itemID("Show")); c != 2 {
		t.Errorf("Show has %d seasons, want 2", c)
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE path LIKE '%Other.S01E02%'`); c != 0 {
		t.Errorf("another series was scanned")
	}
}

func TestScanTitleRefusesOtherItems(t *testing.T) {
	e := newEnv(t)
	series := e.library("series", "series")
	e.write("series/Show/Show.S01E01.mkv", "a")
	e.scan(series)
	var ep int64
	if err := e.db.QueryRow(`SELECT id FROM items WHERE kind = 'episode'`).Scan(&ep); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{ep, 9999} {
		if _, err := e.s.ScanTitle(context.Background(), id); !errors.Is(err, ErrNotTitle) {
			t.Errorf("item %d: err = %v, want ErrNotTitle", id, err)
		}
	}
}

func TestScanTitleBusyDuringLibraryScan(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	e.scan(movies)
	e.s.scanMu.Lock()
	defer e.s.scanMu.Unlock()
	if _, err := e.s.ScanTitle(context.Background(), e.itemID("Dune")); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

func TestScanTitleUnmountedLibraryRemovesNothing(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021)/Dune (2021).mkv", "a")
	e.scan(movies)
	os.RemoveAll(filepath.Join(e.root, "movies/Dune (2021)"))
	if _, err := e.s.ScanTitle(context.Background(), e.itemID("Dune")); err == nil {
		t.Fatal("no error for an empty library root")
	}
	if c := e.count(`SELECT COUNT(*) FROM files`); c != 1 {
		t.Errorf("files removed")
	}
}

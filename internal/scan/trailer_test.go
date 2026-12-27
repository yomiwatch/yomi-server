package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsTrailerPath(t *testing.T) {
	for _, c := range []struct {
		rel  string
		want bool
	}{
		{"Dune (2021)/Dune (2021)-trailer.mkv", true},
		{"Dune (2021)/Dune (2021).trailer.mp4", true},
		{"Dune (2021)/Dune (2021)_trailer.mkv", true},
		{"Dune (2021)/Dune (2021) trailer.mkv", true},
		{"Dune (2021)/Dune (2021) - Trailer.mkv", true},
		{"Dune (2021)/Dune (2021)-TRAILER2.mkv", true},
		{"Dune (2021)/trailer.mkv", true},
		{"Dune (2021)/Trailer3.mkv", true},
		{"Dune (2021)/Trailers/Official.mkv", true},
		{"Dune (2021)/trailer/Teaser.mkv", true},
		{"Show/TRAILERS/sub/a.mkv", true},
		{"Dune (2021)/Dune (2021).mkv", false},
		{"Dune (2021)/Dune (2021)trailer.mkv", false},
		{"Trailer Park Boys/Season 1/Trailer Park Boys S01E01.mkv", false},
		{"Trailer Park Boys/Season 1/Trailer Park Boys - S01E02 - Get Out of My Trailer.mkv", false},
		{"Show/Show 1x03 Trailer.mkv", false},
		{"Show/Show S01E03 - Trailer.mkv", false},
		{"Show/Show S01E03-trailer.mkv", true},
		{"Show/Show.S01E03.trailer2.mkv", true},
		{"The Trailer (2010)/The Trailer (2010).mkv", false},
		{"Trailers2/a.mkv", false},
		{"Dune (2021)/trailer-talk.mkv", false},
	} {
		if got := IsTrailerPath(c.rel); got != c.want {
			t.Errorf("IsTrailerPath(%q) = %v, want %v", c.rel, got, c.want)
		}
	}
}

// trailers returns the stored trailers: path inside e.root → title of
// their item.
func (e *env) trailers() map[string]string {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT t.path, i.title FROM trailers t JOIN items i ON i.id = t.item_id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, title string
		if err := rows.Scan(&p, &title); err != nil {
			e.t.Fatal(err)
		}
		rel, _ := filepath.Rel(e.root, p)
		out[filepath.ToSlash(rel)] = title
	}
	return out
}

func sameMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func TestScanStoresMovieTrailers(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	for _, p := range []string{
		"movies/Dune (2021)/Dune (2021).mkv",
		"movies/Dune (2021)/Dune (2021)-trailer.mkv", // its video
		"movies/Alien (1979).mkv",
		"movies/Heat (1995).mkv",
		"movies/alien (1979).Trailer2.mkv", // its video, among other movies
		"movies/Arrival (2016)/Arrival.2016.1080p.mkv",
		"movies/Arrival (2016)/Arrival-trailer.mkv", // no such video: the one movie of the folder
		"movies/Arrival (2016)/trailer.mp4",         // the one movie of the folder
		"movies/Blade Runner (1982)/Blade Runner (1982).mkv",
		"movies/Blade Runner (1982)/Trailers/Official.mkv", // the folder above
		"movies/Orphan-trailer.mkv",                        // no video, several movies: ignored
		"movies/Two/A (2001).mkv",
		"movies/Two/B (2002).mkv",
		"movies/Two/trailer.mkv",   // two movies: ignored
		"movies/Trailers/Lost.mkv", // the root holds several movies: ignored
	} {
		e.write(p, "a")
	}
	if r := e.scan(movies); r.Added != 7 {
		t.Fatalf("result %+v, want the 7 movie files added", r)
	}
	if n := len(find(e.items(), "movie")); n != 7 {
		t.Errorf("%d movies, want 7 (trailers are no movies)", n)
	}
	want := map[string]string{
		"movies/Dune (2021)/Dune (2021)-trailer.mkv":       "Dune",
		"movies/alien (1979).Trailer2.mkv":                 "Alien",
		"movies/Arrival (2016)/Arrival-trailer.mkv":        "Arrival",
		"movies/Arrival (2016)/trailer.mp4":                "Arrival",
		"movies/Blade Runner (1982)/Trailers/Official.mkv": "Blade Runner",
	}
	if got := e.trailers(); !sameMap(got, want) {
		t.Fatalf("trailers %v, want %v", got, want)
	}
	if n := e.count(`SELECT COUNT(*) FROM trailers WHERE probe_json != '' AND problem = '' AND size = 1 AND mtime > 0`); n != len(want) {
		t.Errorf("%d trailers probed, want %d", n, len(want))
	}
}

func TestScanStoresSeriesTrailers(t *testing.T) {
	e := newEnv(t)
	series := e.library("series", "series")
	for _, p := range []string{
		"series/Show/Season 1/Show S01E01.mkv",
		"series/Show/Season 1/Show S01E02.mkv",
		"series/Show/trailer.mkv",
		"series/Show/Trailers/Teaser.mkv",
		"series/Other/Season 1/Other S01E01 - Get Out of My Trailer.mkv", // an episode
		"series/Other/Season 1/Other S01E01-trailer.mkv",                 // its series
		"series/trailer.mkv",                                             // the root: ignored
		"series/Empty/trailer.mkv",                                       // no episodes: ignored
	} {
		e.write(p, "a")
	}
	e.scan(series)
	if n := len(find(e.items(), "episode")); n != 3 {
		t.Errorf("%d episodes, want 3", n)
	}
	want := map[string]string{
		"series/Show/trailer.mkv":                        "Show",
		"series/Show/Trailers/Teaser.mkv":                "Show",
		"series/Other/Season 1/Other S01E01-trailer.mkv": "Other",
	}
	if got := e.trailers(); !sameMap(got, want) {
		t.Fatalf("trailers %v, want %v", got, want)
	}
}

func TestRescanTrailers(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021)/Dune (2021).mkv", "a")
	tr := e.write("movies/Dune (2021)/trailer.mkv", "a")
	e.scan(movies)
	probes := e.fp.count()

	e.scan(movies)
	if n := e.fp.count() - probes; n != 0 {
		t.Errorf("unchanged rescan probed %d files", n)
	}
	e.write("movies/Dune (2021)/trailer.mkv", "changed")
	e.scan(movies)
	if n := e.fp.count() - probes; n != 1 {
		t.Errorf("changed trailer: probed %d files, want 1", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM trailers WHERE path = ? AND size = 7`, tr); n != 1 {
		t.Error("changed trailer not updated")
	}

	// A second movie in the folder: the trailer has no title any more.
	e.write("movies/Dune (2021)/Arrival (2016).mkv", "a")
	e.scan(movies)
	if got := e.trailers(); len(got) != 0 {
		t.Errorf("trailer without a title kept: %v", got)
	}
	os.Remove(filepath.Join(e.root, "movies/Dune (2021)/Arrival (2016).mkv"))
	e.scan(movies)
	if got := e.trailers(); len(got) != 1 {
		t.Fatalf("trailers %v, want it back", got)
	}

	os.Remove(tr)
	e.scan(movies)
	if got := e.trailers(); len(got) != 0 {
		t.Errorf("removed trailer kept: %v", got)
	}
}

func TestTrailerMovesToItsTitle(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021).mkv", "a")
	e.write("movies/Heat (1995).mkv", "a")
	tr := e.write("movies/Heat (1995)-trailer.mkv", "a")
	e.scan(movies)
	if got := e.trailers(); got["movies/Heat (1995)-trailer.mkv"] != "Heat" {
		t.Fatalf("trailers %v", got)
	}
	// Renamed in place (same size and mtime): it now goes with Dune.
	moved := filepath.Join(e.root, "movies/Dune (2021)-trailer.mkv")
	if err := os.Rename(tr, moved); err != nil {
		t.Fatal(err)
	}
	e.scan(movies)
	if got := e.trailers(); !sameMap(got, map[string]string{"movies/Dune (2021)-trailer.mkv": "Dune"}) {
		t.Fatalf("trailers %v", got)
	}
}

// A trailer file that an older scan added as a movie, or as a version of
// one, is removed as such; it is a trailer now.
func TestTrailersAddedAsMoviesAreCleanedUp(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021)/Dune (2021).mkv", "a")
	version := e.write("movies/Dune (2021)/Dune (2021)-trailer.mkv", "a")
	own := e.write("movies/Dune (2021)/Trailers/Teaser.mkv", "a")
	e.scan(movies)
	dune := e.itemID("Dune")
	// What an older scan made of them.
	if _, err := e.db.Exec(`DELETE FROM trailers`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO files(item_id, path, size, mtime, probe_json) VALUES(?, ?, 1, 1, '{}')`, dune, version); err != nil {
		t.Fatal(err)
	}
	res, err := e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, status, added_at) VALUES('movie', ?, 'Teaser', 'teaser', 'ok', 1)`, movies)
	if err != nil {
		t.Fatal(err)
	}
	teaser, _ := res.LastInsertId()
	if _, err := e.db.Exec(`INSERT INTO files(item_id, path, size, mtime, probe_json) VALUES(?, ?, 1, 1, '{}')`, teaser, own); err != nil {
		t.Fatal(err)
	}

	if r := e.scan(movies); r.Removed != 2 {
		t.Fatalf("result %+v, want 2 removed", r)
	}
	if n := e.count(`SELECT COUNT(*) FROM files`); n != 1 {
		t.Errorf("%d files, want only Dune's own", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM items WHERE id = ?`, teaser); n != 0 {
		t.Error("the movie made of a trailer was not removed")
	}
	want := map[string]string{
		"movies/Dune (2021)/Dune (2021)-trailer.mkv": "Dune",
		"movies/Dune (2021)/Trailers/Teaser.mkv":     "Dune",
	}
	if got := e.trailers(); !sameMap(got, want) {
		t.Fatalf("trailers %v, want %v", got, want)
	}
}

func TestScanTitleAddsTrailersButRemovesNone(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021)/Dune (2021).mkv", "a")
	e.write("movies/Dune (2021)/Trailers/Teaser.mkv", "a")
	e.scan(movies)
	dune := e.itemID("Dune")

	// Not in the title's walk (a subfolder) but still on disk; and a new one next to the movie.
	e.write("movies/Dune (2021)/Dune (2021) trailer.mkv", "a")
	if r := e.scanTitle(dune); r != (Result{}) {
		t.Fatalf("result %+v", r)
	}
	want := map[string]string{
		"movies/Dune (2021)/Trailers/Teaser.mkv":     "Dune",
		"movies/Dune (2021)/Dune (2021) trailer.mkv": "Dune",
	}
	if got := e.trailers(); !sameMap(got, want) {
		t.Fatalf("trailers %v, want %v", got, want)
	}
	os.Remove(filepath.Join(e.root, "movies/Dune (2021)/Dune (2021) trailer.mkv"))
	e.scanTitle(dune)
	if got := e.trailers(); !sameMap(got, want) {
		t.Fatalf("a title scan removed a trailer: %v", got)
	}
	e.scan(movies)
	if got := e.trailers(); len(got) != 1 {
		t.Fatalf("library scan kept the removed trailer: %v", got)
	}
}

func TestRecentlyWrittenTrailerWaits(t *testing.T) {
	e := newEnv(t)
	movies := e.library("movies", "movies")
	e.write("movies/Dune (2021)/Dune (2021).mkv", "a")
	tr := e.write("movies/Dune (2021)/trailer.mkv", "a")
	recent := fixedNow.Add(-2 * time.Second)
	os.Chtimes(tr, recent, recent)
	e.scan(movies)
	if got := e.trailers(); len(got) != 0 {
		t.Fatalf("trailer still being written was stored: %v", got)
	}
	old := fixedNow.Add(-time.Hour)
	os.Chtimes(tr, old, old)
	e.scan(movies)
	// Being written again: the stored row stays.
	e.write("movies/Dune (2021)/trailer.mkv", "bigger")
	os.Chtimes(tr, recent, recent)
	e.scan(movies)
	if n := e.count(`SELECT COUNT(*) FROM trailers WHERE size = 1`); n != 1 {
		t.Error("stored trailer changed or removed while being written")
	}
}

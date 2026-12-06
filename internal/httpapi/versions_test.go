package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// matchedMovie adds a movie matched with tmdb, with one file named file in
// the library folder.
func (e *env) matchedMovie(title string, tmdbID int64, file string) (itemID, fileID int64) {
	e.t.Helper()
	r, err := e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, year, tmdb_id, status, added_at)
		VALUES('movie', ?, ?, lower(?), 2001, ?, 'ok', 1)`, e.lib, title, title, tmdbID)
	if err != nil {
		e.t.Fatal(err)
	}
	itemID, _ = r.LastInsertId()
	r, err = e.db.Exec(`INSERT INTO files(item_id, path) VALUES(?, ?)`, itemID, filepath.Join(e.media, "movies", file))
	if err != nil {
		e.t.Fatal(err)
	}
	fileID, _ = r.LastInsertId()
	return itemID, fileID
}

// A scan started from the admin API merges versions after the enrichment,
// with an event that records which movie and files were merged away.
func TestScanMergesVersions(t *testing.T) {
	e := newEnv(t)
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) { return scan.Result{}, nil }
	a, _ := e.matchedMovie("Film", 5, "Film (2001) 1080p.mkv")
	b, fb := e.matchedMovie("Film", 5, "Film (2001) 2160p.mkv")
	e.runScan()
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM items WHERE kind = 'movie'`).Scan(&n)
	if n != 1 {
		t.Fatalf("movies = %d, want 1", n)
	}
	got := e.eventsOf("versions_merged")
	if len(got) != 1 || got[0].ItemID == nil || *got[0].ItemID != a || got[0].Data["title"] != "Film" ||
		got[0].Data["versions"] != float64(2) {
		t.Fatalf("events = %+v", got)
	}
	merged, _ := got[0].Data["merged"].([]any)
	if len(merged) != 1 {
		t.Fatalf("merged = %#v", got[0].Data["merged"])
	}
	m := merged[0].(map[string]any)
	files, _ := m["fileIds"].([]any)
	if m["itemId"] != float64(b) || len(files) != 1 || files[0] != float64(fb) {
		t.Fatalf("merged = %#v", m)
	}
}

// The automatic merge after a scan keeps movies with different years in
// their file names apart.
func TestScanKeepsDifferentYearsApart(t *testing.T) {
	e := newEnv(t)
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) { return scan.Result{}, nil }
	e.matchedMovie("Dune", 5, "Dune (1984).mkv")
	e.matchedMovie("Dune", 5, "Dune (2021).mkv")
	e.runScan()
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM items WHERE kind = 'movie'`).Scan(&n)
	if n != 2 {
		t.Fatalf("movies = %d, want 2", n)
	}
}

// Matching the movie that gets merged away answers with the surviving id;
// a manual match merges whatever the years.
func TestAssignReturnsSurvivor(t *testing.T) {
	e := newEnv(t)
	a, _ := e.matchedMovie("Dune", 5, "Dune (1984).mkv")
	b, _ := e.matchedMovie("Dune", 6, "Dune (2021).mkv")
	e.db.Exec(`UPDATE items SET tmdb_id = 5 WHERE id = ?`, b) // what Matcher.Assign writes; the fake does not
	w := e.adminDo("POST", "/items/"+itoa(b)+"/assign", map[string]int{"tmdbId": 5})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[struct {
		ItemID int64 `json:"itemId"`
	}](t, w); got.ItemID != a {
		t.Fatalf("itemId = %d, want %d", got.ItemID, a)
	}
	// Matching the survivor (or a movie without a twin) gives its own id.
	w = e.adminDo("POST", "/items/"+itoa(a)+"/assign", map[string]int{"tmdbId": 5})
	wantStatus(t, w, http.StatusOK)
	if got := decodeBody[struct {
		ItemID int64 `json:"itemId"`
	}](t, w); got.ItemID != a {
		t.Fatalf("itemId = %d, want %d", got.ItemID, a)
	}
}

// A running session of a movie that is merged away follows it to the
// survivor.
func TestMergeMovesPlays(t *testing.T) {
	e := newEnv(t)
	a, _ := e.matchedMovie("Film", 5, "Film (2001) 1080p.mkv")
	b, fb := e.matchedMovie("Film", 5, "Film (2001) 2160p.mkv")
	other, _ := e.matchedMovie("Other", 9, "Other (2001).mkv")
	e.api.mu.Lock()
	e.api.plays["s1"] = &playRecord{sessionID: "s1", itemID: b, fileID: fb}
	e.api.plays["s2"] = &playRecord{sessionID: "s2", itemID: other}
	e.api.mu.Unlock()
	if moved := e.api.MergeVersions(context.Background(), 0); moved[b] != a {
		t.Fatalf("moved = %v", moved)
	}
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	if got := e.api.plays["s1"]; got.itemID != a || got.fileID != fb {
		t.Fatalf("s1 = %+v, want item %d", got, a)
	}
	if got := e.api.plays["s2"].itemID; got != other {
		t.Fatalf("s2 item = %d", got)
	}
}

// With item=, a movie result that another movie of the item's library is
// already matched with says so, for the confirmation in the dialog.
func TestSearchMarksInLibrary(t *testing.T) {
	fs := &fakeSearcher{movies: []tmdb.Result{{ID: 5, Title: "Film"}, {ID: 6, Title: "Else"}}}
	e := newEnv(t, withSearch(fs))
	a, _ := e.matchedMovie("Film", 5, "Film (2001).mkv")
	b, _ := e.matchedMovie("Film 4K", 0, "Film 4K.mkv")
	e.db.Exec(`UPDATE items SET tmdb_id = NULL, year = NULL WHERE id = ?`, b)
	type hit struct {
		TMDBID    int64 `json:"tmdbId"`
		InLibrary *struct {
			ItemID int64  `json:"itemId"`
			Title  string `json:"title"`
			Year   *int   `json:"year"`
		} `json:"inLibrary"`
	}
	got := decodeBody[[]hit](t, e.adminDo("GET", "/tmdb/search?kind=movie&q=Film&item="+itoa(b), nil))
	if len(got) != 2 || got[0].InLibrary == nil || got[0].InLibrary.ItemID != a || got[0].InLibrary.Title != "Film" ||
		got[0].InLibrary.Year == nil || *got[0].InLibrary.Year != 2001 || got[1].InLibrary != nil {
		t.Fatalf("results = %+v", got)
	}
	// The item's own match does not count.
	got = decodeBody[[]hit](t, e.adminDo("GET", "/tmdb/search?kind=movie&q=Film&item="+itoa(a), nil))
	if got[0].InLibrary != nil {
		t.Fatalf("own match marked: %+v", got[0].InLibrary)
	}
	// Without item nothing is marked.
	got = decodeBody[[]hit](t, e.adminDo("GET", "/tmdb/search?kind=movie&q=Film", nil))
	if got[0].InLibrary != nil {
		t.Fatalf("marked without item: %+v", got[0].InLibrary)
	}
	w := e.adminDo("GET", "/tmdb/search?kind=movie&q=Film&item=x", nil)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_query")
}

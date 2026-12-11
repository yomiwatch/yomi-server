package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

type fakeSearcher struct {
	movies, series []tmdb.Result
	err            error
	calls          []string
	imageBase      string // default https://img
}

func (f *fakeSearcher) SearchMovie(ctx context.Context, title string, year int) ([]tmdb.Result, error) {
	f.calls = append(f.calls, fmt.Sprintf("movie:%s:%d", title, year))
	return f.movies, f.err
}

func (f *fakeSearcher) SearchTV(ctx context.Context, title string, year int) ([]tmdb.Result, error) {
	f.calls = append(f.calls, fmt.Sprintf("tv:%s:%d", title, year))
	return f.series, f.err
}

func (f *fakeSearcher) ImageURL(size, path string) string {
	base := f.imageBase
	if base == "" {
		base = "https://img"
	}
	return base + "/" + size + path
}

func withSearch(s Searcher) func(*Config) { return func(c *Config) { c.Search = s } }

type searchHit struct {
	TMDBID    int64   `json:"tmdbId"`
	Title     string  `json:"title"`
	Year      *int    `json:"year"`
	Overview  string  `json:"overview"`
	PosterURL *string `json:"posterUrl"`
}

func TestSearchMapsAndCaps(t *testing.T) {
	fs := &fakeSearcher{}
	for i := 1; i <= 25; i++ {
		fs.movies = append(fs.movies, tmdb.Result{ID: int64(i), Title: fmt.Sprint("M", i), Year: 2000 + i})
	}
	fs.movies[0].PosterPath = "/p.jpg"
	fs.movies[0].Overview = "About it"
	fs.movies[1].Year = 0
	e := newEnv(t, withSearch(fs))
	w := e.adminDo("GET", "/tmdb/search?kind=movie&q=%20Some%20Movie%20&year=2019", nil)
	wantStatus(t, w, http.StatusOK)
	var got []searchHit
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 20 {
		t.Fatalf("got %d results, want 20", len(got))
	}
	if got[0].TMDBID != 1 || got[0].Title != "M1" || got[0].Year == nil || *got[0].Year != 2001 ||
		got[0].Overview != "About it" || got[0].PosterURL == nil || *got[0].PosterURL != "/admin/api/v1/tmdb/posters/p.jpg" {
		t.Fatalf("first = %+v", got[0])
	}
	if got[1].Year != nil || got[1].PosterURL != nil {
		t.Fatalf("second = %+v, want null year and posterUrl", got[1])
	}
	if !strings.Contains(w.Body.String(), `"year":null`) || !strings.Contains(w.Body.String(), `"posterUrl":null`) {
		t.Fatalf("body = %s", w.Body)
	}
	if len(fs.calls) != 1 || fs.calls[0] != "movie:Some Movie:2019" {
		t.Fatalf("calls = %v", fs.calls)
	}
}

func TestSearchSeriesCallsTV(t *testing.T) {
	fs := &fakeSearcher{series: []tmdb.Result{{ID: 7, Title: "Show"}}}
	e := newEnv(t, withSearch(fs))
	w := e.adminDo("GET", "/tmdb/search?kind=series&q=Show", nil)
	wantStatus(t, w, http.StatusOK)
	if len(fs.calls) != 1 || fs.calls[0] != "tv:Show:0" {
		t.Fatalf("calls = %v", fs.calls)
	}
	// No results is an empty list, not null.
	fs.series = nil
	w = e.adminDo("GET", "/tmdb/search?kind=series&q=Show", nil)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("body = %s", w.Body)
	}
}

func TestSearchInvalidQuery(t *testing.T) {
	e := newEnv(t, withSearch(&fakeSearcher{}))
	for _, q := range []string{
		"kind=movie", "kind=movie&q=", "kind=movie&q=%20%20", "kind=other&q=x", "q=x",
		"kind=movie&q=" + strings.Repeat("a", 201),
		"kind=movie&q=x&year=abc", "kind=movie&q=x&year=1869", "kind=movie&q=x&year=2101",
	} {
		w := e.adminDo("GET", "/tmdb/search?"+q, nil)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_query")
	}
	wantStatus(t, e.adminDo("GET", "/tmdb/search?kind=movie&q=x&year=1870", nil), http.StatusOK)
	wantStatus(t, e.adminDo("GET", "/tmdb/search?kind=movie&q="+strings.Repeat("a", 200), nil), http.StatusOK)
}

func TestSearchErrors(t *testing.T) {
	fs := &fakeSearcher{err: errors.New("boom")}
	e := newEnv(t, withSearch(fs))
	w := e.adminDo("GET", "/tmdb/search?kind=movie&q=x", nil)
	wantStatus(t, w, http.StatusBadGateway)
	wantError(t, w, "tmdb_failed")
	fs.err = tmdb.ErrNoKey
	w = e.adminDo("GET", "/tmdb/search?kind=movie&q=x", nil)
	wantStatus(t, w, http.StatusServiceUnavailable)
	wantError(t, w, "tmdb_no_key")
}

func TestSearchNilSearcher(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("GET", "/tmdb/search?kind=movie&q=x", nil)
	wantStatus(t, w, http.StatusServiceUnavailable)
	wantError(t, w, "tmdb_no_key")
}

func TestUnmatchedSuggestions(t *testing.T) {
	e := newEnv(t)
	item, _ := e.movie("Unknown", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, item)
	e.db.Exec(`UPDATE files SET path = ? WHERE item_id = ?`, e.media+"/movies/Some.Movie.2019.1080p.mkv", item)
	show, _, _ := e.series("Foo.Bar.2010")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, show)
	plain, _ := e.movie("Plain", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, plain)
	e.db.Exec(`UPDATE files SET path = ? WHERE item_id = ?`, e.media+"/movies/Plain Film.mkv", plain)

	type suggestion struct {
		SuggestedQuery string `json:"suggestedQuery"`
		SuggestedYear  *int   `json:"suggestedYear"`
	}
	of := func(id int64) suggestion {
		t.Helper()
		w := e.adminDo("GET", "/items/"+itoa(id), nil)
		wantStatus(t, w, http.StatusOK)
		return decodeBody[suggestion](t, w)
	}
	g := of(item)
	if g.SuggestedQuery != "Some Movie" || g.SuggestedYear == nil || *g.SuggestedYear != 2019 {
		t.Fatalf("movie = %+v", g)
	}
	g = of(show)
	if g.SuggestedQuery != "Foo Bar" || g.SuggestedYear == nil || *g.SuggestedYear != 2010 {
		t.Fatalf("series = %+v", g)
	}
	g = of(plain)
	if g.SuggestedQuery != "Plain Film" || g.SuggestedYear != nil {
		t.Fatalf("plain = %+v", g)
	}
}

// year is null when unknown (as in /tmdb/search), never left out.
func TestAdminItemYearNullable(t *testing.T) {
	e := newEnv(t)
	known, _ := e.movie("Known", probeH264, "")
	unknown, _ := e.movie("Unknown", probeH264, "")
	e.db.Exec(`UPDATE items SET year = 2019 WHERE id = ?`, known)
	e.db.Exec(`UPDATE items SET year = NULL WHERE id = ?`, unknown)
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id IN (?, ?)`, known, unknown)

	check := func(what string, items []map[string]any) {
		t.Helper()
		seen := 0
		for _, it := range items {
			year, ok := it["year"]
			if !ok {
				t.Fatalf("%s: year left out: %v", what, it)
			}
			switch int64(it["id"].(float64)) {
			case known:
				seen++
				if year != float64(2019) {
					t.Fatalf("%s: known year = %v", what, year)
				}
			case unknown:
				seen++
				if year != nil {
					t.Fatalf("%s: unknown year = %v, want null", what, year)
				}
			}
		}
		if seen != 2 {
			t.Fatalf("%s: %d of 2 items: %v", what, seen, items)
		}
	}
	w := e.adminDo("GET", "/items?kind=movie&filter=unrecognized", nil)
	wantStatus(t, w, http.StatusOK)
	check("/items", decodeBody[struct {
		Items []map[string]any `json:"items"`
	}](t, w).Items)
	var details []map[string]any
	for _, id := range []int64{known, unknown} {
		w = e.adminDo("GET", "/items/"+itoa(id), nil)
		wantStatus(t, w, http.StatusOK)
		details = append(details, decodeBody[map[string]any](t, w))
	}
	check("/items/{id}", details)
	w = e.adminDo("GET", "/items/"+itoa(unknown), nil)
	wantStatus(t, w, http.StatusOK)
	check("/items/{id}", []map[string]any{decodeBody[map[string]any](t, w), {"id": float64(known), "year": float64(2019)}})
}

// The manual search puts an exact title (and year) first, like the
// automatic match, instead of TMDB's popularity order.
func TestSearchExactTitleFirst(t *testing.T) {
	fs := &fakeSearcher{movies: []tmdb.Result{
		{ID: 1, Title: "Spring Breakers", Year: 2013},
		{ID: 2, Title: "Spring", Year: 2019},
	}}
	e := newEnv(t, withSearch(fs))
	w := e.adminDo("GET", "/tmdb/search?kind=movie&q=Spring", nil)
	wantStatus(t, w, http.StatusOK)
	var got []searchHit
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].TMDBID != 2 || got[1].TMDBID != 1 {
		t.Fatalf("order = %+v, want Spring before Spring Breakers", got)
	}
}

// A search result's poster comes through the server (the admin CSP allows
// no other site), and only a TMDB file name is passed on.
func TestTMDBPosterProxy(t *testing.T) {
	var asked []string
	tmdbImages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/w185/p.jpg":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "JPEGDATA")
		case "/w185/big.jpg":
			w.Write(make([]byte, maxSearchPoster+1))
		case "/w185/moved.jpg":
			http.Redirect(w, r, "http://elsewhere.example/x.jpg", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer tmdbImages.Close()
	e := newEnv(t, withSearch(&fakeSearcher{imageBase: tmdbImages.URL}))

	w := e.adminDo("GET", "/tmdb/posters/p.jpg", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != "JPEGDATA" || w.Header().Get("Content-Type") != "image/jpeg" ||
		w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("poster: %q %v", w.Body, w.Header())
	}
	wantStatus(t, e.adminDo("GET", "/tmdb/posters/missing.jpg", nil), http.StatusNotFound)
	wantStatus(t, e.adminDo("GET", "/tmdb/posters/moved.jpg", nil), http.StatusNotFound)
	wantStatus(t, e.adminDo("GET", "/tmdb/posters/big.jpg", nil), http.StatusBadGateway)
	n := len(asked)
	for _, bad := range []string{"x.svg", "a.jpg.html", "..%2Fx.jpg", "%2E%2E.jpg", "a%2Fb.jpg"} {
		if w := e.adminDo("GET", "/tmdb/posters/"+bad, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if len(asked) != n {
		t.Fatalf("refused names reached TMDB: %v", asked[n:])
	}
	// Only for the server administrator.
	wantStatus(t, e.do(e.h, "GET", "/admin/api/v1/tmdb/posters/p.jpg", nil), http.StatusUnauthorized)
}

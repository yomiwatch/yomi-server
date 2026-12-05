package httpapi

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

type browseItemResp struct {
	adminItemResp
	Poster       string `json:"poster"`
	AddedAt      int64  `json:"addedAt"`
	EpisodeCount int    `json:"episodeCount"`
}

type browseResp struct {
	Items []browseItemResp `json:"items"`
	Total int              `json:"total"`
}

func (e *env) browse(query string) browseResp {
	e.t.Helper()
	w := e.adminDo("GET", "/items?"+query, nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[browseResp](e.t, w)
}

func browseIDs(r browseResp) []int64 {
	ids := []int64{}
	for _, it := range r.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func wantIDs(t *testing.T, what string, r browseResp, want ...int64) {
	t.Helper()
	got := browseIDs(r)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestBrowseMoviesSortsAndPages(t *testing.T) {
	e := newEnv(t)
	alpha, _ := e.movie("Alpha", probeH264, "")
	beta, _ := e.movie("beta", probeH264, "")
	gamma, _ := e.movie("Gamma", probeH264, "")
	zz, _ := e.movie("zz.mkv", probeH264, "")
	e.db.Exec(`UPDATE items SET added_at = 1 WHERE id = ?`, alpha)
	e.db.Exec(`UPDATE items SET added_at = 3 WHERE id = ?`, beta)
	e.db.Exec(`UPDATE items SET added_at = 2, year = 1999 WHERE id = ?`, gamma)
	e.db.Exec(`UPDATE items SET added_at = 0, status = 'unrecognized' WHERE id = ?`, zz)

	r := e.browse("kind=movie")
	if r.Total != 4 {
		t.Fatalf("total = %d", r.Total)
	}
	wantIDs(t, "recent", r, beta, gamma, alpha, zz)
	wantIDs(t, "title", e.browse("kind=movie&sort=title"), alpha, beta, gamma, zz)
	e.db.Exec(`UPDATE items SET year = 1999 WHERE id = ?`, alpha)
	e.db.Exec(`UPDATE items SET year = 2020 WHERE id = ?`, zz)
	// 2020 zz, then 1999 ties by sort_title (alpha, gamma), unknown year last.
	wantIDs(t, "year", e.browse("kind=movie&sort=year"), zz, alpha, gamma, beta)

	r = e.browse("kind=movie&offset=1&limit=2")
	if len(r.Items) != 2 || r.Total != 4 {
		t.Fatalf("page = %+v", r)
	}
}

func TestBrowseIncludesUnrecognizedAndPosterless(t *testing.T) {
	e := newEnv(t)
	zz, _ := e.movie("zz.mkv", probeH264, "")
	p, _ := e.movie("Poster", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, zz)
	e.db.Exec(`UPDATE items SET poster = 'p1' WHERE id = ?`, p)
	for _, it := range e.browse("kind=movie").Items {
		switch it.ID {
		case zz:
			if it.Status != "unrecognized" || it.Poster != "" {
				t.Fatalf("unrecognized = %+v", it)
			}
		case p:
			if it.Poster != "/api/v1/images/p1" {
				t.Fatalf("poster = %q", it.Poster)
			}
		}
	}
}

func TestBrowseSeries(t *testing.T) {
	e := newEnv(t)
	s, season1, _ := e.series("Show")
	var season2 int64
	res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, added_at)
		VALUES('season', ?, ?, 'Season 2', 'season 2', 2, 1)`, s, e.lib)
	if err != nil {
		t.Fatal(err)
	}
	season2, _ = res.LastInsertId()
	for i, p := range []int64{season1, season2} {
		if _, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, episode, added_at)
			VALUES('episode', ?, ?, 'Ep', 'ep', 2, ?, ?)`, p, e.lib, i+5, 10+i*5); err != nil {
			t.Fatal(err)
		}
	}
	r := e.browse("kind=series")
	if r.Total != 1 || len(r.Items) != 1 {
		t.Fatalf("series = %+v", r)
	}
	if it := r.Items[0]; it.ID != s || it.Kind != "series" || it.EpisodeCount != 3 || it.AddedAt != 15 {
		t.Fatalf("series item = %+v", it)
	}
}

func TestBrowseSearchLiteral(t *testing.T) {
	e := newEnv(t)
	w, _ := e.movie("100% Wolf", probeH264, "")
	u, _ := e.movie("under_score", probeH264, "")
	e.movie("Plain", probeH264, "")
	wantIDs(t, "100%", e.browse("kind=movie&q=100%25"), w)
	wantIDs(t, "_", e.browse("kind=movie&q=_"), u)
	wantIDs(t, "WOLF", e.browse("kind=movie&q=WOLF"), w)
}

func TestBrowseLibraryFilter(t *testing.T) {
	e := newEnv(t)
	a, _ := e.movie("Alpha", probeH264, "")
	res, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, e.media+"/other")
	if err != nil {
		t.Fatal(err)
	}
	lib2, _ := res.LastInsertId()
	res, err = e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, 'Other', 'other', 1)`, lib2)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := res.LastInsertId()
	wantIDs(t, "lib1", e.browse("kind=movie&library="+itoa(e.lib)), a)
	wantIDs(t, "lib2", e.browse("kind=movie&library="+itoa(lib2)), b)
}

func TestBrowseBadParams(t *testing.T) {
	e := newEnv(t)
	for q, code := range map[string]string{
		"kind=season":           "invalid_query",
		"kind=movie&sort=size":  "invalid_query",
		"kind=movie&limit=-1":   "invalid_paging",
		"kind=movie&offset=abc": "invalid_paging",
	} {
		w := e.adminDo("GET", "/items?"+q, nil)
		wantStatus(t, w, http.StatusBadRequest)
		if !contains(w.Body.String(), code) {
			t.Fatalf("%s: body = %s, want %s", q, w.Body, code)
		}
	}
	tx, _ := e.db.Begin()
	for i := 0; i < 250; i++ {
		tx.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, 'm', 'm', 1)`, e.lib)
	}
	tx.Commit()
	if r := e.browse("kind=movie&limit=500"); len(r.Items) != 200 || r.Total != 250 {
		t.Fatalf("limit=500 gave %d items, total %d", len(r.Items), r.Total)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestBrowseUnratedUnchanged(t *testing.T) {
	e := newEnv(t)
	id, _ := e.movie("Alpha", probeH264, "")
	w := e.adminDo("GET", "/items?unrated=true", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[unratedResp](t, w)
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != id || got.Items[0].Title != "Alpha" || got.Items[0].Kind != "movie" {
		t.Fatalf("unrated = %s", w.Body)
	}
}

func TestBrowseLargeLibrary(t *testing.T) {
	e := newEnv(t)
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		if _, err := tx.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, ?, ?, ?)`,
			e.lib, fmt.Sprintf("Movie %d", i), fmt.Sprintf("movie %d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	e.adminDo("GET", "/items?kind=movie", nil) // sets up the admin session
	start := time.Now()
	w := e.adminDo("GET", "/items?kind=movie&sort=recent&limit=60", nil)
	wantStatus(t, w, http.StatusOK)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
	if r := decodeBody[browseResp](t, w); len(r.Items) != 60 || r.Total != 2000 {
		t.Fatalf("got %d items, total %d", len(r.Items), r.Total)
	}
}

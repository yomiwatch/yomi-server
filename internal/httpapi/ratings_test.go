package httpapi

import (
	"net/http"
	"testing"
)

// series adds a series with one season and one episode with a file at
// <library>/<title>/Season 1/E1.mkv.
func (e *env) series(title string) (seriesID, seasonID, episodeID int64) {
	e.t.Helper()
	ins := func(kind string, parent any, title string) int64 {
		r, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, episode, added_at)
			VALUES(?, ?, ?, ?, lower(?), 1, 1, 1)`, kind, parent, e.lib, title, title)
		if err != nil {
			e.t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		return id
	}
	seriesID = ins("series", nil, title)
	seasonID = ins("season", seriesID, "Season 1")
	episodeID = ins("episode", seasonID, "Episode 1")
	if _, err := e.db.Exec(`INSERT INTO files(item_id, path, probe_json) VALUES(?, ?, ?)`,
		episodeID, e.media+"/movies/"+title+"/Season 1/E1.mkv", probeH264); err != nil {
		e.t.Fatal(err)
	}
	return seriesID, seasonID, episodeID
}

type adminItemResp struct {
	ID           int64  `json:"id"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	Year         int    `json:"year"`
	LibraryID    int64  `json:"libraryId"`
	Path         string `json:"path"`
	TMDBID       *int64 `json:"tmdbId"`
	Rating       *int   `json:"rating"`
	RatingSource string `json:"ratingSource"`
	Status       string `json:"status"`
}

type unratedResp struct {
	Items []adminItemResp `json:"items"`
	Total int             `json:"total"`
}

func TestUnratedList(t *testing.T) {
	e := newEnv(t)
	b, _ := e.movie("Bravo", probeH264, "")
	a, _ := e.movie("Alpha", probeH264, "")
	rated, _ := e.movie("Rated", probeH264, "")
	manual, _ := e.movie("Manual", probeH264, "")
	s, _, _ := e.series("Charlie")
	e.db.Exec(`UPDATE items SET rating = 12 WHERE id = ?`, rated)
	e.db.Exec(`UPDATE items SET rating_override = 9 WHERE id = ?`, manual)

	w := e.adminDo("GET", "/items?unrated=true", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[unratedResp](t, w)
	if got.Total != 3 || len(got.Items) != 3 {
		t.Fatalf("unrated = %s", w.Body)
	}
	if got.Items[0].ID != a || got.Items[1].ID != b || got.Items[2].ID != s {
		t.Fatalf("order = %s", w.Body)
	}
	if it := got.Items[0]; it.Kind != "movie" || it.Title != "Alpha" || it.LibraryID != e.lib ||
		it.Path != "/media/movies/Alpha.mkv" || it.Rating != nil || it.RatingSource != "" {
		t.Fatalf("movie = %+v", it)
	}
	if it := got.Items[2]; it.Kind != "series" || it.Path != e.media+"/movies/Charlie" {
		t.Fatalf("series = %+v", it)
	}

	w = e.adminDo("GET", "/items?unrated=true&offset=1&limit=1", nil)
	got = decodeBody[unratedResp](t, w)
	if got.Total != 3 || len(got.Items) != 1 || got.Items[0].ID != b {
		t.Fatalf("page = %s", w.Body)
	}

	w = e.adminDo("GET", "/items", nil)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_query")
	w = e.adminDo("GET", "/items?unrated=true&limit=x", nil)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_paging")
}

func TestRatingOverride(t *testing.T) {
	e := newEnv(t)
	m, _ := e.movie("Alpha", probeH264, "")
	e.db.Exec(`UPDATE items SET rating = 16, tmdb_id = 603 WHERE id = ?`, m)

	w := e.adminDo("GET", "/items/"+itoa(m), nil)
	wantStatus(t, w, http.StatusOK)
	it := decodeBody[adminItemResp](t, w)
	if it.Rating == nil || *it.Rating != 16 || it.RatingSource != "tmdb" || it.TMDBID == nil || *it.TMDBID != 603 ||
		it.Path != "/media/movies/Alpha.mkv" || it.Status != "ok" || it.Kind != "movie" || it.Title != "Alpha" {
		t.Fatalf("item = %s", w.Body)
	}

	w = e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{"rating": 6})
	wantStatus(t, w, http.StatusOK)
	it = decodeBody[adminItemResp](t, w)
	if it.Rating == nil || *it.Rating != 6 || it.RatingSource != "manual" {
		t.Fatalf("after override = %s", w.Body)
	}
	var override int
	e.db.QueryRow(`SELECT rating_override FROM items WHERE id = ?`, m).Scan(&override)
	if override != 6 {
		t.Fatalf("rating_override = %d", override)
	}

	for _, bad := range []any{5, 11, 19, 21, -1, "12", 12.5, true} {
		w = e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{"rating": bad})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_rating")
	}
	w = e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{})
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_rating")

	w = e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{"rating": nil})
	wantStatus(t, w, http.StatusOK)
	it = decodeBody[adminItemResp](t, w)
	if it.Rating == nil || *it.Rating != 16 || it.RatingSource != "tmdb" {
		t.Fatalf("after clearing = %s", w.Body)
	}

	w = e.adminDo("PUT", "/items/"+itoa(m)+"/rating", map[string]any{"rating": 0})
	wantStatus(t, w, http.StatusOK)
	if it = decodeBody[adminItemResp](t, w); it.Rating == nil || *it.Rating != 0 || it.RatingSource != "manual" {
		t.Fatalf("AL override = %s", w.Body)
	}

	w = e.adminDo("PUT", "/items/999/rating", map[string]any{"rating": 6})
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	w = e.adminDo("GET", "/items/999", nil)
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")

	// Unrated, unmatched items show null.
	u, _ := e.movie("Unknown", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, u)
	w = e.adminDo("GET", "/items/"+itoa(u), nil)
	if it = decodeBody[adminItemResp](t, w); it.Rating != nil || it.RatingSource != "" || it.TMDBID != nil || it.Status != "unrecognized" {
		t.Fatalf("unknown item = %s", w.Body)
	}
	w = e.adminDo("GET", "/unmatched", nil)
	list := decodeBody[[]adminItemResp](t, w)
	if len(list) != 1 || list[0].ID != u || list[0].Rating != nil {
		t.Fatalf("unmatched = %s", w.Body)
	}
	e.adminDo("PUT", "/items/"+itoa(u)+"/rating", map[string]any{"rating": 12})
	w = e.adminDo("GET", "/unmatched", nil)
	list = decodeBody[[]adminItemResp](t, w)
	if len(list) != 1 || list[0].Rating == nil || *list[0].Rating != 12 || list[0].RatingSource != "manual" {
		t.Fatalf("unmatched with override = %s", w.Body)
	}
}

func TestRatingOnEpisodeRejected(t *testing.T) {
	e := newEnv(t)
	s, season, ep := e.series("Charlie")
	for _, id := range []int64{season, ep} {
		w := e.adminDo("PUT", "/items/"+itoa(id)+"/rating", map[string]any{"rating": 12})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "not_rateable")
		w = e.adminDo("GET", "/items/"+itoa(id), nil)
		wantStatus(t, w, http.StatusNotFound)
		wantError(t, w, "item_not_found")
	}
	w := e.adminDo("PUT", "/items/"+itoa(s)+"/rating", map[string]any{"rating": 12})
	wantStatus(t, w, http.StatusOK)
	if it := decodeBody[adminItemResp](t, w); it.Kind != "series" || it.Rating == nil || *it.Rating != 12 ||
		it.Path != e.media+"/movies/Charlie" {
		t.Fatalf("series = %s", w.Body)
	}
}

type maxAgeResp struct {
	ID     int64 `json:"id"`
	MaxAge *int  `json:"maxAge"`
}

func TestProfileMaxAge(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": "Kid", "maxAge": 9})
	wantStatus(t, w, http.StatusCreated)
	p := decodeBody[maxAgeResp](t, w)
	if p.MaxAge == nil || *p.MaxAge != 9 {
		t.Fatalf("created = %s", w.Body)
	}
	maxAge := func() *int {
		t.Helper()
		for _, q := range decodeBody[[]maxAgeResp](t, e.adminDo("GET", "/profiles", nil)) {
			if q.ID == p.ID {
				return q.MaxAge
			}
		}
		t.Fatal("profile missing")
		return nil
	}
	if m := maxAge(); m == nil || *m != 9 {
		t.Fatalf("listed maxAge = %v", m)
	}

	// Absent: unchanged.
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"name": "Kiddo"}), http.StatusNoContent)
	if m := maxAge(); m == nil || *m != 9 {
		t.Fatalf("maxAge after rename = %v", m)
	}
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"maxAge": 16}), http.StatusNoContent)
	if m := maxAge(); m == nil || *m != 16 {
		t.Fatalf("maxAge = %v, want 16", m)
	}
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"maxAge": nil}), http.StatusNoContent)
	if m := maxAge(); m != nil {
		t.Fatalf("maxAge = %v, want null", *m)
	}

	for _, bad := range []any{0, 18, 11, 5, -6, "12", 12.5} {
		w = e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"maxAge": bad})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_max_age")
		w = e.adminDo("POST", "/profiles", map[string]any{"name": "Bad", "maxAge": bad})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_max_age")
	}
	if m := maxAge(); m != nil {
		t.Fatalf("maxAge changed by a rejected request: %v", *m)
	}

	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Adult"})
	if p := decodeBody[maxAgeResp](t, w); p.MaxAge != nil {
		t.Fatalf("default maxAge = %s", w.Body)
	}
	w = e.adminDo("PUT", "/profiles/999", map[string]any{"maxAge": 12})
	wantStatus(t, w, http.StatusNotFound)
}

type kidsResp struct {
	ID       int64 `json:"id"`
	MaxAge   *int  `json:"maxAge"`
	KidsOnly bool  `json:"kidsOnly"`
}

// A new profile sees only titles for children with an age limit of 9 or
// lower, unless the body says otherwise; kidsOnly changes on its own.
func TestProfileKidsOnly(t *testing.T) {
	e := newEnv(t)
	create := func(body map[string]any) kidsResp {
		t.Helper()
		w := e.adminDo("POST", "/profiles", body)
		wantStatus(t, w, http.StatusCreated)
		return decodeBody[kidsResp](t, w)
	}
	listed := func(id int64) bool {
		t.Helper()
		for _, q := range decodeBody[[]kidsResp](t, e.adminDo("GET", "/profiles", nil)) {
			if q.ID == id {
				return q.KidsOnly
			}
		}
		t.Fatal("profile missing")
		return false
	}
	for _, c := range []struct {
		body map[string]any
		want bool
	}{
		{map[string]any{"name": "Six", "maxAge": 6}, true},
		{map[string]any{"name": "Nine", "maxAge": 9}, true},
		{map[string]any{"name": "Twelve", "maxAge": 12}, false},
		{map[string]any{"name": "Adult"}, false},
		{map[string]any{"name": "Nine, all", "maxAge": 9, "kidsOnly": false}, false},
		{map[string]any{"name": "Adult, kids", "kidsOnly": true}, true},
	} {
		p := create(c.body)
		if p.KidsOnly != c.want || listed(p.ID) != c.want {
			t.Errorf("%v: kidsOnly %v, listed %v, want %v", c.body["name"], p.KidsOnly, listed(p.ID), c.want)
		}
	}
	p := create(map[string]any{"name": "Kid", "maxAge": 9})
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"maxAge": 12}), http.StatusNoContent)
	if !listed(p.ID) {
		t.Error("kidsOnly changed with the age limit")
	}
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p.ID), map[string]any{"kidsOnly": false}), http.StatusNoContent)
	if listed(p.ID) {
		t.Error("kidsOnly still on")
	}
}

func TestItemKidsOverride(t *testing.T) {
	e := newEnv(t)
	m, _ := e.movie("Alpha", probeH264, "")
	e.db.Exec(`INSERT INTO genres(id, name) VALUES(16, 'Animatie')`)
	e.db.Exec(`INSERT INTO item_genres(item_id, genre_id, position) VALUES(?, 16, 0)`, m)
	type resp struct {
		KidsOverride *bool `json:"kidsOverride"`
		KidsByGenre  bool  `json:"kidsByGenre"`
	}
	w := e.adminDo("GET", "/items/"+itoa(m), nil)
	if it := decodeBody[resp](t, w); it.KidsOverride != nil || !it.KidsByGenre {
		t.Fatalf("item = %s", w.Body)
	}
	for _, v := range []any{false, true, nil} {
		w = e.adminDo("PUT", "/items/"+itoa(m)+"/kids", map[string]any{"kidsOverride": v})
		wantStatus(t, w, http.StatusOK)
		it := decodeBody[resp](t, w)
		if (v == nil) != (it.KidsOverride == nil) || (v != nil && *it.KidsOverride != v.(bool)) {
			t.Fatalf("after %v: %s", v, w.Body)
		}
	}
	for _, bad := range []any{"yes", 1} {
		w = e.adminDo("PUT", "/items/"+itoa(m)+"/kids", map[string]any{"kidsOverride": bad})
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, "invalid_kids_override")
	}
	w = e.adminDo("PUT", "/items/"+itoa(m)+"/kids", map[string]any{})
	wantError(t, w, "invalid_kids_override")
	_, season, _ := e.series("Charlie")
	w = e.adminDo("PUT", "/items/"+itoa(season)+"/kids", map[string]any{"kidsOverride": true})
	wantError(t, w, "not_rateable")
	w = e.adminDo("PUT", "/items/999/kids", map[string]any{"kidsOverride": true})
	wantError(t, w, "item_not_found")
}

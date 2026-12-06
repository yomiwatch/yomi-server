package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"testing"
)

type collRow struct {
	id                               int64
	tmdbID                           int64
	name, overview, poster, backdrop string
	posterSrc, backdropSrc           string
}

func (e *menv) collectionOf(item int64) (collRow, bool) {
	e.t.Helper()
	var c collRow
	var cid sql.NullInt64
	if err := e.db.QueryRow(`SELECT collection_id FROM items WHERE id = ?`, item).Scan(&cid); err != nil {
		e.t.Fatal(err)
	}
	if !cid.Valid {
		return c, false
	}
	err := e.db.QueryRow(`SELECT id, tmdb_id, name, overview, poster, backdrop, poster_src, backdrop_src FROM collections WHERE id = ?`, cid.Int64).
		Scan(&c.id, &c.tmdbID, &c.name, &c.overview, &c.poster, &c.backdrop, &c.posterSrc, &c.backdropSrc)
	if err != nil {
		e.t.Fatal(err)
	}
	return c, true
}

// setAlien sets up two movies of TMDB collection 8091.
func (e *menv) setAlien() {
	ref := map[string]any{"id": 8091, "name": "Alien Collectie (ref)", "poster_path": "/ref-poster.jpg", "backdrop_path": "/ref-backdrop.jpg"}
	e.fake.set("/search/movie", "", map[string]any{"results": []map[string]any{
		{"id": 348, "title": "Alien", "release_date": "1979-05-25", "popularity": 50},
	}})
	e.fake.set("/movie/348", "nl-NL", map[string]any{"id": 348, "title": "Alien", "overview": "NL: in space.",
		"release_date": "1979-05-25", "belongs_to_collection": ref})
	e.fake.set("/movie/679", "nl-NL", map[string]any{"id": 679, "title": "Aliens", "overview": "NL: more.",
		"release_date": "1986-07-18", "belongs_to_collection": ref})
	e.fake.set("/collection/8091", "nl-NL", map[string]any{"id": 8091, "name": "Alien Collectie", "overview": "",
		"poster_path": "/coll-poster.jpg", "backdrop_path": "/coll-backdrop.jpg"})
	e.fake.set("/collection/8091", "en-US", map[string]any{"id": 8091, "name": "Alien Collection", "overview": "Xenomorphs."})
}

func TestMovieMatchStoresCollection(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	if r := e.enrich(false); r.Matched != 1 {
		t.Fatalf("result %+v", r)
	}
	c, ok := e.collectionOf(a)
	if !ok {
		t.Fatal("no collection stored")
	}
	// Texts in the metadata language, a missing overview from en-US.
	if c.tmdbID != 8091 || c.name != "Alien Collectie" || c.overview != "Xenomorphs." {
		t.Fatalf("collection %+v", c)
	}
	e.image(c.poster, "/w780/coll-poster.jpg")
	e.image(c.backdrop, "/original/coll-backdrop.jpg")

	// A second movie of the same collection joins it without new lookups
	// of the collection.
	before := e.fake.count("/collection/")
	if err := e.m.Assign(context.Background(), e.insert("movie", nil, "Aliens", 1986, nil, nil, "ok"), 679); err != nil {
		t.Fatal(err)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM items WHERE collection_id = ?`, c.id).Scan(&n)
	if n != 2 || e.fake.count("/collection/") != before {
		t.Fatalf("movies in the collection = %d, collection requests %d → %d", n, before, e.fake.count("/collection/"))
	}

	// Matched again to a movie outside any collection: unlinked.
	e.setInception()
	if err := e.m.Assign(context.Background(), a, 27205); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.collectionOf(a); ok {
		t.Fatal("still in the collection after matching another movie")
	}
}

// Without /collection (404) the collection gets what the movie says of it.
func TestCollectionFromMovieWhenLookupNotFound(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	delete(e.fake.routes, "/collection/8091|nl-NL")
	delete(e.fake.routes, "/collection/8091|en-US")
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	e.enrich(false)
	c, ok := e.collectionOf(a)
	if !ok || c.name != "Alien Collectie (ref)" || c.overview != "" {
		t.Fatalf("collection %+v, %v", c, ok)
	}
	e.image(c.poster, "/w780/ref-poster.jpg")
}

// A collection lookup that fails without an answer fails the match, which
// is retried next round.
func TestCollectionLookupFailureRetriesMatch(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	e.fake.status["/collection/8091"] = []int{http.StatusInternalServerError}
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	if r := e.enrich(false); r.Failed != 1 {
		t.Fatalf("result %+v", r)
	}
	if it := e.item(a); it.tmdbID.Valid {
		t.Fatalf("matched despite the failure: %+v", it)
	}
	if r := e.enrich(false); r.Matched != 1 {
		t.Fatalf("second round %+v", r)
	}
	if _, ok := e.collectionOf(a); !ok {
		t.Fatal("no collection after the retry")
	}
}

func TestBackfillCollections(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	b := e.insert("movie", nil, "Aliens", 1986, nil, nil, "ok")
	gone := e.insert("movie", nil, "Gone", 2000, nil, nil, "ok")
	lone := e.insert("movie", nil, "Lone", 2001, nil, nil, "ok")
	unmatched := e.insert("movie", nil, "Unmatched", 2002, nil, nil, "ok")
	series := e.insert("series", nil, "Show", 2003, nil, nil, "ok")
	for id, tmdbID := range map[int64]int64{a: 348, b: 679, gone: 1, lone: 2, series: 3} {
		if _, err := e.db.Exec(`UPDATE items SET tmdb_id = ? WHERE id = ?`, tmdbID, id); err != nil {
			t.Fatal(err)
		}
	}
	e.fake.set("/movie/2", "nl-NL", map[string]any{"id": 2, "title": "Lone", "belongs_to_collection": nil})
	e.fake.status["/movie/679"] = []int{http.StatusInternalServerError}

	// Aliens fails without an answer: the others are done, the task fails
	// so it runs again.
	if err := e.m.BackfillCollections(context.Background()); err == nil {
		t.Fatal("no error after a failed lookup")
	}
	if c, ok := e.collectionOf(a); !ok || c.tmdbID != 8091 {
		t.Fatalf("Alien: collection %+v, %v", c, ok)
	}
	for _, id := range []int64{b, gone, lone, unmatched, series} {
		if _, ok := e.collectionOf(id); ok {
			t.Fatalf("item %d got a collection", id)
		}
	}
	if e.fake.count("/tv/") != 0 {
		t.Fatal("series looked up")
	}
	// The second run skips movies that have a collection already.
	movieLookups := e.fake.count("/movie/348")
	if err := e.m.BackfillCollections(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.collectionOf(b); !ok {
		t.Fatal("Aliens: no collection after the second run")
	}
	if e.fake.count("/movie/348") != movieLookups {
		t.Fatal("Alien looked up again")
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM collections`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d collections, want 1", n)
	}
}

func TestBackfillCollectionsWithoutKey(t *testing.T) {
	e := newMenv(t)
	e.m.c.key = func() string { return "" }
	// Nothing matched: nothing to do.
	if err := e.m.BackfillCollections(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	e.db.Exec(`UPDATE items SET tmdb_id = 348 WHERE id = ?`, id)
	if err := e.m.BackfillCollections(context.Background()); !errors.Is(err, ErrNoKey) {
		t.Fatalf("err = %v, want ErrNoKey", err)
	}
}

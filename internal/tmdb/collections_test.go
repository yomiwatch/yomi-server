package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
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

// A collection lookup that fails without an answer does not fail the
// match: the movie is matched without a collection, and the next round
// looks the collection up again.
func TestCollectionLookupFailureKeepsMatch(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	e.fake.status["/collection/8091"] = []int{http.StatusInternalServerError, http.StatusInternalServerError} // the match and the retry after the round
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	if r := e.enrich(false); r.Matched != 1 || r.Failed != 0 {
		t.Fatalf("result %+v", r)
	}
	if it := e.item(a); it.tmdbID.Int64 != 348 {
		t.Fatalf("not matched: %+v", it)
	}
	if _, ok := e.collectionOf(a); ok {
		t.Fatal("collection stored despite the failure")
	}
	e.enrich(false)
	if c, ok := e.collectionOf(a); !ok || c.name != "Alien Collectie" {
		t.Fatalf("after the next round: collection %+v, %v", c, ok)
	}
	// Done: later rounds do not look it up again.
	before := e.fake.count("/movie/348")
	e.enrich(false)
	if e.fake.count("/movie/348") != before {
		t.Fatal("looked up again")
	}
}

// Five failures in a row stop the backfill.
func TestBackfillCollectionsStopsAfterFiveFailures(t *testing.T) {
	e := newMenv(t)
	for i := range 7 {
		id := e.insert("movie", nil, fmt.Sprintf("M%d", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = ? WHERE id = ?`, 100+i, id)
		e.fake.status[fmt.Sprintf("/movie/%d", 100+i)] = []int{500, 500}
	}
	if err := e.m.BackfillCollections(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if n := e.fake.count("/movie/"); n != 5 {
		t.Fatalf("%d lookups, want 5", n)
	}
}

// RefetchMetadata (after the metadata language changed) also fetches the
// texts and images of the collections again: /collection and its /images,
// once per collection.
func TestRefetchMetadataRefreshesCollections(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	e.enrich(false)
	if err := e.m.Assign(context.Background(), e.insert("movie", nil, "Aliens", 1986, nil, nil, "ok"), 679); err != nil {
		t.Fatal(err)
	}
	e.m.c.SetLanguage(func() string { return "de-DE" })
	e.fake.set("/collection/8091", "de-DE", map[string]any{"id": 8091, "name": "Alien Sammlung", "overview": "DE: Xenomorphe."})
	before := e.fake.count("/collection/")
	if _, err := e.m.RefetchMetadata(context.Background(), 0, nil, func(int64, []int64) error { return nil }); err != nil {
		t.Fatal(err)
	}
	c, _ := e.collectionOf(a)
	if c.name != "Alien Sammlung" || c.overview != "DE: Xenomorphe." {
		t.Fatalf("collection %+v", c)
	}
	if n := e.fake.count("/collection/") - before; n != 2 {
		t.Fatalf("%d collection lookups, want 2 (details and images)", n)
	}
}

// A collection's poster and backdrop are chosen by language from its
// images: TMDB's own pick (poster_path) can be a German poster when the
// collection has none in Dutch.
func TestCollectionImagesByLanguage(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	e.fake.set("/collection/8091/images", "", map[string]any{
		"posters": []map[string]any{
			{"file_path": "/coll-de.jpg", "iso_639_1": "de", "vote_average": 9},
			{"file_path": "/coll-en.jpg", "iso_639_1": "en", "vote_average": 4},
		},
		"backdrops": []map[string]any{
			{"file_path": "/coll-bd-text.jpg", "iso_639_1": "en", "vote_average": 9},
			{"file_path": "/coll-bd-clean.jpg", "iso_639_1": nil, "vote_average": 2},
		},
	})
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	e.enrich(false)
	c, ok := e.collectionOf(a)
	if !ok {
		t.Fatal("no collection")
	}
	e.image(c.poster, "/w780/coll-en.jpg")
	e.image(c.backdrop, "/original/coll-bd-clean.jpg")
	if q := e.fake.last("/collection/8091/images").URL.Query(); q.Get("include_image_language") != "nl,en,null" {
		t.Fatalf("query %v", q)
	}
}

// RefetchMetadata replaces a collection poster that a better one by
// language now exists for, and removes the old image.
func TestRefetchMetadataReplacesCollectionPoster(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	e.enrich(false)
	old, _ := e.collectionOf(a)
	e.image(old.poster, "/w780/coll-poster.jpg")
	e.fake.set("/collection/8091/images", "", map[string]any{"posters": []map[string]any{
		{"file_path": "/coll-nl.jpg", "iso_639_1": "nl", "vote_average": 3},
	}})
	if _, err := e.m.RefetchMetadata(context.Background(), 0, nil, func(int64, []int64) error { return nil }); err != nil {
		t.Fatal(err)
	}
	c, _ := e.collectionOf(a)
	e.image(c.poster, "/w780/coll-nl.jpg")
	if c.backdrop != old.backdrop {
		t.Fatalf("backdrop replaced: %q -> %q", old.backdrop, c.backdrop)
	}
	if _, ok := e.store.Path(old.poster); ok {
		t.Fatal("old poster not removed")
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
	// Movies without a collection (or unknown to TMDB) are not looked up
	// again either.
	if n := e.fake.count("/movie/2"); n != 1 {
		t.Fatalf("Lone looked up %d times, want 1", n)
	}
	if n := e.fake.count("/movie/1"); n != 1 {
		t.Fatalf("Gone looked up %d times, want 1", n)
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

// A pending movie enrichment adds while the backfill runs is not lost.
func TestBackfillCollectionsKeepsConcurrentPending(t *testing.T) {
	e := newMenv(t)
	e.setAlien()
	other := e.insert("movie", nil, "Other", 2000, nil, nil, "ok")
	a := e.insert("movie", nil, "Alien", 1979, nil, nil, "ok")
	e.db.Exec(`UPDATE items SET tmdb_id = 348 WHERE id = ?`, a)
	added := false
	e.fake.hook = func(r *http.Request) {
		if r.URL.Path == "/movie/348" && !added {
			added = true
			// What applyDetails does (under the Matcher's lock, which the
			// backfill holds now) when a collection lookup fails.
			if err := e.m.setCollectionPending(context.Background(), other, true); err != nil {
				t.Error(err)
			}
		}
	}
	e.m.BackfillCollections(context.Background())
	st, err := e.m.loadCollState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(st.Pending, other) || st.After != a {
		t.Fatalf("state %+v: pending %d lost", st, other)
	}
}

// Movies that keep failing go to the end of the pending list, so the
// others get their turn in the next round.
func TestRetryPendingCollectionsRotates(t *testing.T) {
	e := newMenv(t)
	var pending []int64
	for i := range 6 {
		id := e.insert("movie", nil, fmt.Sprintf("M%d", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = ? WHERE id = ?`, 200+i, id)
		if i < 5 {
			e.fake.status[fmt.Sprintf("/movie/%d", 200+i)] = []int{500, 500, 500, 500}
		}
		pending = append(pending, id)
	}
	e.fake.set("/movie/205", "nl-NL", map[string]any{"id": 205, "title": "M5"})
	if err := e.m.saveCollState(context.Background(), collState{Pending: pending}); err != nil {
		t.Fatal(err)
	}
	e.enrich(false)
	e.enrich(false)
	st, _ := e.m.loadCollState(context.Background())
	if e.fake.count("/movie/205") != 1 || slices.Contains(st.Pending, pending[5]) {
		t.Fatalf("M5 looked up %d times, pending %v", e.fake.count("/movie/205"), st.Pending)
	}
}
